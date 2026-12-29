package tracker_test

import (
	"slices"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/tracker"
)

// TestChildEnv: a tracker's process gets PATH, HOME and the named variables that are set.
func TestChildEnv(t *testing.T) {
	t.Setenv("PATH", "/bin")
	t.Setenv("HOME", "/home/x")
	t.Setenv("TOKEN", "t")
	t.Setenv("OTHER", "o")
	env := tracker.ChildEnv([]string{"TOKEN", "YNF_TEST_UNSET"})
	for _, want := range []string{"PATH=/bin", "HOME=/home/x", "TOKEN=t"} {
		if !slices.Contains(env, want) {
			t.Errorf("%s is missing from %v", want, env)
		}
	}
	if slices.Contains(env, "OTHER=o") || slices.Contains(env, "YNF_TEST_UNSET=") {
		t.Fatal(env)
	}
}

func TestParseCompletion(t *testing.T) {
	for _, done := range []string{"", "merged"} {
		if c, err := tracker.ParseCompletion(done, "", false); err != nil || c.Cleared {
			t.Fatal(c, err)
		}
	}
	c, err := tracker.ParseCompletion("cleared", "", true)
	if err != nil || !c.Cleared || !c.ReportsCheckedAt || c.RecheckAfter != tracker.DefaultRecheckAfter {
		t.Fatal(c, err)
	}
	if c, err = tracker.ParseCompletion("cleared", "1h", false); err != nil || c.RecheckAfter != time.Hour {
		t.Fatal(c, err)
	}
	for _, bad := range [][2]string{{"later", ""}, {"merged", "1h"}, {"cleared", "soon"}, {"cleared", "-1h"}} {
		if _, err := tracker.ParseCompletion(bad[0], bad[1], false); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if _, err := tracker.ParseCompletion("merged", "", true); err == nil {
		t.Error("a last-checked time with done: merged")
	}
}
