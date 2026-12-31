package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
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
	"github.com/eyelock/ynf/internal/tracker/ghsecrets"
)

type lookNowKey struct{}

// LookNow makes a sweep with the returned context look at every intake, whenever it last did.
func LookNow(ctx context.Context) context.Context { return context.WithValue(ctx, lookNowKey{}, true) }

type settleKey struct{}

// searchLag is how long a forge's search may take to show a label just added.
const searchLag = 2 * time.Minute

// lookUntilSettled is LookNow for an event about something not tracked yet: what the search does
// not show at once is still looked for by every sweep, until one has looked after searchLag.
func (e *Engine) lookUntilSettled(ctx context.Context) context.Context {
	return context.WithValue(LookNow(ctx), settleKey{}, e.Now().Add(searchLag))
}

// sweepLane looks at each of a lane's intakes that is due.
func (e *Engine) sweepLane(ctx context.Context, repo string, lane policy.Lane) error {
	searched, matched, github, waiting := false, false, false, false
	defer func() {
		// "Nothing found" is only true when every intake was looked at.
		if searched && !waiting {
			e.reportEmpty(ctx, repo, lane, matched, github)
		}
	}()
	seen := map[string]int{}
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
		// Intakes that ask the same thing on different schedules each keep their own record.
		if seen[id]++; seen[id] > 1 {
			id += "\x00" + strconv.Itoa(seen[id])
		}
		key := lookKey(repo, lane.Name, id)
		due, last, version, err := e.lookDue(ctx, key, in)
		if err != nil {
			return err
		}
		if !due {
			waiting = true
			continue
		}
		next := lookRecord{At: e.Now(), Settle: last.Settle, Cron: in.Cron, Since: last.Since}
		if settle, ok := ctx.Value(settleKey{}).(time.Time); ok {
			next.Settle = settle
		}
		found, err := look()
		if err != nil {
			// The look is not recorded, so the next sweep looks again; only what an event asks for is.
			if !next.Settle.Equal(last.Settle) {
				last.Settle = next.Settle
				err = errors.Join(err, e.looked(ctx, key, version, last))
			}
			return err
		}
		searched, matched, github = true, matched || found, github || in.GitHubSearch != ""
		if err := e.looked(ctx, key, version, next); err != nil {
			return err
		}
	}
	return nil
}

// lookRecord is when an intake was last looked at successfully.
type lookRecord struct {
	At time.Time `json:"at,omitzero"`
	// Settle keeps the intake due until it has been looked at then or later.
	Settle time.Time `json:"settle,omitzero"`
	// Cron is the expression a cron intake is waiting on, and Since when it was first seen.
	Cron  string    `json:"cron,omitempty"`
	Since time.Time `json:"since,omitzero"`
}

// lookKey is the store key of an intake's last look: by what it asks, so a changed query is
// looked at straight away.
func lookKey(repo, lane, intake string) string {
	sum := sha256.Sum256([]byte(intake))
	return "look/" + repo + "/" + lane + "/" + hex.EncodeToString(sum[:8])
}

// lookDue reports whether an intake is due, and returns the last look's record and its version.
// One with every is due at 90% of its interval, so a sweep that runs on the same period is not a
// whole period late, and at once when never looked at. One with cron is due when a scheduled time
// has passed since the last look, or since its expression was first seen. LookNow, and a look not
// yet settled, make either due.
func (e *Engine) lookDue(ctx context.Context, key string, in policy.Intake) (bool, lookRecord, string, error) {
	var r lookRecord
	doc, version, err := e.Store.Get(ctx, key)
	switch {
	case errors.Is(err, store.ErrNotFound):
		version = ""
	case err != nil:
		return false, r, "", err
	default:
		if err := json.Unmarshal(doc, &r); err != nil {
			return false, r, "", fmt.Errorf("%s: %w", key, err)
		}
	}
	now, _ := ctx.Value(lookNowKey{}).(bool)
	now = now || r.At.Before(r.Settle)
	if in.Cron == "" {
		every := in.Interval()
		return now || version == "" || !e.Now().Before(r.At.Add(every/10*9)), r, version, nil
	}
	schedule, err := policy.ParseCron(in.Cron)
	if err != nil {
		return false, r, "", err
	}
	if r.Cron != in.Cron {
		r.Cron, r.Since = in.Cron, e.Now()
		doc, err := json.Marshal(r)
		if err != nil {
			return false, r, "", err
		}
		switch version, err = e.Store.Put(ctx, key, doc, version); {
		case errors.Is(err, store.ErrConflict) && now:
			return e.lookDue(ctx, key, in) // asked to look: go on from what the other wrote
		case errors.Is(err, store.ErrConflict):
			return false, r, "", nil // another instance's sweep has it
		case err != nil:
			return false, r, "", err
		}
	}
	from := r.Since
	if r.At.After(from) {
		from = r.At
	}
	return now || !e.Now().Before(schedule.Next(from)), r, version, nil
}

