package tracker_test

import (
	"testing"

	"github.com/eyelock/ynf/internal/tracker"
)

type completing struct{ tracker.Tracker }

func (completing) Completion() tracker.Completion { return tracker.Completion{Cleared: true} }
func (completing) Takes() tracker.Takes           { return tracker.Takes{Labels: true} }

func TestWhatATrackerSaysAboutItself(t *testing.T) {
	var plain struct{ tracker.Tracker }
	if tracker.CompletionOf(plain).Cleared || !tracker.TakesOf(plain).Comments {
		t.Error("a tracker that says nothing is done on merge and takes every write")
	}
	if c := (completing{}); !tracker.CompletionOf(c).Cleared || tracker.TakesOf(c).Comments {
		t.Error("a tracker's own word is used")
	}
}
