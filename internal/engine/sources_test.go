package engine_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/engine"
	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/item"
)

// alertForge is a fakeForge with Dependabot and secret scanning alerts.
type alertForge struct {
	*fakeForge
	deps    []forge.DependencyAlert
	secrets []forge.SecretAlert
	err     error
}

func (a *alertForge) DependencyAlerts(context.Context, string) ([]forge.DependencyAlert, error) {
	return slices.Clone(a.deps), a.err
}

func (a *alertForge) SecretAlerts(context.Context, string) ([]forge.SecretAlert, error) {
	var out []forge.SecretAlert
	for _, s := range a.secrets {
		if s.Open {
			out = append(out, s)
		}
	}
	return out, a.err
}

func (a *alertForge) SecretAlert(_ context.Context, _ string, n int) (forge.SecretAlert, error) {
	for _, s := range a.secrets {
		if s.Number == n {
			return s, a.err
		}
	}
	return forge.SecretAlert{}, errors.New("no such alert")
}

func alerting(t *testing.T, lanes string) (*harness, *alertForge) {
	t.Helper()
	h := newHarness(t)
	h.f.lanes = lanes
	a := &alertForge{fakeForge: h.f}
	h.e.Forge = a
	return h, a
}

// alertOnly is an alertForge's alerts alone, to put beside another fake's methods.
type alertOnly struct{ a *alertForge }

func (o *alertOnly) SecretAlerts(ctx context.Context, repo string) ([]forge.SecretAlert, error) {
	return o.a.SecretAlerts(ctx, repo)
}

func (o *alertOnly) SecretAlert(ctx context.Context, repo string, n int) (forge.SecretAlert, error) {
	return o.a.SecretAlert(ctx, repo, n)
}

const depLanes = `version: 1
defaults: {executor: process}
lanes:
  deps:
    kind: originate
    intake: [{every: 24h, tracker: ghdeps}]
    run: {runner: command, command: {argv: [gofmt, -w, ./internal/format]}}
    when: {converged: open_pr}
`

func dep(n int, pkg, patched string) forge.DependencyAlert {
	return forge.DependencyAlert{Number: n, Ecosystem: "npm", Package: pkg, Patched: patched, Affected: "< 2.0.0",
		Severity: "high", Manifest: "package.json", Summary: "Bad\nthing.", URL: "https://github.com/o/r/security/dependabot/1"}
}

// TestDependabotAlertsAreOneJobPerPackage, leaving out those with no patched version.
func TestDependabotAlertsAreOneJobPerPackage(t *testing.T) {
	h, a := alerting(t, depLanes)
	a.deps = []forge.DependencyAlert{dep(1, "@scope/lib", "2.0.0"), dep(2, "@scope/lib", "2.1.0"), dep(3, "unpatched", "")}
	h.pass(t, 0)
	key := "item/github.com/dependabot:o:r:npm:@scope~lib"
	it := h.at(t, key, item.Proposed)
	if !slices.Equal(it.Signals, []string{"1", "2"}) || it.Tracker != "ghdeps" {
		t.Fatalf("%+v", it)
	}
	if len(h.f.opened) != 1 {
		t.Fatalf("%+v", h.f.opened)
	}
	tk, text, err := h.e.Ticket(context.Background(), ref("github.com", it.Ticket.Key), "")
	if err != nil || tk.State != "open" || !slices.Equal(tk.Labels, []string{"ecosystem:npm", "package:-scope/lib", "severity:high"}) ||
		!strings.Contains(text.Body, "first patched version 2.0.0: Bad thing.") {
		t.Fatalf("%+v %q %v", tk, text.Body, err)
	}
}

const secretLanes = `version: 1
lanes:
  secrets:
    kind: notify
    intake: [{every: 1h, tracker: ghsecrets}]
`

const secretKey = "item/github.com/secret-scanning:o:r:7"

