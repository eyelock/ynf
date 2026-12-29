package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/item"
)

// wantAskedOnce is what a blocked run leaves: the item escalated after its one run, one comment
// that says why, and no failure counted, whatever the lane says to do about operator_error.
func wantAskedOnce(t *testing.T, h *harness, says ...string) item.Item {
	t.Helper()
	it := h.item(t, 1)
	if it.State != item.Escalated || it.LastRun == nil || it.LastRun.Outcome != "operator_error" || it.NextDue != nil {
		t.Fatalf("%s %q %+v", it.State, it.Reason, it.LastRun)
	}
	if len(it.Counters) != 0 {
		t.Errorf("counted as a failure: %v", it.Counters)
	}
	if len(h.f.comments) != 1 {
		t.Fatalf("comments: %q", h.f.comments)
	}
	for _, s := range says {
		if !strings.Contains(h.f.comments[0], s) {
			t.Errorf("the comment lacks %q:\n%s", s, h.f.comments[0])
		}
	}
	return it
}

// retriesOperatorErrors makes the agentic lane one that would retry an operator_error.
func retriesOperatorErrors(t *testing.T, h *harness) {
	t.Helper()
	twoVendors(t, h)
	lanes := strings.Replace(h.f.lanes, "ci_failed: {resume_with: ci_output, max: 2}", "outcome.operator_error: {retry: 3, then: escalate}", 1)
	if lanes == h.f.lanes {
		t.Fatal("no reaction to replace")
	}
	h.f.lanes = lanes
	h.e.ResetPolicies()
}

// TestARunWithAnUnsetKeyDoesNotStart: a variable the lane passes into its runs that is not set
// stops the run before anything starts, from run.env or the lane vendor's own keys.
func TestARunWithAnUnsetKeyDoesNotStart(t *testing.T) {
	for _, unset := range []string{claudeKey, "GH_READ_TOKEN"} {
		t.Run(unset, func(t *testing.T) {
			h := newHarness(t)
			calls := envYnh(t)
			retriesOperatorErrors(t, h)
			h.e.Getenv = func(k string) string {
				if k == unset {
					return ""
				}
				return "set"
			}
			h.f.labels[1] = []string{"ynf:agentic"}
			if err := h.e.Sweep(context.Background()); err != nil {
				t.Fatal(err)
			}
			wantAskedOnce(t, h, unset+" to its runs, which is not set")
			if got := ran(t, calls); got != "" {
				t.Errorf("ynh ran:\n%s", got)
			}
		})
	}
}

// TestARunWhoseKeyIsRejectedAsksAPerson: ynh's worker error for a refused key is not a failed fix.
// The reason is the one a live run with an invalid key gave.
func TestARunWhoseKeyIsRejectedAsksAPerson(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> \"" + calls + "\"\n" +
		`echo '{"exit_code":20,"reason":"worker error: claude: Invalid API key · Fix external API key (authentication failed: does the harness env_passthrough pass the vendor'"'"'s credentials?)","backend":"claude"}'` + "\nexit 20\n"
	if err := os.WriteFile(filepath.Join(dir, "ynh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	retriesOperatorErrors(t, h)
	h.f.labels[1] = []string{"ynf:agentic"}
	if err := h.e.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantAskedOnce(t, h, "rejected the run's key", "GH_READ_TOKEN, ANTHROPIC_API_KEY", "Invalid API key")
	if got := strings.Split(strings.TrimSpace(ran(t, calls)), "\n"); len(slices.DeleteFunc(got, func(l string) bool { return !strings.Contains(l, "agent run") })) != 1 {
		t.Errorf("want one run, got %q", got)
	}
}

// A command lane's run.env has to be set too.
func TestACommandRunWithAnUnsetVariableDoesNotStart(t *testing.T) {
	h := newHarness(t)
	h.f.lanes = strings.Replace(lanesYAML, `      runner: command
      command: {argv: [gofmt, -w, "./{label.pkg}"]}`, `      runner: command
      env: [GH_READ_TOKEN]
      command: {argv: [gofmt, -w, "./{label.pkg}"]}`, 1)
	h.e.ResetPolicies()
	h.e.Getenv = func(string) string { return "" }
	h.f.labels[1] = []string{"ynf:fmt", "pkg:internal/format"}
	if err := h.e.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantAskedOnce(t, h, "GH_READ_TOKEN to its runs, which is not set")
}
