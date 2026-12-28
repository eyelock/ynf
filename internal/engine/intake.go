package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/eyelock/ynf/internal/event"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/store"
	"github.com/eyelock/ynf/internal/telemetry"
	"github.com/eyelock/ynf/internal/tracker"
)

type lookNowKey struct{}

// LookNow makes a sweep with the returned context look at every intake, whenever it last did.
func LookNow(ctx context.Context) context.Context { return context.WithValue(ctx, lookNowKey{}, true) }

// sweepLane looks at each of a lane's intakes that is due.
func (e *Engine) sweepLane(ctx context.Context, repo string, lane policy.Lane) error {
	searched, matched, github, waiting := false, false, false, false
	defer func() {
		// "Nothing found" is only true when every intake was looked at.
		if searched && !waiting {
			e.reportEmpty(ctx, repo, lane, matched, github)
		}
	}()
	for _, in := range lane.Intake {
		var id string
		var look func() (bool, error)
		switch {
		case in.GitHubSearch != "":
			id = "github.search:" + in.GitHubSearch
			look = func() (bool, error) { return e.searchGitHub(ctx, repo, lane, in.GitHubSearch) }
		case in.Tracker != "":
			id = "tracker:" + in.Tracker
			look = func() (bool, error) { return e.searchTracker(ctx, repo, lane, in.Tracker) }
		default:
			e.log().Warn("intake not supported yet", "lane", lane.Name, "intake", in)
			continue
		}
		key := lookKey(repo, lane.Name, id)
		due, version, err := e.lookDue(ctx, key, in.Interval())
		if err != nil {
			return err
		}
		if !due {
			waiting = true
			continue
		}
		at := e.Now()
		found, err := look()
		if err != nil {
			return err // not recorded, so the next sweep looks again
		}
		searched, matched, github = true, matched || found, github || in.GitHubSearch != ""
		if err := e.looked(ctx, key, version, at); err != nil {
			return err
		}
	}
	return nil
}

// lookRecord is when an intake was last looked at successfully.
type lookRecord struct {
	At time.Time `json:"at"`
}

// lookKey is the store key of an intake's last look: by what it asks, so a changed query is
// looked at straight away.
func lookKey(repo, lane, intake string) string {
	sum := sha256.Sum256([]byte(intake))
	return "look/" + repo + "/" + lane + "/" + hex.EncodeToString(sum[:8])
}

// lookDue reports whether an intake asked every so often is due: at 90% of its interval, so a
// sweep that runs on the same period is not a whole period late, and at once when never looked at.
func (e *Engine) lookDue(ctx context.Context, key string, every time.Duration) (bool, string, error) {
	doc, version, err := e.Store.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return true, "", nil
	}
	if err != nil {
		return false, "", err
	}
	var r lookRecord
	if err := json.Unmarshal(doc, &r); err != nil {
		return false, "", fmt.Errorf("%s: %w", key, err)
	}
	now, _ := ctx.Value(lookNowKey{}).(bool)
	return now || !e.Now().Before(r.At.Add(every/10*9)), version, nil
}

func (e *Engine) looked(ctx context.Context, key, version string, at time.Time) error {
	doc, err := json.Marshal(lookRecord{At: at})
	if err != nil {
		return err
	}
	if _, err := e.Store.Put(ctx, key, doc, version); err != nil && !errors.Is(err, store.ErrConflict) {
		return err
	}
	return nil // a conflict is another instance's look, recorded already
}

// searchGitHub runs a github.search intake and reports whether it found anything of the lane's.
func (e *Engine) searchGitHub(ctx context.Context, repo string, lane policy.Lane, query string) (bool, error) {
	// The search runs on the repository's own forge.
	fg, name, err := e.forgeFor(repo)
	if err != nil {
		return false, err
	}
	host, _ := e.splitRepo(repo)
	hits, err := fg.Search(ctx, query)
	if err != nil {
		return false, err
	}
	matched := false
	for _, h := range hits {
		if h.Repo != name || h.IsPR != (lane.Kind == "adopt") {
			continue
		}
		matched = true
		if err := e.track(ctx, lane, host, h); err != nil {
			return false, err
		}
	}
	return matched, nil
}

