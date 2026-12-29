// Package ghdeps is the Dependabot alerts tracker (ADR-003): GitHub's dependency alerts as work,
// one job per package. It reads through the forge the repository is on, with ynf's token for it,
// and writes nothing: an alert takes no comment and no label.
package ghdeps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/eyelock/ynf/internal/facts"
	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/tracker"
	"github.com/eyelock/ynf/internal/tracker/ghkey"
)

// Name is the tracker a lane can use without declaring it, with the default settings.
const Name = "ghdeps"

// Source is the source a factory.yaml github tracker names.
const Source = "dependabot"

const keyPrefix = Source + ":"

var severities = []string{"low", "medium", "high", "critical"}

// Config is a Dependabot tracker as factory.yaml declares it.
type Config struct {
	Provider string `json:"provider"`
	Source   string `json:"source"`
	// RecheckAfter is how long after a merge an alert may stay open (default 24h).
	RecheckAfter string `json:"recheck_after"`
}

// Default is the configuration of the undeclared tracker.
func Default() Config { return Config{Provider: "github", Source: Source} }

// Parse reads a factory.yaml tracker entry.
func Parse(m map[string]any) (Config, error) {
	c := Default()
	b, err := json.Marshal(m)
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("tracker: %w", err)
	}
	if c.RecheckAfter != "" {
		if d, err := policy.ParseDuration(c.RecheckAfter); err != nil || d < 0 {
			return c, fmt.Errorf("recheck_after %q is not a duration", c.RecheckAfter)
		}
	}
	return c, nil
}

// Tracker is the Dependabot alerts of the repositories on one forge.
type Tracker struct {
	cfg  Config
	host string
	fg   forge.DependencyScanner
}

// New is the tracker for the forge at host.
func New(c Config, host string, fg forge.DependencyScanner) *Tracker {
	return &Tracker{cfg: c, host: host, fg: fg}
}

// IsKey reports whether key is a Dependabot job's.
func IsKey(key string) bool { return strings.HasPrefix(key, keyPrefix) }

// Repo is the owner/name of the repository a job's key names; ok is false for any other key.
func Repo(key string) (repo string, ok bool) {
	j, err := parseKey(key)
	return j.repo, err == nil
}

// job is what a key names: a package of an ecosystem in a repository.
type job struct{ repo, ecosystem, pkg string }

func key(repo, ecosystem, pkg string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return keyPrefix + owner + ":" + name + ":" + ghkey.Part(ecosystem) + ":" + ghkey.Part(pkg)
}

var errKey = errors.New("not a Dependabot key (dependabot:owner:name:ecosystem:package)")

func parseKey(k string) (job, error) {
	f := strings.Split(k, ":")
	if !IsKey(k) || len(f) != 5 {
		return job{}, fmt.Errorf("%q: %w", k, errKey)
	}
	j := job{repo: f[1] + "/" + f[2]}
	var err1, err2 error
	j.ecosystem, err1 = ghkey.Unpart(f[3])
	j.pkg, err2 = ghkey.Unpart(f[4])
	if err1 != nil || err2 != nil {
		return job{}, fmt.Errorf("%q: %w", k, errKey)
	}
	return j, nil
}

// alerts is the repository's open alerts that have a patched version to move to, oldest first.
func (t *Tracker) alerts(ctx context.Context, repo string) ([]forge.DependencyAlert, error) {
	all, err := t.fg.DependencyAlerts(ctx, repo)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(a forge.DependencyAlert) bool { return a.Package == "" || a.Patched == "" })
	slices.SortFunc(all, func(a, b forge.DependencyAlert) int { return a.Number - b.Number })
	return all, nil
}

// Searching implements tracker.Searcher.
func (t *Tracker) Searching() tracker.Search {
	return tracker.Search{Can: true, Scoped: true, NamesRepo: true}
}

// Search implements tracker.Searcher.
func (t *Tracker) Search(ctx context.Context, repo string) ([]tracker.Job, error) {
	repo = ghkey.Name(repo)
	alerts, err := t.alerts(ctx, repo)
	if err != nil {
		return nil, err
	}
	var jobs []tracker.Job
	at := map[string]int{}
	for _, a := range alerts {
		k := key(repo, a.Ecosystem, a.Package)
		i, ok := at[k]
		if !ok {
			i = len(jobs)
			at[k] = i
			jobs = append(jobs, tracker.Job{Key: k})
		}
		jobs[i].Signals = append(jobs[i].Signals, strconv.Itoa(a.Number))
	}
	return jobs, nil
}

// Get implements tracker.Tracker: a job is open while any alert of its package is open and has a
// patched version.
func (t *Tracker) Get(ctx context.Context, k string) (facts.Ticket, tracker.Text, error) {
	j, err := parseKey(k)
	if err != nil {
		return facts.Ticket{}, tracker.Text{}, err
	}
	all, err := t.alerts(ctx, j.repo)
	if err != nil {
		return facts.Ticket{}, tracker.Text{}, err
	}
	ft := facts.Ticket{Key: k, State: "closed", Repo: t.host + "/" + j.repo,
		Labels: []string{"ecosystem:" + ghkey.Label(j.ecosystem), "package:" + ghkey.Label(j.pkg)}}
	top := -1
	var body strings.Builder
	for _, a := range all {
		if a.Ecosystem != j.ecosystem || a.Package != j.pkg {
			continue
		}
		ft.State = "open"
		ft.Signals = append(ft.Signals, strconv.Itoa(a.Number))
		top = max(top, slices.Index(severities, a.Severity))
		fmt.Fprintf(&body, "- %s: %s %s is vulnerable; first patched version %s: %s\n  %s\n",
			a.Manifest, a.Package, a.Affected, a.Patched, strings.Join(strings.Fields(a.Summary), " "), a.URL)
	}
	if top >= 0 {
		ft.Labels = append(ft.Labels, "severity:"+severities[top])
	}
	slices.Sort(ft.Labels)
	return ft, tracker.Text{
		Title: fmt.Sprintf("Update %s to fix Dependabot alerts (%s)", j.pkg, j.ecosystem),
		Body:  body.String(),
		URL:   fmt.Sprintf("https://%s/%s/security/dependabot?q=%s", t.host, j.repo, url.QueryEscape("is:open package:"+j.pkg)),
	}, nil
}

// Check reports whether the alerts of repo can be read, for ynf trackers and doctor.
func (t *Tracker) Check(ctx context.Context, repo string) error {
	_, err := t.fg.DependencyAlerts(ctx, ghkey.Name(repo))
	return err
}

// Comment implements tracker.Tracker; Takes says it is never called.
func (t *Tracker) Comment(context.Context, string, string, string) error {
	return errors.New("a Dependabot alert takes no comments")
}

// Label implements tracker.Tracker; Takes says it is never called.
func (t *Tracker) Label(context.Context, string, []string, []string) error {
	return errors.New("a Dependabot alert takes no labels")
}

// Takes implements tracker.Limited.
func (t *Tracker) Takes() tracker.Takes { return tracker.Takes{} }

// Completion implements tracker.Completing: the work is finished when the alerts clear. GitHub
// says nothing about when it last looked.
func (t *Tracker) Completion() tracker.Completion {
	after := tracker.DefaultRecheckAfter
	if t.cfg.RecheckAfter != "" {
		after, _ = policy.ParseDuration(t.cfg.RecheckAfter) // Parse checked it
	}
	return tracker.Completion{Cleared: true, RecheckAfter: after}
}
