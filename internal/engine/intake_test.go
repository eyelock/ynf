package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/engine"
	"github.com/eyelock/ynf/internal/event"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/store"
	"github.com/eyelock/ynf/internal/tracker"

	"github.com/eyelock/ynf/internal/facts"
)

// searchTracker is a memTracker that can search.
type searchTracker struct {
	memTracker
	how    tracker.Search
	jobs   []string
	looks  []string
	err    error
	closed int
	reads  int
	during func() // run once, while the next search is in flight
}

func (s *searchTracker) Get(ctx context.Context, key string) (facts.Ticket, tracker.Text, error) {
	s.reads++
	return s.memTracker.Get(ctx, key)
}

func (s *searchTracker) Searching() tracker.Search { return s.how }

func (s *searchTracker) Search(_ context.Context, repo string) ([]tracker.Job, error) {
	s.looks = append(s.looks, repo)
	if during := s.during; during != nil {
		s.during = nil
		during()
	}
	var out []tracker.Job
	for _, k := range s.jobs {
		out = append(out, tracker.Job{Key: k})
	}
	return out, s.err
}

func (s *searchTracker) Close() error { s.closed++; return nil }

// mute takes no write.
type mute struct{ *searchTracker }

func (mute) Takes() tracker.Takes { return tracker.Takes{} }

const trackerLanes = `version: 1
defaults: {executor: process}
lanes:
  alerts:
    kind: originate
    intake: [{tracker: alerts, every: 10m}]
    labels: {on_claim: {add: [ynf:working]}}
    run: {runner: command, command: {argv: [gofmt, -w, ./internal/format]}}
    when: {converged: open_pr}
`

const alertsHost = "alerts.example.test"

func withTracker(t *testing.T, repos string, tr tracker.Tracker) *harness {
	t.Helper()
	h := newHarness(t)
	h.e.Repos = nil
	h.e.ConfigRepo = "example-org/factory"
	setFactory(h, repos, "a")
	h.f.setFile("example-org/factory", ".agents/factory/lanes.yaml", nil)
	h.f.lanes = trackerLanes
	h.e.NewTracker = func(string, map[string]any) (string, tracker.Tracker, error) { return alertsHost, tr, nil }
	return h
}

func setFactory(h *harness, repos, site string) {
	h.f.setFile("example-org/factory", ".agents/factory/factory.yaml", []byte("version: 1\nrepos: "+repos+
		"\ntrackers:\n  alerts:\n    provider: mcp\n    site: https://"+site+".example.test\n    server: {command: [x]}\n    get: {tool: get}\n    comment: {tool: comment}\n    label: {tool: label}\n    fields: {title: result.t, labels: result.l, status: result.s}\n"))
}

func alerts(keys ...string) *searchTracker {
	s := &searchTracker{how: tracker.Search{Can: true}, jobs: keys}
	s.tickets = map[string]facts.Ticket{}
	for _, k := range keys {
		s.tickets[k] = facts.Ticket{Key: k, State: "open"}
	}
	return s
}

func load(t *testing.T, h *harness, key string) (item.Item, error) {
	t.Helper()
	it, _, err := lease.Load(context.Background(), h.e.Store, "item/"+alertsHost+"/"+key)
	return it, err
}

