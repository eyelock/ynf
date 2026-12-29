// Package codescan is the code scanning tracker (ADR-003): GitHub's code scanning alerts as work,
// one job per rule. It reads through the forge the repository is on, with ynf's token for it, and
// writes nothing: an alert takes no comment and no label.
package codescan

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
)

// Name is the tracker a lane can use without declaring it, with the default settings.
const Name = "ghcodescan"

// Source is the source a factory.yaml github tracker names.
const Source = "code-scanning"

// keyPrefix starts every key, so a key alone says it is a code scanning job.
const keyPrefix = Source + ":"

// severities are the security severity levels, lowest first.
var severities = []string{"low", "medium", "high", "critical"}

// Config is a code scanning tracker as factory.yaml declares it.
type Config struct {
	Provider string `json:"provider"`
	Source   string `json:"source"`
	// MinSeverity leaves out alerts below this security severity level, and those with none;
	// default high.
	MinSeverity string `json:"min_severity"`
	// GroupBy is what one job holds: every alert of a rule (the default), or one alert.
	GroupBy string `json:"group_by"`
	// RecheckAfter is how long after a merge an alert may stay open (default 24h).
	RecheckAfter string `json:"recheck_after"`
}

// Default is the configuration of the undeclared tracker.
func Default() Config {
	return Config{Provider: "github", Source: Source, MinSeverity: "high", GroupBy: "rule"}
}

// Parse reads a factory.yaml tracker entry, filling in the defaults.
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
	if c.Source != Source {
		return c, fmt.Errorf("source %q: a github tracker's source is %s", c.Source, Source)
	}
	if !slices.Contains(severities, c.MinSeverity) {
		return c, fmt.Errorf("min_severity %q, want one of %s", c.MinSeverity, strings.Join(severities, ", "))
	}
	if c.GroupBy != "rule" && c.GroupBy != "alert" {
		return c, fmt.Errorf("group_by %q, want rule or alert", c.GroupBy)
	}
	if c.RecheckAfter != "" {
		if d, err := policy.ParseDuration(c.RecheckAfter); err != nil || d < 0 {
			return c, fmt.Errorf("recheck_after %q is not a duration", c.RecheckAfter)
		}
	}
	return c, nil
}

// Forge is what the tracker needs of a repository's forge.
type Forge interface {
	forge.CodeScanner
	DefaultBranch(ctx context.Context, repo string) (string, error)
}

// Tracker is the code scanning alerts of the repositories on one forge.
type Tracker struct {
	cfg  Config
	host string
	fg   Forge
}

// New is the tracker for the forge at host.
func New(c Config, host string, fg Forge) *Tracker { return &Tracker{cfg: c, host: host, fg: fg} }

// IsKey reports whether key is a code scanning job's.
func IsKey(key string) bool { return strings.HasPrefix(key, keyPrefix) }

// Repo is the owner/name of the repository a code scanning job's key names; ok is false for any
// other key. The key names no forge.
func Repo(key string) (repo string, ok bool) {
	j, err := parseKey(key)
	return j.repo, err == nil
}

// job is what a key names: a rule of a tool in a repository, or one alert of it.
type job struct {
	repo, tool, rule string
	alert            int
}

// part makes a tool's or a rule's name safe in a key: no space, no slash (so a reference can be
// written <tracker>/<key>), no # (which ends an issue key) and no "..", which a branch cannot hold.
func part(s string) string {
	s = strings.ReplaceAll(url.PathEscape(s), ":", "%3A")
	s = strings.ReplaceAll(s, "~", "%7E")
	s = strings.ReplaceAll(s, "%2F", "~")
	return strings.ReplaceAll(s, "..", ".%2E")
}

// key is the job's: code-scanning:owner:name:tool:rule, and :number when a job is one alert.
func key(repo string, tool, rule string, alert int) string {
	owner, name, _ := strings.Cut(repo, "/")
	k := keyPrefix + owner + ":" + name + ":" + part(tool) + ":" + part(rule)
	if alert > 0 {
		k += ":" + strconv.Itoa(alert)
	}
	return k
}

var errKey = errors.New("not a code scanning key (code-scanning:owner:name:tool:rule)")

func parseKey(k string) (job, error) {
	f := strings.Split(k, ":")
	if !IsKey(k) || len(f) < 5 || len(f) > 6 {
		return job{}, fmt.Errorf("%q: %w", k, errKey)
	}
	unpart := func(s string) (string, error) { return url.PathUnescape(strings.ReplaceAll(s, "~", "%2F")) }
	j := job{repo: f[1] + "/" + f[2]}
	var err error
	if j.tool, err = unpart(f[3]); err != nil {
		return job{}, fmt.Errorf("%q: %w", k, errKey)
	}
	if j.rule, err = unpart(f[4]); err != nil {
		return job{}, fmt.Errorf("%q: %w", k, errKey)
	}
	if len(f) == 6 {
		if j.alert, err = strconv.Atoi(f[5]); err != nil || j.alert <= 0 {
			return job{}, fmt.Errorf("%q: %w", k, errKey)
		}
	}
	return j, nil
}

