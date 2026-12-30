package decide_test

import (
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/decide"
	"github.com/eyelock/ynf/internal/event"
	"github.com/eyelock/ynf/internal/facts"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/policy"
)

// TestNotify: a notify lane tells a person, tries again when it could not, and never runs.
func TestNotify(t *testing.T) {
	lane := policy.Lane{Name: "secrets", Kind: policy.KindNotify}
	guarded := func(expr string) policy.Lane {
		l := lane
		l.Guards.Eligible = expr
		return l
	}
	told := func(ok bool) event.Event {
		return ev(event.ActionDone, map[string]any{"action": decide.Tell, "ok": ok, "reason": "no repository"})
	}
	due := ev(event.TimerDue, nil)
	for _, c := range []struct {
		name  string
		lane  policy.Lane
		state item.State
		ev    event.Event
		want  item.State
		does  string
	}{
		{"a new job", lane, item.Intake, ev(event.TicketMatched, nil), item.Ready, decide.Tell},
		{"not eligible", guarded("false"), item.Intake, due, item.Ignored, ""},
		{"a broken guard", guarded("ticket.nothing > 1"), item.Intake, due, item.Escalated, decide.Escalate},
		{"told", lane, item.Ready, told(true), item.Escalated, ""},
		{"not told", lane, item.Ready, told(false), item.Ready, ""},
		{"tried again", lane, item.Ready, due, item.Ready, decide.Tell},
		{"waiting", lane, item.Escalated, due, item.Escalated, ""},
		{"finished", lane, item.Closed, due, item.Closed, ""},
	} {
		d := decide.Decide(decide.Input{Lane: c.lane, Item: item.Item{State: c.state}, Event: c.ev})
		does := ""
		if len(d.Actions) > 0 {
			does = d.Actions[0].Kind
		}
		if d.Item.State != c.want || does != c.does {
			t.Errorf("%s: %s %q (%s), want %s %q", c.name, d.Item.State, does, d.Reason, c.want, c.does)
		}
	}
}

// TestNotifyHeldWork: an item made before its lane became notify still reaches its end, and
// nothing is run or pushed for it.
func TestNotifyHeldWork(t *testing.T) {
	lane := policy.Lane{Name: "tidy", Kind: policy.KindNotify}
	open := &facts.PR{Number: 7, State: "open"}
	merged := &facts.PR{Number: 7, State: "closed", Merged: true}
	closed := &facts.PR{Number: 7, State: "closed"}
	finished := ev(event.RunFinished, map[string]any{"outcome": "converged", "changed": []any{"a.go"}})
	due := ev(event.TimerDue, nil)
	for _, c := range []struct {
		name  string
		state item.State
		pr    int
		facts facts.Facts
		ev    event.Event
		want  item.State
		does  string
		again bool
	}{
		{"running, open", item.Running, 7, facts.Facts{PR: open}, due, item.Running, "", true},
		{"running, a result", item.Running, 7, facts.Facts{PR: open}, finished, item.Running, "", true},
		{"proposed, open", item.Proposed, 7, facts.Facts{PR: open}, due, item.Proposed, "", true},
		{"in review, merged", item.InReview, 7, facts.Facts{PR: merged}, due, item.Done, "", false},
		{"in review, closed", item.InReview, 7, facts.Facts{PR: closed}, due, item.Closed, "", false},
		{"signal to clear", item.InReview, 7, facts.Facts{PR: merged, Done: &facts.Done{RecheckAfter: time.Hour}}, due, item.Merged, "", true},
		{"merged, cleared", item.Merged, 7, facts.Facts{PR: merged}, due, item.Done, "", false},
		{"escalated, open", item.Escalated, 7, facts.Facts{PR: open}, due, item.Escalated, "", true},
		{"escalated, merged", item.Escalated, 7, facts.Facts{PR: merged}, due, item.Done, "", false},
		{"running, no pull request", item.Running, 0, facts.Facts{}, due, item.Ready, decide.Tell, true},
	} {
		d := decide.Decide(decide.Input{Lane: lane, Item: item.Item{State: c.state, PR: c.pr}, Facts: c.facts, Event: c.ev, Poll: decide.Poll{Review: time.Minute}})
		does := ""
		if len(d.Actions) > 0 {
			does = d.Actions[0].Kind
		}
		if d.Item.State != c.want || does != c.does || (d.Item.NextDue != nil) != c.again {
			t.Errorf("%s: %s %q, due %v (%s), want %s %q, due %v", c.name, d.Item.State, does, d.Item.NextDue != nil, d.Reason, c.want, c.does, c.again)
		}
	}
}