// TestASecretAlertTellsAPersonOnceAndClosesWhenResolved, with no run.
func TestASecretAlertTellsAPersonOnceAndClosesWhenResolved(t *testing.T) {
	h, a := alerting(t, secretLanes)
	issues := &issueForge{fakeForge: h.f}
	h.e.Forge = struct {
		*issueForge
		*alertOnly
	}{issues, &alertOnly{a}}
	h.e.Repos = nil
	h.e.ConfigRepo = "example-org/factory"
	h.f.setFile("example-org/factory", ".agents/factory/lanes.yaml", nil)
	h.f.setFile("example-org/factory", ".agents/factory/factory.yaml", []byte(
		"version: 1\nrepos: [o/r]\nescalations: {repo: o/private}\n"))
	a.secrets = []forge.SecretAlert{{Number: 7, Open: true, Type: "github_pat", Name: "GitHub token", URL: "https://github.com/o/r/security/secret-scanning/7"}}
	h.pass(t, 0)
	h.at(t, secretKey, item.Escalated)
	for range 3 {
		h.pass(t, 25*time.Hour)
	}
	h.at(t, secretKey, item.Escalated)
	if len(issues.issues) != 1 || len(h.f.opened) != 0 {
		t.Fatalf("told %d times, %d pull requests", len(issues.issues), len(h.f.opened))
	}
	a.secrets[0].Open = false
	h.pass(t, 25*time.Hour)
	h.at(t, secretKey, item.Closed)
	// Reopened: a new round, and a person is told again.
	a.secrets[0].Open = true
	h.pass(t, 25*time.Hour)
	h.at(t, secretKey+"/round-2", item.Escalated)
	if len(issues.issues) != 2 || len(h.f.opened) != 0 {
		t.Fatalf("told %d times, %d pull requests", len(issues.issues), len(h.f.opened))
	}
}

// TestASecretTrackerIsRefusedOnALaneThatRuns, on the sweep and on validation.
func TestASecretTrackerIsRefusedOnALaneThatRuns(t *testing.T) {
	h, a := alerting(t, strings.Replace(depLanes, "tracker: ghdeps", "tracker: ghsecrets", 1))
	a.secrets = []forge.SecretAlert{{Number: 7, Open: true}}
	err := h.e.Sweep(context.Background())
	if err == nil || !strings.Contains(err.Error(), "only for a lane of kind notify") {
		t.Fatal(err)
	}
	if len(h.f.opened) != 0 {
		t.Fatal(h.f.opened)
	}
}

// TestAPersonWhoCouldNotBeToldIsToldLater: with nowhere to open the issue, the item waits.
func TestAPersonWhoCouldNotBeToldIsToldLater(t *testing.T) {
	h, a := alerting(t, secretLanes)
	a.secrets = []forge.SecretAlert{{Number: 7, Open: true}}
	h.pass(t, 0)
	h.at(t, secretKey, item.Ready)
	h.pass(t, 25*time.Hour)
	h.at(t, secretKey, item.Ready)
}

const issueLanes = `version: 1
lanes:
  triage:
    kind: notify
    intake: [{every: 1h, tracker: ghissues}]
`

// TestAnIssuesTrackerFindsTheRepositorysIssuesAndComments on them.
func TestAnIssuesTrackerFindsTheRepositorysIssuesAndComments(t *testing.T) {
	h := newHarness(t)
	h.e.Repos = nil
	h.e.ConfigRepo = "example-org/factory"
	h.f.setFile("example-org/factory", ".agents/factory/lanes.yaml", nil)
	h.f.lanes = issueLanes
	h.f.setFile("example-org/factory", ".agents/factory/factory.yaml", []byte(
		"version: 1\nrepos: [o/r]\ntrackers:\n  ghissues: {provider: github, source: issues, query: 'label:bug'}\n"))
	h.f.labels[7] = []string{"bug"}
	h.pass(t, 0)
	h.at(t, "item/github.com/o/r/issues/7", item.Escalated)
	h.pass(t, 25*time.Hour)
	if len(h.f.comments) != 1 || !strings.Contains(h.f.comments[0], "needs a person") {
		t.Fatal(h.f.comments)
	}
	h.f.closed[7] = true
	h.pass(t, 25*time.Hour)
	h.at(t, "item/github.com/o/r/issues/7", item.Closed)
}