// wanted reports whether an alert is severe enough to be work.
func (t *Tracker) wanted(a forge.Alert) bool {
	return a.Rule != "" && slices.Index(severities, a.Severity) >= slices.Index(severities, t.cfg.MinSeverity)
}

// name is a repository's owner/name, without the forge's host.
func name(repo string) string {
	if p := strings.Split(repo, "/"); len(p) == 3 {
		return p[1] + "/" + p[2]
	}
	return repo
}

// Searching implements tracker.Searcher.
func (t *Tracker) Searching() tracker.Search {
	return tracker.Search{Can: true, Scoped: true, NamesRepo: true}
}

// Search implements tracker.Searcher.
func (t *Tracker) Search(ctx context.Context, repo string) ([]tracker.Job, error) {
	repo = name(repo)
	alerts, err := t.fg.CodeAlerts(ctx, repo, "")
	if err != nil {
		return nil, err
	}
	slices.SortFunc(alerts, func(a, b forge.Alert) int { return a.Number - b.Number })
	var jobs []tracker.Job
	at := map[string]int{}
	for _, a := range alerts {
		if !t.wanted(a) {
			continue
		}
		n := 0
		if t.cfg.GroupBy == "alert" {
			n = a.Number
		}
		k := key(repo, a.Tool, a.Rule, n)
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

// Get implements tracker.Tracker: a job is open while any alert in it is open, so one with none,
// all fixed or dismissed, is closed.
func (t *Tracker) Get(ctx context.Context, k string) (facts.Ticket, tracker.Text, error) {
	j, err := parseKey(k)
	if err != nil {
		return facts.Ticket{}, tracker.Text{}, err
	}
	all, err := t.fg.CodeAlerts(ctx, j.repo, j.tool)
	if err != nil {
		return facts.Ticket{}, tracker.Text{}, err
	}
	var alerts []forge.Alert
	for _, a := range all {
		if a.Tool == j.tool && a.Rule == j.rule && (j.alert == 0 || a.Number == j.alert) && t.wanted(a) {
			alerts = append(alerts, a)
		}
	}
	slices.SortFunc(alerts, func(a, b forge.Alert) int { return a.Number - b.Number })

	ft := facts.Ticket{Key: k, State: "open", Repo: t.host + "/" + j.repo, Labels: []string{}}
	if len(alerts) == 0 {
		ft.State = "closed"
	}
	branch, err := t.fg.DefaultBranch(ctx, j.repo)
	if err != nil {
		return facts.Ticket{}, tracker.Text{}, fmt.Errorf("%s: its default branch: %w", j.repo, err)
	}
	at, err := t.fg.CodeAnalysed(ctx, j.repo, branch, j.tool)
	if err != nil {
		return facts.Ticket{}, tracker.Text{}, err
	}
	if !at.IsZero() {
		ft.CheckedAt = &at
	}

	ft.Labels = []string{"rule:" + label(j.rule), "tool:" + label(j.tool)}
	top := -1
	var body strings.Builder
	for _, a := range alerts {
		ft.Signals = append(ft.Signals, strconv.Itoa(a.Number))
		top = max(top, slices.Index(severities, a.Severity))
		fmt.Fprintf(&body, "- %s:%d: %s\n  %s\n", a.Path, a.Line, strings.Join(strings.Fields(a.Message), " "), a.URL)
	}
	if top >= 0 {
		ft.Labels = append(ft.Labels, "severity:"+severities[top])
	}
	slices.Sort(ft.Labels)
	return ft, tracker.Text{
		Title: fmt.Sprintf("Fix code scanning alerts for %s (%s)", j.rule, j.tool),
		Body:  body.String(),
		URL:   fmt.Sprintf("https://%s/%s/security/code-scanning?query=%s", t.host, j.repo, url.QueryEscape("is:open rule:"+j.rule)),
	}, nil
}

// label makes a name one a label can hold.
func label(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._/-", r) {
			return r
		}
		return '-'
	}, s)
}

// Check reports whether the alerts of repo can be read, for ynf trackers and doctor.
func (t *Tracker) Check(ctx context.Context, repo string) error {
	_, err := t.fg.CodeAlerts(ctx, name(repo), "")
	return err
}

// Comment implements tracker.Tracker; Takes says it is never called.
func (t *Tracker) Comment(context.Context, string, string, string) error {
	return errors.New("code scanning alerts take no comments")
}

// Label implements tracker.Tracker; Takes says it is never called.
func (t *Tracker) Label(context.Context, string, []string, []string) error {
	return errors.New("code scanning alerts take no labels")
}

// Takes implements tracker.Limited.
func (t *Tracker) Takes() tracker.Takes { return tracker.Takes{} }

// Completion implements tracker.Completing: the work is finished when the alerts clear.
func (t *Tracker) Completion() tracker.Completion {
	after := tracker.DefaultRecheckAfter
	if t.cfg.RecheckAfter != "" {
		after, _ = policy.ParseDuration(t.cfg.RecheckAfter) // Parse checked it
	}
	return tracker.Completion{Cleared: true, RecheckAfter: after, ReportsCheckedAt: true}
}
