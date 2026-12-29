package engine_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/tracker"
)

// scanForge is a fakeForge with code scanning.
type scanForge struct {
	*fakeForge
	alerts   []forge.Alert
	analysed time.Time
	err      error
	// joined is an alert the search did not see: only a read of one tool's alerts, a job's, does.
	joined []forge.Alert
}

func (s *scanForge) CodeAlerts(_ context.Context, _, tool string) ([]forge.Alert, error) {
	var out []forge.Alert
	for _, a := range s.alerts {
		if tool == "" || a.Tool == tool {
			out = append(out, a)
		}
	}
	if tool != "" {
		out = append(out, s.joined...)
	}
	return out, s.err
}

func (s *scanForge) CodeAnalysed(context.Context, string, string, string) (time.Time, error) {
	return s.analysed, s.err
}

const scanLanes = `version: 1
defaults: {executor: process}
lanes:
  code-scanning:
    kind: originate
    intake: [{every: 24h, tracker: ghcodescan}]
    run: {runner: command, command: {argv: [sh, -c, "cp {task_file} {run_dir}/seen.md; gofmt -w ./internal/format"]}}
    when: {converged: open_pr}
`

func alert(n int, severity string) forge.Alert {
	return forge.Alert{Number: n, Rule: "go/path-injection", Tool: "CodeQL", Severity: severity,
		Path: "internal/format/f.go", Line: 2, Message: "Uncontrolled data\nin a path.", URL: "https://github.com/o/r/security/code-scanning/" + string(rune('0'+n))}
}

const scanKey = "item/github.com/code-scanning:o:r:CodeQL:go~path-injection"

func scanning(t *testing.T) (*harness, *scanForge) {
	t.Helper()
	h := newHarness(t)
	h.f.lanes = scanLanes
	s := &scanForge{fakeForge: h.f, alerts: []forge.Alert{alert(1, "high"), alert(2, "critical"), alert(3, "medium"), alert(4, "")}}
	h.e.Forge = s
	return h, s
}

func (h *harness) pass(t *testing.T, d time.Duration) {
	t.Helper()
	h.advance(d)
	h.e.ResetPolicies()
	if err := h.e.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.RunDue(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) at(t *testing.T, key string, state item.State) item.Item {
	t.Helper()
	it, _, err := lease.Load(context.Background(), h.e.Store, key)
	if err != nil {
		t.Fatal(err)
	}
	if it.State != state {
		t.Fatalf("%s is %s (%s), want %s", key, it.State, it.Reason, state)
	}
	return it
}

func (h *harness) merge(pr int) {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	now := h.e.Now()
	h.f.prs[pr].State, h.f.prs[pr].Merged, h.f.prs[pr].MergedAt = "closed", true, &now
}

// TestCodeScanningAlertsAreOneJobPerRule: the alerts of a rule are one item and one pull request;
// a merge that does not clear them starts a second round; alerts gone finishes it.
func TestCodeScanningAlertsAreOneJobPerRule(t *testing.T) {
	h, s := scanning(t)
	h.pass(t, 0)
	it := h.at(t, scanKey, item.Proposed)
	if !slices.Equal(it.Signals, []string{"1", "2"}) || it.Tracker != "ghcodescan" || it.Branch != "ynf/code-scanning-o-r-codeql-go-path-injection" {
		t.Fatalf("%+v", it)
	}
	if len(h.f.opened) != 1 || !strings.Contains(h.f.opened[0].Body, "For github.com/code-scanning:o:r:CodeQL:go~path-injection") {
		t.Fatalf("%+v", h.f.opened)
	}
	// Merged, and the next analysis still finds the alerts: a second round.
	h.merge(it.PR)
	h.pass(t, 10*time.Minute)
	h.at(t, scanKey, item.Merged)
	s.analysed = h.e.Now().Add(time.Hour)
	h.pass(t, 25*time.Hour)
	h.pass(t, time.Minute)
	second := h.at(t, scanKey+"/round-2", item.Proposed)
	if second.Uncleared != 1 {
		t.Fatalf("%+v", second)
	}
	// Merged and rescanned clean: done.
	h.merge(second.PR)
	h.pass(t, 10*time.Minute)
	s.alerts = nil
	h.pass(t, time.Hour)
	h.at(t, scanKey+"/round-2", item.Done)
}

// TestAnAlertThatJoinsBeforeARunIsInTheRunsSignals.
func TestAnAlertThatJoinsBeforeARunIsInTheRunsSignals(t *testing.T) {
	h, s := scanning(t)
	s.joined = []forge.Alert{alert(5, "high")}
	h.pass(t, 0)
	it := h.at(t, scanKey, item.Proposed)
	if !slices.Equal(it.Signals, []string{"1", "2", "5"}) {
		t.Fatalf("%v", it.Signals)
	}
}

// TestCodeScanningThatCannotBeReadIsAnError, never no alerts.
func TestCodeScanningThatCannotBeReadIsAnError(t *testing.T) {
	h, s := scanning(t)
	s.err = errors.New("o/r: code scanning alerts cannot be read (403)")
	if err := h.e.Sweep(context.Background()); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatal(err)
	}
	conns, err := h.e.Connections(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range conns {
		if c.Name == "ghcodescan" {
			if c.OK || !strings.Contains(c.Detail, "403") {
				t.Fatalf("%+v", c)
			}
			return
		}
	}
	t.Fatalf("no ghcodescan connection: %+v", conns)
}

// TestADeclaredCodeScanningTrackerLeavesTheForgesIssuesAlone.
func TestADeclaredCodeScanningTrackerLeavesTheForgesIssuesAlone(t *testing.T) {
	h, _ := scanning(t)
	h.e.Repos = nil
	h.e.ConfigRepo = "example-org/factory"
	h.f.setFile("example-org/factory", ".agents/factory/lanes.yaml", nil)
	h.f.setFile("example-org/factory", ".agents/factory/factory.yaml", []byte(
		"version: 1\nrepos: [o/r]\ntrackers:\n  ghcodescan: {provider: github, source: code-scanning, min_severity: critical, group_by: alert}\n"))
	h.pass(t, 0)
	it := h.at(t, scanKey+":2", item.Proposed)
	if !slices.Equal(it.Signals, []string{"2"}) {
		t.Fatalf("%+v", it)
	}
	h.f.labels[7] = []string{"bug"}
	if _, _, err := h.e.Ticket(context.Background(), ref("github.com", "o/r#7")); err != nil {
		t.Fatalf("the forge's issues: %v", err)
	}
	// A reference with no tracker name still reads the job.
	tk, text, err := h.e.Ticket(context.Background(), ref("github.com", it.Ticket.Key))
	if err != nil || tk.State != "open" || !slices.Equal(tk.Labels, []string{"rule:go/path-injection", "severity:critical", "tool:CodeQL"}) ||
		!strings.Contains(text.Body, "- internal/format/f.go:2: Uncontrolled data in a path.") {
		t.Fatalf("%+v %q %v", tk, text.Body, err)
	}
}

func ref(host, key string) tracker.Ref { return tracker.Ref{Host: host, Key: key} }
