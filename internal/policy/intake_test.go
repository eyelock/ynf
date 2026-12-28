package policy_test

import (
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/policy"
)

func intakeLanes(kind, intake string) []byte {
	return []byte("version: 1\nlanes:\n  a:\n    kind: " + kind + "\n    intake: [" + intake + "]\n    when: {converged: open_pr}\n    run: {runner: command, command: {argv: [x]}}\n")
}

// TestTrackerIntakes: a tracker intake is {tracker, every}, is not an adopt lane's, and
// jira.search is accepted with a note of what to use instead.
func TestTrackerIntakes(t *testing.T) {
	f, err := policy.Load(intakeLanes("originate", "{tracker: jira, every: 5m}"))
	if err != nil {
		t.Fatal(err)
	}
	if in := f.Lanes["a"].Intake[0]; in.Tracker != "jira" || len(f.Notes()) != len(f.VendorNotes()) {
		t.Fatalf("%+v %v", in, f.Notes())
	}
	if _, err := policy.Load(intakeLanes("adopt", "{tracker: jira, every: 5m}")); err == nil || !strings.Contains(err.Error(), "adopt lane takes pull requests") {
		t.Fatal(err)
	}
	for _, bad := range []string{"{tracker: jira}", "{tracker: jira, every: 5m, search: x}", `{tracker: "", every: 5m}`} {
		if _, err := policy.Load(intakeLanes("originate", bad)); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
	f, err = policy.Load(intakeLanes("originate", `{jira.search: "project = X", every: 5m}`))
	if err != nil {
		t.Fatal(err)
	}
	n := f.Notes()
	if len(n) != 1 || n[0].Code != policy.CodeIntakeSkipped || n[0].Path != "/lanes/a/intake/0/jira.search" || !strings.Contains(n[0].Message, "{tracker: <name>") {
		t.Fatalf("%+v", n)
	}
}
