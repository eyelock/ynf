package decide_test

import (
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/decide"
	"github.com/eyelock/ynf/internal/event"
	"github.com/eyelock/ynf/internal/facts"
	"github.com/eyelock/ynf/internal/item"
)

// A changes request stands after the fix is pushed, so only a newer one starts another run.
func TestAChangesRequestIsActedOnOnce(t *testing.T) {
	lane := lanes(t).Lanes["lint-paydown"]
	first := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	pr := &facts.PR{Number: 7, State: "open", HeadSHA: "a", ChangesRequested: true, ChangesRequestedAt: first,
		Checks: []facts.Check{{Name: "lint", Status: "completed", Conclusion: "success"}}}
	it := item.Item{State: item.InReview, PR: 7}
	runs := 0
	step := func(typ string, data map[string]any) {
		d := decide.Decide(decide.Input{Lane: lane, Item: it, Facts: facts.Facts{Ticket: open(), PR: pr},
			Event: ev(typ, data), Poll: decide.Poll{CI: time.Minute, Review: time.Minute}})
		it = d.Item
		for _, a := range d.Actions {
			if a.Kind == decide.Run {
				runs++
			}
		}
	}
	fixAndPoll := func(head string) {
		step(event.RunFinished, map[string]any{"outcome": "converged", "changed": []string{"a.go"}})
		step(event.ActionDone, map[string]any{"action": decide.OpenPR, "ok": true, "pr": 7, "head": head})
		pr.HeadSHA = head
		for range 4 {
			step(event.TimerDue, nil)
		}
	}

	step(event.TimerDue, nil)
	fixAndPoll("b")
	if runs != 1 || it.State != item.InReview {
		t.Fatalf("one review: %d runs, %s", runs, it.State)
	}

	pr.ChangesRequestedAt = first.Add(time.Hour)
	step(event.TimerDue, nil)
	fixAndPoll("c")
	if runs != 2 || it.State != item.InReview {
		t.Fatalf("a second review: %d runs, %s", runs, it.State)
	}

	// The newer request is withdrawn and an older one still stands: already answered.
	pr.ChangesRequestedAt = first
	step(event.TimerDue, nil)
	if runs != 2 {
		t.Fatalf("an older request reacted again: %d runs", runs)
	}
}
