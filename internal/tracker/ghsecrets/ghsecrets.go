// Package ghsecrets is the secret scanning tracker (ADR-003): GitHub's secret scanning alerts as
// work for a person, one job per alert. A leaked secret has to be revoked by a person, so only a
// notify lane may use it. ynf never reads, stores, logs or sends a secret's value: the forge asks
// GitHub to hide it and has no field for it.
package ghsecrets

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/eyelock/ynf/internal/facts"
	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/tracker"
	"github.com/eyelock/ynf/internal/tracker/ghkey"
)

// Name is the tracker a lane can use without declaring it.
const Name = "ghsecrets"

// Source is the source a factory.yaml github tracker names.
const Source = "secret-scanning"

const keyPrefix = Source + ":"

// Tracker is the secret scanning alerts of the repositories on one forge.
type Tracker struct {
	host string
	fg   forge.SecretScanner
}

// New is the tracker for the forge at host.
func New(host string, fg forge.SecretScanner) *Tracker { return &Tracker{host: host, fg: fg} }

// IsKey reports whether key is a secret scanning job's.
func IsKey(key string) bool { return strings.HasPrefix(key, keyPrefix) }

// Repo is the owner/name of the repository a job's key names; ok is false for any other key.
func Repo(key string) (repo string, ok bool) {
	repo, _, err := parseKey(key)
	return repo, err == nil
}

var errKey = errors.New("not a secret scanning key (secret-scanning:owner:name:number)")

func parseKey(k string) (repo string, number int, err error) {
	f := strings.Split(k, ":")
	if !IsKey(k) || len(f) != 4 {
		return "", 0, fmt.Errorf("%q: %w", k, errKey)
	}
	if number, err = strconv.Atoi(f[3]); err != nil || number <= 0 {
		return "", 0, fmt.Errorf("%q: %w", k, errKey)
	}
	return f[1] + "/" + f[2], number, nil
}

// Searching implements tracker.Searcher.
func (t *Tracker) Searching() tracker.Search {
	return tracker.Search{Can: true, Scoped: true, NamesRepo: true}
}

// Search implements tracker.Searcher.
func (t *Tracker) Search(ctx context.Context, repo string) ([]tracker.Job, error) {
	repo = ghkey.Name(repo)
	alerts, err := t.fg.SecretAlerts(ctx, repo)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(alerts, func(a, b forge.SecretAlert) int { return a.Number - b.Number })
	owner, name, _ := strings.Cut(repo, "/")
	var jobs []tracker.Job
	for _, a := range alerts {
		n := strconv.Itoa(a.Number)
		jobs = append(jobs, tracker.Job{Key: keyPrefix + owner + ":" + name + ":" + n, Signals: []string{n}})
	}
	return jobs, nil
}

// Get implements tracker.Tracker: a job is open until its alert is resolved.
func (t *Tracker) Get(ctx context.Context, k string) (facts.Ticket, tracker.Text, error) {
	repo, number, err := parseKey(k)
	if err != nil {
		return facts.Ticket{}, tracker.Text{}, err
	}
	a, err := t.fg.SecretAlert(ctx, repo, number)
	if err != nil {
		return facts.Ticket{}, tracker.Text{}, err
	}
	ft := facts.Ticket{Key: k, State: "closed", Repo: t.host + "/" + repo,
		Labels: []string{"secret:" + ghkey.Label(a.Type)}, Signals: []string{strconv.Itoa(number)}}
	if a.Open {
		ft.State = "open"
	}
	return ft, tracker.Text{
		Title: fmt.Sprintf("Revoke a leaked secret (%s)", a.Name),
		Body:  "Revoke the secret, then resolve the alert.\n" + a.URL + "\n",
		URL:   a.URL,
	}, nil
}

// Check reports whether the alerts of repo can be read, for ynf trackers and doctor.
func (t *Tracker) Check(ctx context.Context, repo string) error {
	_, err := t.fg.SecretAlerts(ctx, ghkey.Name(repo))
	return err
}

// Comment implements tracker.Tracker; Takes says it is never called.
func (t *Tracker) Comment(context.Context, string, string, string) error {
	return errors.New("secret scanning alerts take no comments")
}

// Label implements tracker.Tracker; Takes says it is never called.
func (t *Tracker) Label(context.Context, string, []string, []string) error {
	return errors.New("secret scanning alerts take no labels")
}

// Takes implements tracker.Limited.
func (t *Tracker) Takes() tracker.Takes { return tracker.Takes{} }

// Completion implements tracker.Completing: the work is finished when the alert is resolved.
func (t *Tracker) Completion() tracker.Completion {
	return tracker.Completion{Cleared: true, RecheckAfter: tracker.DefaultRecheckAfter}
}
