package tracker_test

import (
	"testing"

	"github.com/eyelock/ynf/internal/tracker"
)

func TestRefString(t *testing.T) {
	for r, want := range map[tracker.Ref]string{
		{Host: "github.com", Key: "eyelock/ynh#77"}:               "github.com/eyelock/ynh#77",
		{Host: "example.atlassian.net", Key: "PLAT-881"}:          "example.atlassian.net/PLAT-881",
		{Host: "github.example.internal", Key: "example-org/x#3"}: "github.example.internal/example-org/x#3",
	} {
		if r.String() != want {
			t.Errorf("%+v: %q", r, r.String())
		}
	}
}

type all struct{ tracker.Tracker }

type none struct{ tracker.Tracker }

func (none) Takes() tracker.Takes { return tracker.Takes{} }

// TestTakesOf: a tracker takes every write unless it says otherwise.
func TestTakesOf(t *testing.T) {
	if got := tracker.TakesOf(all{}); !got.Comments || !got.Labels {
		t.Fatalf("%+v", got)
	}
	if got := tracker.TakesOf(none{}); got.Comments || got.Labels {
		t.Fatalf("%+v", got)
	}
}