// looked records a look. A conflict is another look, recorded already: only a later settle time
// than that one knows of is added to it.
func (e *Engine) looked(ctx context.Context, key, version string, r lookRecord) error {
	for {
		doc, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err := e.Store.Put(ctx, key, doc, version); !errors.Is(err, store.ErrConflict) {
			return err
		}
		doc, v, err := e.Store.Get(ctx, key)
		if err != nil {
			return err
		}
		var other lookRecord
		if err := json.Unmarshal(doc, &other); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if !r.Settle.After(other.Settle) {
			return nil
		}
		other.Settle = r.Settle
		r, version = other, v
	}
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

// searchable is the tracker configured as name, when a lane's intake can use it for a repository
// on the forge at host, in a factory enrolling repos repositories.
func (e *Engine) searchable(name, host string, repos int) (namedTracker, tracker.Searcher, error) {
	n, ok := e.namedFor(name)
	if !ok {
		return n, nil, fmt.Errorf("no tracker is configured as %q", name)
	}
	if n.gh != nil {
		s, err := e.sourced(name, host)
		if err != nil {
			return n, nil, err
		}
		n.host, n.tr = host, s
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
			n, _, err := e.searchable(in.Tracker, e.forgeHost(), len(enrolled))
			if err == nil {
				err = secretsNeedNotify(f.Lanes[lane].Kind, in.Tracker, n)
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("lane %s: %w", lane, err))
			}
		}
	}
	return errors.Join(errs...)
}

// secretsNeedNotify refuses a secret scanning tracker on any lane that would run something: a
// leaked secret is revoked by a person, never handed to an agent.
func secretsNeedNotify(kind, name string, n namedTracker) error {
	if kind != policy.KindNotify && n.gh != nil && n.gh.source == ghsecrets.Source {
		return fmt.Errorf("tracker %s: secret scanning alerts are only for a lane of kind %s", name, policy.KindNotify)
	}
	return nil
}

// searchTracker asks a tracker for the repository's jobs, tracks the new ones, and reports
// whether there was anything of the repository's.
func (e *Engine) searchTracker(ctx context.Context, repo string, lane policy.Lane, name string) (bool, error) {
	enrolled, err := e.Enrolled(ctx)
	if err != nil {
		return false, err
	}
	host, _ := e.splitRepo(repo)
	n, s, err := e.searchable(name, host, len(enrolled))
	if err == nil {
		err = secretsNeedNotify(lane.Kind, name, n)
	}
	if err != nil {
		return false, fmt.Errorf("lane %s: %w", lane.Name, err)
	}
	asked := repo
	if s.Searching().FullNames {
		host, owned := e.splitRepo(repo)
		asked = host + "/" + owned
	}
	var jobs []tracker.Job
	truncated := false
	_, err = telemetry.Call(ctx, e.Telemetry, telemetry.CallSystemTracker, "search", func(ctx context.Context) (struct{}, error) {
		var err error
		if jobs, err = s.Search(ctx, asked); errors.Is(err, tracker.ErrMorePages) {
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
		if it.Lane != lane.Name || e.repoOf(it) != repo {
			return false, nil
		}
		return true, e.foundAgain(ctx, lane, it, j)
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
		Key: key, Kind: lane.Kind, Lane: lane.Name, Ticket: ref, Tracker: name, Signals: j.Signals,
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
