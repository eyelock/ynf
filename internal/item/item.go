// Package item is the work item: one document per unit of work (ADR-002), moved through the
// state machine by the decider (ADR-006).
package item

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/eyelock/ynf/internal/tracker"
)

// State is a work item's place in the state machine.
type State string

// States, in the order an originated item usually moves through them.
const (
	Intake   State = "intake"
	Ready    State = "ready"
	Running  State = "running"
	Proposed State = "proposed"  // pull request open, waiting on CI
	InReview State = "in_review" // CI green, waiting on a human
	// Merged is a merged fix whose tracker is done only when the signal clears: waiting for that.
	Merged      State = "merged"
	Done        State = "done"      // merged
	Closed      State = "closed"    // ticket or pull request closed without merging
	Escalated   State = "escalated" // a human must decide
	Quarantined State = "quarantined"
	Ignored     State = "ignored"
)

// Settled reports whether ynf has nothing more to do without a human or an outside change.
func (s State) Settled() bool {
	switch s {
	case InReview, Merged, Done, Closed, Escalated, Quarantined, Ignored:
		return true
	}
	return false
}

// Final reports whether the item is finished for good.
func (s State) Final() bool { return s == Done || s == Closed || s == Ignored }

// Item is the work item document. It has two references (ADR-002): its ticket, what the work is,
// and its code, where the change goes: a forge host, a repository, and its branch and pull request.
type Item struct {
	Key    string      `json:"key"`
	Kind   string      `json:"kind"` // originate, adopt or notify
	Lane   string      `json:"lane"`
	Ticket tracker.Ref `json:"ticket"`
	// Tracker is the configured name of the tracker whose search found the item, when one did. It
	// is not part of the item's identity: a name that has gone falls back to the ticket's host.
	Tracker string `json:"tracker,omitempty"`
	Forge   string `json:"forge"` // the code's forge host: github.com
	Repo    string `json:"repo"`  // owner/name on Forge
	// Number is the GitHub issue or pull request number when the ticket is one; 0 otherwise.
	Number int    `json:"number,omitempty"`
	State  State  `json:"state"`
	Reason string `json:"reason,omitempty"`
	Branch string `json:"branch,omitempty"`
	PR     int    `json:"pr,omitempty"`
	PRHead string `json:"pr_head,omitempty"`
	// CICountedSHA is the head commit whose failing CI the failure counters already include, so a
	// failure that stays failed across polls is counted once. Empty until a failure is counted.
	CICountedSHA string `json:"ci_counted_sha,omitempty"`
	// ChangesActedAt is when the newest changes request ynf has reacted to was submitted. A
	// reviewer's request stands after ynf pushes a fix, so only a newer one reacts again.
	ChangesActedAt time.Time `json:"changes_acted_at,omitzero"`
	// NoCI is when ynf first saw the head commit with no check or status at all, kept only while
	// that is true: the decision to escalate reads it.
	NoCI     *NoCI `json:"no_ci,omitempty"`
	Attempts int   `json:"attempts"`
	// Counters are the deterministic counters decisions read (ADR-008): reaction retries and
	// per-signature failures.
	Counters map[string]int `json:"counters,omitempty"`
	LastRun  *Run           `json:"last_run,omitempty"`
	Feedback string         `json:"feedback,omitempty"` // what the next run is told, e.g. CI output
	// The rest serves trackers that are done only when the signal clears.
	// Round counts the items made for one job: 0 is the first, 2 and up the later ones.
	Round int `json:"round,omitempty"`
	// Uncleared is how many merged fixes, in rounds before this one, did not clear the signal.
	Uncleared int `json:"uncleared,omitempty"`
	// MergedAt is when the pull request merged, kept while the signal is what finishes the work.
	MergedAt *time.Time `json:"merged_at,omitempty"`
	// Cleared means the item finished because the signal went away with no merge of ynf's.
	Cleared bool `json:"cleared,omitempty"`
	// Signals are the ids of the signals the job held when the item was made.
	Signals []string `json:"signals,omitempty"`
	// NextRound is the key of the round made because this one's merge did not clear the signal.
	NextRound string `json:"next_round,omitempty"`
	// Dismissed is set on an escalated or quarantined item a person closed because it needs no one any more.
	Dismissed *Dismissal `json:"dismissed,omitempty"`
	NextDue   *time.Time `json:"next_due,omitempty"`
	Lease     *Lease     `json:"lease,omitempty"`
	// Trace is where the item's history can be followed in telemetry (ynr ADR-002).
	Trace   *Trace    `json:"trace,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Dismissal is why and when a person closed an item, and the state it was in, for the undo. The
// item's own reason stays: it says what it was escalated or quarantined for.
type Dismissal struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
	From   State     `json:"from"`
}

// Stopped reports whether the item waits for a person to decide.
func (s State) Stopped() bool { return s == Escalated || s == Quarantined }

// AwaitsPR reports whether a stopped item has a pull request whose merge or closing would finish
// it. One with MergedAt set has merged already, and the signal did not clear.
func (it Item) AwaitsPR() bool { return it.State.Stopped() && it.PR > 0 && it.MergedAt == nil }

// NoCI marks a head commit that has had no check or status of any kind since Since.
type NoCI struct {
	SHA   string    `json:"sha"`
	Since time.Time `json:"since"`
}

// Trace holds the span ids that link an item's history across steps and processes, kept in the
// store beside the item so it works on every provider. Nothing in ynf reads telemetry back: these
// are ids ynf wrote, used only to make span links.
type Trace struct {
	// Step is the last step's span, which the next step links to.
	Step *SpanRef `json:"step,omitempty"`
	// Intake is the ynf.intake span of an event recorded for the item that no step has linked to
	// yet, such as a detached start's, which a later step in another process picks up.
	Intake *SpanRef `json:"intake,omitempty"`
}

// SpanRef names a span by its trace id and span id, as lowercase hex.
type SpanRef struct {
	TraceID string `json:"trace_id"`
	SpanID  string `json:"span_id"`
}

// Override is what a start gave for one item over its lane, used by every later run of it.
type Override struct {
	Vendor string `json:"vendor,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// Empty reports whether the override gives nothing.
func (o Override) Empty() bool { return o == Override{} }

// Run is the last run's result, as the decider needs it.
type Run struct {
	ID       string    `json:"id"`
	Outcome  string    `json:"outcome"`
	Changed  []string  `json:"changed,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Finished time.Time `json:"finished"`
	// Vendor, Model and Effort are what the run used: what the agent reported, else what it was
	// asked for. Empty for a run that started no agent, and for a command.
	Vendor string `json:"vendor,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// Lease is an exclusive claim (ADR-005).
type Lease struct {
	Owner     string    `json:"owner"`
	Epoch     int64     `json:"epoch"`
	StepID    string    `json:"step_id"`
	Acquired  time.Time `json:"acquired_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Held reports whether the lease is live at now.
func (l *Lease) Held(now time.Time) bool { return l != nil && now.Before(l.ExpiresAt) }

// Counter returns a counter's value.
func (it Item) Counter(name string) int { return it.Counters[name] }

// Bump increments a counter on a copy-safe map.
func (it *Item) Bump(name string) int {
	if it.Counters == nil {
		it.Counters = map[string]int{}
	}
	it.Counters[name]++
	return it.Counters[name]
}

// Key is the store key for an item: item/<host>/<the tracker's own key>, with a GitHub key as a
// path, so identity is the system's own and never a configured name (ADR-002).
func Key(t tracker.Ref) string {
	if repo, n, ok := githubIssue(t.Key); ok {
		return fmt.Sprintf("item/%s/%s/issues/%d", t.Host, repo, n)
	}
	return "item/" + t.Host + "/" + t.Key
}

// PRKey is the store key for an adopted pull request's item: the pull request is the work.
func PRKey(host, repo string, number int) string {
	return fmt.Sprintf("item/%s/%s/pulls/%d", host, repo, number)
}

// Subject is the event subject for an item: its ticket's reference.
func (it Item) Subject() string { return it.Ticket.String() }

// Ref is how people name the item: github.com/eyelock/ynh#77.
func (it Item) Ref() string { return it.Ticket.String() }

// RoundKey is the store key of a job's nth item: its first item's key, then <key>/round-2 and on.
func RoundKey(first string, n int) string {
	if n < 2 {
		return first
	}
	return fmt.Sprintf("%s/round-%d", first, n)
}

// NextRoundKey is the key of the item that follows this one.
func (it Item) NextRoundKey() string {
	n := max(it.Round, 1)
	first := it.Key
	if n > 1 {
		first = strings.TrimSuffix(it.Key, fmt.Sprintf("/round-%d", n))
	}
	return RoundKey(first, n+1)
}

// BranchName is the deterministic branch ynf uses for an originated item (ADR-005: idempotent side
// effects): ynf/issue-77 for a GitHub issue, ynf/plat-881 for a key from elsewhere, and
// ynf/adhoc-<the id's last 8> for work started from a prompt. A later round has its own:
// ynf/plat-881-round-2.
func (it Item) BranchName() string {
	if it.Round > 1 {
		return fmt.Sprintf("%s-round-%d", it.firstBranch(), it.Round)
	}
	return it.firstBranch()
}

func (it Item) firstBranch() string {
	if _, n, ok := githubIssue(it.Ticket.Key); ok {
		return fmt.Sprintf("ynf/issue-%d", n)
	}
	if it.Ticket.Host == "adhoc" {
		k := strings.ToLower(it.Ticket.Key)
		return "ynf/adhoc-" + k[max(0, len(k)-8):]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(it.Ticket.Key) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return "ynf/" + strings.Trim(b.String(), "-.")
}

// githubIssue reads an owner/name#number key.
func githubIssue(key string) (repo string, number int, ok bool) {
	repo, num, found := strings.Cut(key, "#")
	if !found || strings.Count(repo, "/") != 1 {
		return "", 0, false
	}
	n, err := strconv.Atoi(num)
	return repo, n, err == nil && n > 0
}

// IssueKey is the store key for a GitHub issue's item on the forge at host.
func IssueKey(host, repo string, number int) string {
	return Key(tracker.Ref{Host: host, Key: fmt.Sprintf("%s#%d", repo, number)})
}