// TestATrackerIntakeFindsWorkEverySoOften: the tracker's own search supplies a lane's work, the
// item records which tracker found it, and every is honoured.
func TestATrackerIntakeFindsWorkEverySoOften(t *testing.T) {
	ctx := context.Background()
	s := alerts("A-1")
	h := withTracker(t, "[o/r]", s)
	sweep := func(ctx context.Context) {
		t.Helper()
		h.e.ResetPolicies()
		if err := h.e.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	sweep(ctx)
	it, err := load(t, h, "A-1")
	if err != nil || it.State != item.Proposed || it.Tracker != "alerts" || it.Repo != "o/r" || it.Branch != "ynf/a-1" {
		t.Fatalf("%+v %v", it, err)
	}
	if len(s.comments) == 0 || !slices.Contains(s.tickets["A-1"].Labels, "ynf:working") {
		t.Fatalf("%v %v", s.comments, s.tickets["A-1"].Labels)
	}
	// Due at 90% of the interval, unless asked to look now.
	h.advance(9*time.Minute - time.Second)
	sweep(ctx)
	if len(s.looks) != 1 {
		t.Fatalf("looked before it was due: %v", s.looks)
	}
	sweep(engine.LookNow(ctx))
	h.advance(9 * time.Minute)
	sweep(ctx)
	if len(s.looks) != 3 || s.looks[0] != "o/r" {
		t.Fatalf("%v", s.looks)
	}
	// A failed look is not recorded, so the next sweep looks again.
	h.advance(10 * time.Minute)
	s.err = errors.New("down")
	h.e.ResetPolicies()
	for range 2 {
		if err := h.e.Sweep(ctx); err == nil {
			t.Fatal("a failed search should be reported")
		}
	}
	if len(s.looks) != 5 {
		t.Fatalf("%v", s.looks)
	}
	// More pages than are read is not a failure: what was found is good.
	s.err = tracker.ErrMorePages
	sweep(ctx)
	sweep(ctx)
	if len(s.looks) != 6 {
		t.Fatalf("%v", s.looks)
	}
	// An unchanged tracker keeps its instance; a changed one is closed.
	if s.closed != 0 {
		t.Fatal("closed an unchanged tracker")
	}
	setFactory(h, "[o/r]", "b")
	sweep(ctx)
	if s.closed != 1 {
		t.Fatalf("closed %d times", s.closed)
	}
}

// TestAWriteATrackerCannotTakeIsSkipped: it is recorded as not done, and never made.
func TestAWriteATrackerCannotTakeIsSkipped(t *testing.T) {
	ctx := context.Background()
	s := alerts("A-1")
	h := withTracker(t, "[o/r]", mute{s})
	if err := h.e.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if len(s.comments) != 0 || len(s.tickets["A-1"].Labels) != 0 {
		t.Fatalf("wrote: %v %v", s.comments, s.tickets["A-1"].Labels)
	}
	it, _ := load(t, h, "A-1")
	log, _ := h.e.Store.Log(ctx, it.Key)
	var got []string
	for _, en := range log {
		var r engine.ActionRecord
		if en.Kind == "action" && json.Unmarshal(en.Body, &r) == nil && strings.HasPrefix(r.Detail, "skipped") {
			got = append(got, fmt.Sprintf("%s %v", r.Action, r.OK))
		}
	}
	slices.Sort(got)
	if strings.Join(got, ",") != "comment false,label false" {
		t.Fatalf("%v", got)
	}
}

// TestATrackerIntakeAcrossRepositories: with more than one repository enrolled, something must
// say whose a job is.
func TestATrackerIntakeAcrossRepositories(t *testing.T) {
	ctx := context.Background()
	s := alerts("MINE-1", "OTHER-1", "NONE-1", "GONE-1")
	delete(s.tickets, "GONE-1")
	h := withTracker(t, "[o/r, o/two]", s)
	h.f.lanes = trackerLanes
	f, err := policy.Load([]byte(trackerLanes))
	if err != nil {
		t.Fatal(err)
	}
	h.e.Lanes = []string{"alerts"}
	err = h.e.Sweep(ctx)
	if err == nil || !strings.Contains(err.Error(), "{repo} argument, or fields.repo") {
		t.Fatal(err)
	}
	if err := h.e.CheckTrackerIntakes(ctx, f); err == nil {
		t.Fatal("validate should refuse it")
	}
	s.how.NamesRepo = true
	s.tickets["MINE-1"] = facts.Ticket{Key: "MINE-1", State: "open", Repo: "github.com/o/r"}
	s.tickets["OTHER-1"] = facts.Ticket{Key: "OTHER-1", State: "open", Repo: "o/elsewhere"}
	h.e.ResetPolicies()
	if err := h.e.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.e.CheckTrackerIntakes(ctx, f); err != nil {
		t.Fatal(err)
	}
	if _, err := load(t, h, "MINE-1"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"OTHER-1", "NONE-1", "GONE-1"} {
		if _, err := load(t, h, k); err == nil {
			t.Errorf("%s was tracked", k)
		}
	}
}

// TestATrackerIntakeRefusals: what a lane names must be a tracker that can search, and a job
// needs a usable key.
func TestATrackerIntakeRefusals(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		tr    tracker.Tracker
		lanes string
		want  string
	}{
		"unknown":       {alerts(), strings.Replace(trackerLanes, "tracker: alerts", "tracker: nope", 1), `no tracker is configured as "nope"`},
		"cannot search": {&memTracker{}, trackerLanes, "cannot search"},
		"bad key":       {alerts("a key"), trackerLanes, "not a usable key"},
	} {
		h := withTracker(t, "[o/r]", c.tr)
		h.f.lanes = c.lanes
		if err := h.e.Sweep(ctx); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestATrackerNameThatIsGoneFallsBackToTheHost: the item is still read through its host. A
// webhook also looks at once, whatever every says.
func TestATrackerNameThatIsGoneFallsBackToTheHost(t *testing.T) {
	ctx := context.Background()
	s := alerts("A-1")
	h := withTracker(t, "[o/r]", s)
	if err := h.e.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.HandleGitHubEvent(ctx, "issues", []byte(`{"repository":{"full_name":"o/r"},"issue":{"number":3}}`)); err != nil {
		t.Fatal(err)
	}
	if len(s.looks) != 2 {
		t.Fatalf("a webhook should look at once: %v", s.looks)
	}
	it, err := load(t, h, "A-1")
	if err != nil {
		t.Fatal(err)
	}
	it.Tracker = "gone"
	doc, _ := json.Marshal(it)
	_, v, _ := h.e.Store.Get(ctx, it.Key)
	if _, err := h.e.Store.Put(ctx, it.Key, doc, v); err != nil {
		t.Fatal(err)
	}
	reads := s.reads
	if err := h.e.Handle(ctx, it.Key, event.New(h.e.NewID(), "ynf/test", event.TimerDue, it.Subject(), h.e.Now(), nil)); err != nil {
		t.Fatal(err)
	}
	if s.reads <= reads {
		t.Fatal("the ticket was not read through the host's tracker")
	}
}

// TestAWebhookSearchDoesNotYetShowIsLookedForAgain: a search can lag a new label, so an event
// about something untracked keeps the intake due until a look after the lag, whatever every says.
func TestAWebhookSearchDoesNotYetShowIsLookedForAgain(t *testing.T) {
	ctx := context.Background()
	s := alerts()
	h := withTracker(t, "[o/r]", s)
	sweep := func(after time.Duration, looks int) {
		t.Helper()
		h.advance(after)
		h.e.ResetPolicies()
		if err := h.e.Sweep(ctx); (err != nil) != (s.err != nil) {
			t.Fatal(err)
		}
		if len(s.looks) != looks {
			t.Fatalf("%d looks, want %d", len(s.looks), looks)
		}
	}
	event := func() error {
		_, err := h.e.HandleGitHubEvent(ctx, "issues", []byte(`{"repository":{"full_name":"o/r"},"issue":{"number":3}}`))
		return err
	}
	sweep(0, 1)
	if err := event(); err != nil {
		t.Fatal(err)
	}
	sweep(time.Minute, 3)
	sweep(time.Minute, 4)
	sweep(time.Minute, 4) // settled: back to every
	// A webhook's look that fails is tried again too.
	s.err = errors.New("down")
	if err := event(); err == nil {
		t.Fatal("a failed search should be reported")
	}
	sweep(time.Minute, 6)
	s.err = nil
	sweep(time.Minute, 7)
	sweep(time.Minute, 7)
}

// beatenStore runs beat once, just before the first write of an intake's look record.
type beatenStore struct {
	store.Store
	beat func()
}

func (s *beatenStore) Put(ctx context.Context, key string, doc []byte, v string) (string, error) {
	if beat := s.beat; beat != nil && strings.HasPrefix(key, "look/") {
		s.beat = nil
		beat()
	}
	return s.Store.Put(ctx, key, doc, v)
}

// TestAWebhooksSettleTimeSurvivesAnotherLook: a scheduled look that records while a webhook's
// look is under way does not lose the webhook's settle time, so a later sweep still looks.
func TestAWebhooksSettleTimeSurvivesAnotherLook(t *testing.T) {
	const (
		every = "{tracker: alerts, every: 10m}"
		cron  = "{tracker: alerts, cron: '0 14 * * *'}"
	)
	for name, c := range map[string]struct {
		intake string
		seen   bool // a sweep has looked before the webhook
		fails  bool // the webhook's own search fails
		early  bool // the other look records before the webhook's look searches
	}{
		"during the search":                  {intake: every, seen: true},
		"during a failed search":             {intake: every, seen: true, fails: true},
		"during a failed first search":       {intake: every, fails: true},
		"during the first search":            {intake: every},
		"as a cron expression is first seen": {intake: cron, early: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s := alerts()
			h := withTracker(t, "[o/r]", s)
			h.f.lanes = strings.Replace(trackerLanes, every, c.intake, 1)
			sweep := func() {
				t.Helper()
				h.e.ResetPolicies()
				if err := h.e.Sweep(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if c.seen {
				sweep()
				h.advance(10 * time.Minute)
			}
			other := func() {
				sweep()
				if c.fails {
					s.err = errors.New("down")
				}
			}
			if c.early {
				h.e.Store = &beatenStore{Store: h.e.Store, beat: sweep}
			} else {
				s.during = other
			}
			_, err := h.e.HandleGitHubEvent(ctx, "issues", []byte(`{"repository":{"full_name":"o/r"},"issue":{"number":3}}`))
			if (err != nil) != c.fails {
				t.Fatal(err)
			}
			s.err = nil
			for _, step := range []struct {
				after time.Duration
				looks int
			}{{time.Minute, 1}, {time.Minute, 1}, {time.Minute, 0}} {
				before := len(s.looks)
				h.advance(step.after)
				sweep()
				if got := len(s.looks) - before; got != step.looks {
					t.Fatalf("%d looks, want %d", got, step.looks)
				}
			}
		})
	}
}

// TestACronIntakeIsLookedAtWhenItsTimePasses: the first sweep waits for the next scheduled time,
// several missed times make one look, and a changed expression waits again.
func TestACronIntakeIsLookedAtWhenItsTimePasses(t *testing.T) {
	ctx := context.Background()
	s := alerts("A-1")
	h := withTracker(t, "[o/r]", s)
	lanes := func(intake string) {
		h.f.lanes = strings.Replace(trackerLanes, "{tracker: alerts, every: 10m}", intake, 1)
	}
	sweep := func(ctx context.Context, want int) {
		t.Helper()
		h.e.ResetPolicies()
		if err := h.e.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if len(s.looks) != want {
			t.Fatalf("at %s: %d looks, want %d", h.e.Now().Format(time.RFC3339), len(s.looks), want)
		}
	}
	// The harness starts at 12:00 UTC.
	lanes("{tracker: alerts, cron: '0 14 * * *'}")
	sweep(ctx, 0)
	h.advance(2*time.Hour - time.Second)
	sweep(ctx, 0)
	h.advance(time.Second)
	sweep(ctx, 1)
	sweep(ctx, 1)
	h.advance(73 * time.Hour)
	sweep(ctx, 2)
	sweep(ctx, 2)
	// A changed expression does not look for a time that passed before it was seen.
	lanes("{tracker: alerts, cron: '30 14 * * *'}")
	h.advance(time.Hour) // 16:00
	sweep(ctx, 2)
	h.advance(22*time.Hour + 30*time.Minute)
	sweep(ctx, 3)
	// Changed back, it waits again, though the last look is older than a scheduled time.
	lanes("{tracker: alerts, cron: '0 14 * * *'}")
	h.advance(24 * time.Hour)
	sweep(ctx, 3)
	// LookNow does not wait.
	sweep(engine.LookNow(ctx), 4)
}

// TestCronIntakesAskingTheSameKeepTheirOwnTimes: two schedules for one query do not reset each other.
func TestCronIntakesAskingTheSameKeepTheirOwnTimes(t *testing.T) {
	ctx := context.Background()
	s := alerts("A-1")
	h := withTracker(t, "[o/r]", s)
	h.f.lanes = strings.Replace(trackerLanes, "{tracker: alerts, every: 10m}",
		"{tracker: alerts, cron: '0 13 * * *'}, {tracker: alerts, cron: '0 14 * * *'}", 1)
	for i, want := range []int{0, 1, 2} {
		h.e.ResetPolicies()
		if err := h.e.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if len(s.looks) != want {
			t.Fatalf("sweep %d: %d looks, want %d", i, len(s.looks), want)
		}
		h.advance(time.Hour)
	}
}

// TestAFailedCronLookIsMadeAgain: a scheduled time is only spent by a look that succeeds.
func TestAFailedCronLookIsMadeAgain(t *testing.T) {
	ctx := context.Background()
	s := alerts("A-1")
	h := withTracker(t, "[o/r]", s)
	h.f.lanes = strings.Replace(trackerLanes, "every: 10m", "cron: '0 13 * * *'", 1)
	if err := h.e.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	h.advance(time.Hour)
	s.err = errors.New("down")
	for range 2 {
		h.e.ResetPolicies()
		if err := h.e.Sweep(ctx); err == nil {
			t.Fatal("the failure is not reported")
		}
	}
	if len(s.looks) != 2 {
		t.Fatalf("%v", s.looks)
	}
}

// TestASearchThatWantsFullNames: a search may be asked with host/owner/name, though the
// repository is enrolled without its host.
func TestASearchThatWantsFullNames(t *testing.T) {
	s := alerts("A-1")
	s.how = tracker.Search{Can: true, Scoped: true, FullNames: true}
	h := withTracker(t, "[o/r]", s)
	if err := h.e.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.looks) != 1 || s.looks[0] != "github.com/o/r" {
		t.Fatalf("%v", s.looks)
	}
	if it, err := load(t, h, "A-1"); err != nil || it.Repo != "o/r" {
		t.Fatalf("%+v %v", it, err)
	}
}