// TestASecretIsNeverRunEvenWhenItsLaneStopsBeingNotify.
func TestASecretIsNeverRunEvenWhenItsLaneStopsBeingNotify(t *testing.T) {
	h, a := alerting(t, secretLanes)
	a.secrets = []forge.SecretAlert{{Number: 7, Open: true}}
	h.pass(t, 0) // nowhere to tell anyone, so it waits as ready
	h.at(t, secretKey, item.Ready)
	h.f.lanes = strings.NewReplacer("deps:", "secrets:", "tracker: ghdeps", "github.search: none").Replace(depLanes)
	h.pass(t, 25*time.Hour)
	it := h.at(t, secretKey, item.Escalated)
	if len(h.f.opened) != 0 || !strings.Contains(it.LastRun.Detail, "never handed to a run") {
		t.Fatalf("%+v", it)
	}
}

// TestADeclaredSecretTrackerIsRefusedOnALaneThatRuns, whatever its name.
func TestADeclaredSecretTrackerIsRefusedOnALaneThatRuns(t *testing.T) {
	h, _ := alerting(t, strings.Replace(depLanes, "tracker: ghdeps", "tracker: leaks", 1))
	h.e.Repos = nil
	h.e.ConfigRepo = "example-org/factory"
	h.f.setFile("example-org/factory", ".agents/factory/lanes.yaml", nil)
	h.f.setFile("example-org/factory", ".agents/factory/factory.yaml", []byte(
		"version: 1\nrepos: [o/r]\ntrackers:\n  leaks: {provider: github, source: secret-scanning}\n"))
	if err := h.e.Sweep(context.Background()); err == nil || !strings.Contains(err.Error(), "only for a lane of kind notify") {
		t.Fatal(err)
	}
}

// TestStartRefusesASecret: by its key, before anything is created.
func TestStartRefusesASecret(t *testing.T) {
	h, _ := alerting(t, depLanes)
	_, err := h.e.Start(context.Background(), engine.StartRequest{Ref: ref("github.com", "secret-scanning:o:r:7"), Repo: "o/r"})
	if err == nil || !strings.Contains(err.Error(), "a person revokes it") {
		t.Fatal(err)
	}
}

// TestAProposalIsStillFinishedAfterItsLaneBecomesNotify: the merge is noticed by a sweep, and
// nothing more is run.
func TestAProposalIsStillFinishedAfterItsLaneBecomesNotify(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.f.labels[1] = []string{"ynf:fmt", "pkg:internal/format"}
	if err := h.e.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	h.f.lanes = "version: 1\nlanes:\n  fmt:\n    kind: notify\n    intake: [{github.search: \"label:ynf:fmt\", every: 5m}]\n"
	h.advance(time.Minute)
	h.e.ResetPolicies() // reads the lanes again
	if _, err := h.e.RunDue(ctx); err != nil {
		t.Fatal(err)
	}
	if it := h.item(t, 1); it.State != item.Proposed || it.NextDue == nil {
		t.Fatalf("open: %s, due %v (%s)", it.State, it.NextDue, it.Reason)
	}
	h.f.mu.Lock()
	h.f.prs[101].Merged, h.f.prs[101].State = true, "closed"
	h.f.mu.Unlock()
	h.advance(5 * time.Minute)
	if _, err := h.e.RunDue(ctx); err != nil {
		t.Fatal(err)
	}
	if it := h.item(t, 1); it.State != item.Done || len(h.f.opened) != 1 {
		t.Fatalf("merged: %s, %d pull requests (%s)", it.State, len(h.f.opened), it.Reason)
	}
}
