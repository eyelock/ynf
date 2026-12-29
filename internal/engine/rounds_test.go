package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/engine"
	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/store"
	"github.com/eyelock/ynf/internal/tracker"
)

// signalTracker is a search tracker whose work is done when the ticket closes.
type signalTracker struct {
	*searchTracker
	done    tracker.Completion
	signals []string
}

func (s signalTracker) Completion() tracker.Completion { return s.done }

func (s signalTracker) Search(ctx context.Context, repo string) ([]tracker.Job, error) {
	jobs, err := s.searchTracker.Search(ctx, repo)
	for i := range jobs {
		jobs[i].Signals = s.signals
	}
	return jobs, err
}

// muteSignal is a signalTracker that takes no write.
type muteSignal struct{ signalTracker }

func (*muteSignal) Takes() tracker.Takes { return tracker.Takes{} }

var cleared = tracker.Completion{Cleared: true, RecheckAfter: 24 * time.Hour}

type rounds struct {
	*harness
	t *testing.T
	s *searchTracker
}

func newRounds(t *testing.T, tr func(*searchTracker) tracker.Tracker) *rounds {
	t.Helper()
	s := alerts("A-1")
	return &rounds{harness: withTracker(t, "[o/r]", tr(s)), t: t, s: s}
}

// pass looks at every intake and runs what is due, after d.
func (r *rounds) pass(d time.Duration) {
	r.t.Helper()
	r.advance(d)
	r.e.ResetPolicies()
	if err := r.e.Sweep(engine.LookNow(context.Background())); err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.e.RunDue(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rounds) get(key string) item.Item {
	r.t.Helper()
	it, err := load(r.t, r.harness, key)
	if err != nil {
		r.t.Fatal(err)
	}
	return it
}

func (r *rounds) absent(key string) {
	r.t.Helper()
	if it, err := load(r.t, r.harness, key); err == nil {
		r.t.Fatalf("%s exists: %s %s", key, it.State, it.Reason)
	}
}

func (r *rounds) end(pr int, merged bool) {
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	p := r.f.prs[pr]
	p.State, p.Merged = "closed", merged
	if merged {
		at := r.e.Now()
		p.MergedAt = &at
	}
	for b, n := range r.f.byBranch {
		if n == pr {
			delete(r.f.byBranch, b)
		}
	}
}

func (r *rounds) ticket(state string) {
	t := r.s.tickets["A-1"]
	t.State = state
	r.s.tickets["A-1"] = t
}

func (r *rounds) want(key string, state item.State) item.Item {
	r.t.Helper()
	it := r.get(key)
	if it.State != state {
		r.t.Fatalf("%s is %s (%s), want %s", key, it.State, it.Reason, state)
	}
	return it
}

func plain(s *searchTracker) tracker.Tracker { return &signalTracker{searchTracker: s, done: cleared} }

// TestAClearedSignalFinishesAMergedFix: the merge is not the end, and the signal going away is.
func TestAClearedSignalFinishesAMergedFix(t *testing.T) {
	r := newRounds(t, plain)
	r.pass(0)
	it := r.want("A-1", item.Proposed)
	r.end(it.PR, true)
	r.pass(10 * time.Minute)
	r.want("A-1", item.Merged)
	if ok, err := r.e.Settled(context.Background()); err != nil || !ok {
		t.Fatalf("merged should be settled: %v %v", ok, err)
	}
	stats, err := r.e.Stats(context.Background())
	if err != nil || len(stats) != 1 || stats[0].Merged != 1 {
		t.Fatalf("%+v %v", stats, err)
	}
	r.pass(time.Hour)
	r.want("A-1", item.Merged)
	r.ticket("closed")
	r.pass(time.Hour)
	r.want("A-1", item.Done)
	// A search that still shows the closed ticket makes nothing.
	r.pass(time.Hour)
	r.absent("A-1/round-2")
	// The signal back again is a new round, on its own branch; the first keeps its history.
	r.ticket("open")
	r.pass(time.Hour)
	next := r.want("A-1/round-2", item.Proposed)
	if next.Branch != "ynf/a-1-round-2" || next.Uncleared != 0 {
		t.Fatalf("%+v", next)
	}
	r.want("A-1", item.Done)
}

// TestASignalStillThereStartsOneNewRoundThenAsksAPerson.
func TestASignalStillThereStartsOneNewRoundThenAsksAPerson(t *testing.T) {
	r := newRounds(t, plain)
	r.pass(0)
	first := r.want("A-1", item.Proposed)
	r.end(first.PR, true)
	r.pass(10 * time.Minute)
	r.pass(23 * time.Hour)
	r.absent("A-1/round-2")
	r.pass(time.Hour)
	r.pass(time.Minute)
	second := r.want("A-1/round-2", item.Proposed)
	old := r.want("A-1", item.Merged)
	if second.Branch != "ynf/a-1-round-2" || second.Uncleared != 1 || old.NextRound != second.Key || old.NextDue != nil {
		t.Fatalf("%+v\n%+v", old, second)
	}
	r.pass(time.Hour)
	r.absent("A-1/round-3")

	r.end(second.PR, true)
	r.pass(10 * time.Minute)
	r.pass(25 * time.Hour)
	got := r.want("A-1/round-2", item.Escalated)
	if !strings.Contains(got.Reason, "2 merged fixes did not clear the signal") {
		t.Fatal(got.Reason)
	}
	r.pass(time.Hour)
	r.absent("A-1/round-3")
}

// TestANewRoundWaitsForACheckLaterThanTheMerge.
func TestANewRoundWaitsForACheckLaterThanTheMerge(t *testing.T) {
	r := newRounds(t, func(s *searchTracker) tracker.Tracker {
		c := cleared
		c.ReportsCheckedAt = true
		return &signalTracker{searchTracker: s, done: c}
	})
	r.pass(0)
	it := r.want("A-1", item.Proposed)
	before := r.e.Now()
	r.end(it.PR, true)
	r.pass(10 * time.Minute)
	r.pass(48 * time.Hour)
	r.absent("A-1/round-2") // never checked
	checked := func(at time.Time) {
		tk := r.s.tickets["A-1"]
		tk.CheckedAt = &at
		r.s.tickets["A-1"] = tk
	}
	checked(before)
	r.pass(time.Hour)
	r.absent("A-1/round-2")
	checked(r.e.Now())
	r.pass(time.Hour)
	r.want("A-1", item.Merged)
	r.get("A-1/round-2")
}

// TestAPullRequestClosedUnmergedNeedsANewSignal.
func TestAPullRequestClosedUnmergedNeedsANewSignal(t *testing.T) {
	var sig *signalTracker
	r := newRounds(t, func(s *searchTracker) tracker.Tracker {
		sig = &signalTracker{searchTracker: s, done: cleared, signals: []string{"alert-1"}}
		return sig
	})
	r.pass(0)
	it := r.want("A-1", item.Proposed)
	r.end(it.PR, false)
	r.pass(10 * time.Minute)
	r.want("A-1", item.Closed)
	r.pass(time.Hour)
	r.absent("A-1/round-2")
	sig.signals = []string{"alert-1", "alert-2"}
	r.pass(time.Hour)
	next := r.want("A-1/round-2", item.Proposed)
	if !slices.Equal(next.Signals, sig.signals) {
		t.Fatal(next.Signals)
	}
}

// TestADismissedJobNeedsANewSignal: found again, it makes a round only for a signal it never held.
func TestADismissedJobNeedsANewSignal(t *testing.T) {
	var sig *signalTracker
	r := newRounds(t, func(s *searchTracker) tracker.Tracker {
		sig = &signalTracker{searchTracker: s, done: cleared, signals: []string{"alert-1"}}
		return sig
	})
	r.pass(0)
	ctx := context.Background()
	doc, v, err := r.e.Store.Get(ctx, r.get("A-1").Key)
	if err != nil {
		t.Fatal(err)
	}
	var it item.Item
	if err := json.Unmarshal(doc, &it); err != nil {
		t.Fatal(err)
	}
	// As `items dismiss` leaves an item escalated before it had a pull request.
	it.State, it.PR, it.NextDue = item.Closed, 0, nil
	it.Dismissed = &item.Dismissal{At: r.e.Now(), Reason: "fixed by hand", From: item.Escalated}
	b, _ := json.Marshal(it)
	if _, err := r.e.Store.Put(ctx, it.Key, b, v); err != nil {
		t.Fatal(err)
	}
	r.pass(time.Hour)
	r.absent("A-1/round-2")
	sig.signals = []string{"alert-1", "alert-2"}
	r.pass(time.Hour)
	r.get("A-1/round-2")
}

// issueForge is a fakeForge that can open escalation issues.
type issueForge struct {
	*fakeForge
	issues []string
	access forge.IssueAccess
}

func (f *issueForge) OpenIssueOnce(_ context.Context, repo, marker, title, body string) (int, error) {
	for i, s := range f.issues {
		if strings.Contains(s, marker) {
			return i + 1, nil
		}
	}
	f.issues = append(f.issues, repo+"\n"+title+"\n"+body)
	return len(f.issues), nil
}

func (f *issueForge) IssueAccess(context.Context, string) (forge.IssueAccess, error) {
	return f.access, nil
}

func escalations(h *harness) *issueForge {
	f := &issueForge{fakeForge: h.f}
	h.e.Forge = f
	h.f.setFile("example-org/factory", ".agents/factory/factory.yaml", []byte("version: 1\nrepos: [o/r]\n"+
		"escalations: {repo: o/private}\ntrackers:\n  alerts:\n    provider: mcp\n    site: https://a.example.test\n    server: {command: [x]}\n    get: {tool: get}\n    fields: {title: result.t, labels: result.l, status: result.s}\n"))
	return f
}

// TestATicketThatTakesNoCommentsIsToldByAnIssueThenOnThePullRequest.
func TestATicketThatTakesNoCommentsIsToldByAnIssueThenOnThePullRequest(t *testing.T) {
	mute := func(s *searchTracker) tracker.Tracker {
		return &muteSignal{signalTracker{searchTracker: s, done: cleared}}
	}
	// A run that changes nothing escalates with no pull request: one issue, saying nothing of why.
	r := newRounds(t, mute)
	f := escalations(r.harness)
	r.f.lanes = strings.Replace(trackerLanes, "[gofmt, -w, ./internal/format]", `["true"]`, 1)
	r.pass(0)
	r.want("A-1", item.Escalated)
	r.pass(time.Hour)
	if len(f.issues) != 1 {
		t.Fatalf("%q", f.issues)
	}
	got := f.issues[0]
	if !strings.HasPrefix(got, "o/private\n") || !strings.Contains(got, "Lane: `alerts`") || !strings.Contains(got, "A-1") || strings.Contains(got, "without changing") {
		t.Fatal(got)
	}

	// With a pull request, the escalation is a comment on it.
	r = newRounds(t, mute)
	f = escalations(r.harness)
	r.pass(0)
	it := r.want("A-1", item.Proposed)
	r.end(it.PR, true)
	r.pass(10 * time.Minute)
	r.pass(25 * time.Hour)
	r.pass(time.Minute)
	second := r.want("A-1/round-2", item.Proposed)
	r.end(second.PR, true)
	r.pass(10 * time.Minute)
	r.pass(25 * time.Hour)
	r.want("A-1/round-2", item.Escalated)
	if len(f.issues) != 0 || !slices.ContainsFunc(r.f.comments, func(c string) bool { return strings.Contains(c, "2 merged fixes") }) {
		t.Fatalf("%q %q", f.issues, r.f.comments)
	}
}

// TestEscalationWarnings: doctor and lanes validate say when nobody, or everybody, would be told.
func TestEscalationWarnings(t *testing.T) {
	ctx := context.Background()
	s := alerts()
	h := withTracker(t, "[o/r]", &muteSignal{signalTracker{searchTracker: s, done: cleared}})
	file, err := policy.Load([]byte(trackerLanes))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.Enrolled(ctx); err != nil {
		t.Fatal(err)
	}
	notes, err := h.e.EscalationNotes(ctx, file)
	if err != nil || len(notes) != 1 || notes[0].Code != policy.CodeEscalationUnreached {
		t.Fatalf("%+v %v", notes, err)
	}
	if repo, _, err := h.e.EscalationCheck(ctx); err != nil || repo != "" {
		t.Fatal(repo, err)
	}
	f := escalations(h)
	h.e.ResetPolicies()
	if notes, err := h.e.EscalationNotes(ctx, file); err != nil || len(notes) != 0 {
		t.Fatalf("%+v %v", notes, err)
	}
	for _, c := range []struct {
		access forge.IssueAccess
		want   string
	}{
		{forge.IssueAccess{}, ""},
		{forge.IssueAccess{Public: true}, "public"},
		{forge.IssueAccess{Refused: "its issues are switched off"}, "cannot open issues"},
	} {
		f.access = c.access
		repo, problem, err := h.e.EscalationCheck(ctx)
		if err != nil || repo != "o/private" || (c.want == "") != (problem == "") || !strings.Contains(problem, c.want) {
			t.Errorf("%+v: %q %q %v", c.access, repo, problem, err)
		}
	}
}

// lossyStore fails the first Schedule of one item, as a full disk or a dying process would.
type lossyStore struct {
	store.Store
	key    string
	failed bool
}

func (s *lossyStore) Schedule(ctx context.Context, key string, at time.Time) error {
	if key == s.key && !s.failed {
		s.failed = true
		return errors.New("schedule failed")
	}
	return s.Store.Schedule(ctx, key, at)
}

// TestARoundThatCouldNotBeScheduledIsSteppedLater: the round is stored before it is scheduled, so
// whoever finds it stored and never stepped schedules it.
func TestARoundThatCouldNotBeScheduledIsSteppedLater(t *testing.T) {
	t.Run("after a merge", func(t *testing.T) {
		r := newRounds(t, plain)
		lossy := &lossyStore{Store: r.e.Store, key: "item/" + alertsHost + "/A-1/round-2"}
		r.e.Store = lossy
		r.pass(0)
		r.end(r.want("A-1", item.Proposed).PR, true)
		r.pass(10 * time.Minute)
		r.pass(25 * time.Hour) // the round is stored and its schedule fails
		r.pass(time.Hour)
		r.pass(time.Minute)
		if !lossy.failed {
			t.Fatal("the schedule never failed")
		}
		r.want("A-1/round-2", item.Proposed)
	})
	t.Run("from a search", func(t *testing.T) {
		r := newRounds(t, plain)
		r.pass(0)
		r.end(r.want("A-1", item.Proposed).PR, true)
		r.pass(10 * time.Minute)
		r.ticket("closed")
		r.pass(time.Hour)
		r.want("A-1", item.Done)
		lossy := &lossyStore{Store: r.e.Store, key: "item/" + alertsHost + "/A-1/round-2"}
		r.e.Store = lossy
		r.ticket("open")
		r.advance(time.Hour)
		r.e.ResetPolicies()
		if err := r.e.Sweep(engine.LookNow(context.Background())); err == nil || !lossy.failed {
			t.Fatalf("the sweep should report the failed schedule: %v", err)
		}
		r.pass(time.Hour)
		r.want("A-1/round-2", item.Proposed)
	})
}

// TestARetriedItemWhoseSignalClearedFinishes: retry keeps the merged pull request, and a signal
// gone since needs no other one.
func TestARetriedItemWhoseSignalClearedFinishes(t *testing.T) {
	r := newRounds(t, plain)
	r.pass(0)
	r.end(r.want("A-1", item.Proposed).PR, true)
	r.pass(10 * time.Minute)
	r.pass(25 * time.Hour)
	r.pass(time.Minute)
	second := r.want("A-1/round-2", item.Proposed)
	r.end(second.PR, true)
	r.pass(10 * time.Minute)
	r.pass(25 * time.Hour)
	it := r.want("A-1/round-2", item.Escalated)

	r.ticket("closed")
	// What `ynf items retry` writes.
	now := r.e.Now()
	it.State, it.Attempts, it.Counters, it.Feedback, it.NextDue = item.Ready, 0, nil, "", &now
	_, version, err := r.e.Store.Get(context.Background(), it.Key)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.e.Store.Put(context.Background(), it.Key, doc, version); err != nil {
		t.Fatal(err)
	}
	if err := r.e.Store.Schedule(context.Background(), it.Key, now); err != nil {
		t.Fatal(err)
	}
	prs := len(r.f.prs)
	r.pass(time.Minute)
	got := r.want("A-1/round-2", item.Done)
	if got.PR != second.PR || len(r.f.prs) != prs || got.NextDue != nil {
		t.Fatalf("%+v, %d pull requests, want %d", got, len(r.f.prs), prs)
	}
}