// searchable is the tracker configured as name, when a lane's intake can use it in a factory
// enrolling repos repositories.
func (e *Engine) searchable(name string, repos int) (namedTracker, tracker.Searcher, error) {
	e.mu.Lock()
	n, ok := e.named[name]
	e.mu.Unlock()
	if !ok {
		return n, nil, fmt.Errorf("no tracker is configured as %q", name)
	}
	s, ok := n.tr.(tracker.Searcher)
	if !ok || !s.Searching().Can {
		return n, nil, fmt.Errorf("tracker %s cannot search: give it search and hits", name)
	}
	if how := s.Searching(); repos > 1 && !how.Scoped && !how.NamesRepo {
		return n, nil, fmt.Errorf("tracker %s: with more than one repository enrolled, its search needs a {repo} argument, or fields.repo must be mapped", name)
	}
	return n, s, nil
}

// CheckTrackerIntakes refuses a tracker intake the factory's trackers cannot serve.
func (e *Engine) CheckTrackerIntakes(ctx context.Context, f *policy.File) error {
	enrolled, err := e.Enrolled(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, lane := range f.Names() {
		for _, in := range f.Lanes[lane].Intake {
			if in.Tracker == "" {
				continue
			}
			if _, _, err := e.searchable(in.Tracker, len(enrolled)); err != nil {
				errs = append(errs, fmt.Errorf("lane %s: %w", lane, err))
			}
		}
	}
	return errors.Join(errs...)
}

// searchTracker asks a tracker for the repository's jobs, tracks the new ones, and reports
// whether there was anything of the repository's.
func (e *Engine) searchTracker(ctx context.Context, repo string, lane policy.Lane, name string) (bool, error) {
	enrolled, err := e.Enrolled(ctx)
	if err != nil {
		return false, err
	}
	n, s, err := e.searchable(name, len(enrolled))
	if err != nil {
		return false, fmt.Errorf("lane %s: %w", lane.Name, err)
	}
	var jobs []tracker.Job
	truncated := false
	_, err = telemetry.Call(ctx, e.Telemetry, telemetry.CallSystemTracker, "search", func(ctx context.Context) (struct{}, error) {
		var err error
		if jobs, err = s.Search(ctx, repo); errors.Is(err, tracker.ErrMorePages) {
			truncated, err = true, nil
		}
		return struct{}{}, err
	})
	if err != nil {
		return false, err
	}
	if truncated {
		e.log().Warn("the search has more pages than ynf reads; narrow it", "lane", lane.Name, "tracker", name, "repo", repo, "jobs", len(jobs))
	}
	matched := false
	scoped := s.Searching().Scoped
	var errs []error
	for _, j := range jobs {
		found, err := e.trackJob(ctx, repo, lane, name, n.host, j, scoped || len(enrolled) == 1)
		matched = matched || found
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %s: %w", name, j.Key, err))
		}
	}
	return matched, errors.Join(errs...)
}

// trackJob creates the item for a job a tracker found and steps it; one already tracked is left
// alone. A ticket that names a repository is only that repository's; one that names none is taken
// only when the job can only be repo's (ours).
func (e *Engine) trackJob(ctx context.Context, repo string, lane policy.Lane, name, host string, j tracker.Job, ours bool) (bool, error) {
	if j.Key == "" || strings.ContainsFunc(j.Key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false, fmt.Errorf("%q is not a usable key", j.Key)
	}
	ref := tracker.Ref{Host: host, Key: j.Key}
	key := item.Key(ref)
	switch it, _, err := lease.Load(ctx, e.Store, key); {
	case err == nil:
		return it.Lane == lane.Name && e.repoOf(it) == repo, nil
	case !errors.Is(err, store.ErrNotFound):
		return false, err
	}
	tr, err := e.instance(ref, name)
	if err != nil {
		return false, err
	}
	ticket, _, err := e.traceTracker(tr).Get(ctx, j.Key)
	switch {
	case errors.Is(err, tracker.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	case ticket.Repo == "" && !ours:
		return false, nil
	case ticket.Repo != "" && e.qualify(e.splitRepo(ticket.Repo)) != repo:
		return false, nil
	}
	forgeHost, repoName := e.splitRepo(repo)
	now := e.Now()
	it := item.Item{
		Key: key, Kind: lane.Kind, Lane: lane.Name, Ticket: ref, Tracker: name,
		Forge: forgeHost, Repo: repoName, State: item.Intake, Created: now, Updated: now,
	}
	switch err := lease.Create(ctx, e.Store, it); {
	case errors.Is(err, store.ErrConflict):
		return true, nil
	case err != nil:
		return false, err
	}
	e.log().Info("tracking", "item", it.Key, "lane", lane.Name, "tracker", name)
	ev := event.New(e.NewID(), "ynf/search", event.TicketMatched, it.Subject(), now, map[string]any{"lane": lane.Name})
	return true, e.Handle(e.MirrorIntake(ctx, ev, it.Key, telemetry.OutcomeAccepted), it.Key, ev)
}
