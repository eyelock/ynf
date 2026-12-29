// Package facts is the structured snapshot of the world a decision reads (ADR-003: probed fresh
// before every decision, never trusted from an event). It holds labels, states, counts and check
// conclusions, never free text, so a ticket body cannot steer a decision (NFR-5).
package facts

import "time"

// Facts is one consistent snapshot, recorded with the decision so it can be replayed.
type Facts struct {
	Ticket *Ticket `json:"ticket,omitempty"`
	PR     *PR     `json:"pr,omitempty"`
	Lane   *Lane   `json:"lane,omitempty"`
	// Done is set when the item's tracker is done only when the signal clears; nil means a merge
	// finishes the work.
	Done *Done `json:"done,omitempty"`
}

// Done is how a tracker that waits for the signal to clear is configured.
type Done struct {
	// RecheckAfter is how long after a merge a signal still there starts a new round.
	RecheckAfter time.Duration `json:"recheck_after"`
	// ReportsCheckedAt means the tracker says when the signal was last checked, so a new round also
	// waits for a check later than the merge.
	ReportsCheckedAt bool `json:"reports_checked_at,omitempty"`
}

// Lane is the lane's own state: whether a human or a stop condition paused it, and how many of its
// proposals are waiting on review (ADR-010).
type Lane struct {
	Paused        bool   `json:"paused"`
	PausedReason  string `json:"paused_reason,omitempty"`
	OpenProposals int    `json:"open_proposals"`
}

// Ticket is an issue's structured state.
type Ticket struct {
	Key    string `json:"key"`              // the tracker's own key: owner/name#77, PLAT-881
	Number int    `json:"number,omitempty"` // a GitHub issue's number; 0 elsewhere
	// Repo is the repository the ticket itself names for its code, from a structured field its
	// tracker is configured to read; empty when it names none (ADR-002).
	Repo   string   `json:"repo,omitempty"`
	State  string   `json:"state"` // open, closed
	Labels []string `json:"labels"`
	// Signals are the ids of the signals the ticket holds now, for a tracker whose tickets are
	// made of them, such as the alerts of one rule.
	Signals []string `json:"signals,omitempty"`
	// CheckedAt is when the tracker last checked for the signal, if it says.
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

// PR is a pull request's structured state.
type PR struct {
	Number int    `json:"number"`
	State  string `json:"state"` // open, closed
	Merged bool   `json:"merged"`
	// MergedAt is when it merged, if the forge says.
	MergedAt *time.Time `json:"merged_at,omitempty"`
	Draft    bool       `json:"draft"`
	Fork     bool       `json:"fork"`
	HeadSHA  string     `json:"head_sha"`
	HeadRef  string     `json:"head_ref"`
	Checks   []Check    `json:"checks"`
	// RequiredUnknown is true when neither branch protection nor the rulesets could be read, so
	// no check is marked required and every check gates (CIState).
	RequiredUnknown  bool `json:"required_unknown,omitempty"`
	ChangesRequested bool `json:"changes_requested"`
	// ChangesRequestedAt is when the newest of the standing changes requests was submitted.
	ChangesRequestedAt time.Time `json:"changes_requested_at,omitzero"`
	Approved           bool      `json:"approved"`
}

// StatusExpected is the status of a required check that has not reported: no check run or commit
// status of its name (and App, if it is bound to one) exists on the head yet.
const StatusExpected = "expected"

// Check is one check run or commit status on the pull request's head, or a required check that has
// not reported yet.
type Check struct {
	Name       string `json:"name"`
	Status     string `json:"status"`     // expected, queued, in_progress, completed
	Conclusion string `json:"conclusion"` // success, failure, neutral, cancelled, skipped, timed_out, action_required, ""
	Required   bool   `json:"required"`
	// App is the slug of the GitHub App that reported a check run, and AppID its id. Both are
	// empty for a commit status, which has no App. On an expected check AppID is the App the
	// requirement is bound to, if it is bound to one, and App is empty.
	App   string `json:"app,omitempty"`
	AppID int64  `json:"app_id,omitempty"`
}

// gating are the checks that gate the pull request: required ones if any are marked, otherwise all
// of them.
func (p PR) gating() []Check {
	gating := make([]Check, 0, len(p.Checks))
	for _, c := range p.Checks {
		if c.Required {
			gating = append(gating, c)
		}
	}
	if len(gating) == 0 {
		return p.Checks
	}
	return gating
}

// failed reports a check that has concluded and did not pass.
func (c Check) failed() bool {
	return c.Status == "completed" && c.Conclusion != "success" && c.Conclusion != "neutral" && c.Conclusion != "skipped"
}

// GatingFailed lists the checks that hold the pull request back by failing.
func (p PR) GatingFailed() []Check {
	var out []Check
	for _, c := range p.gating() {
		if c.failed() {
			out = append(out, c)
		}
	}
	return out
}

// CIState summarises the checks that gate the pull request (gating). It is pending until every
// gating check has concluded, which includes a required check that has not started.
func (p PR) CIState() string {
	gating := p.gating()
	if len(gating) == 0 {
		return "pending" // nothing has reported yet
	}
	state := "success"
	for _, c := range gating {
		switch {
		case c.Status != "completed":
			state = "pending"
		case c.Conclusion == "success" || c.Conclusion == "neutral" || c.Conclusion == "skipped":
		default:
			return "failure"
		}
	}
	return state
}

// Failed lists the gating checks that failed.
func (p PR) Failed() []string {
	var out []string
	for _, c := range p.Checks {
		if c.failed() {
			out = append(out, c.Name)
		}
	}
	return out
}

// CEL is the facts as the guard environment sees them.
func (f Facts) CEL() map[string]any {
	m := map[string]any{}
	if t := f.Ticket; t != nil {
		m["ticket"] = map[string]any{"number": t.Number, "state": t.State, "labels": strs(t.Labels)}
	}
	if p := f.PR; p != nil {
		checks := make([]any, len(p.Checks))
		for i, c := range p.Checks {
			checks[i] = map[string]any{"name": c.Name, "status": c.Status, "conclusion": c.Conclusion, "required": c.Required, "app": c.App, "app_id": c.AppID}
		}
		m["pr"] = map[string]any{
			"number": p.Number, "state": p.State, "merged": p.Merged, "draft": p.Draft, "fork": p.Fork,
			"checks": checks, "changes_requested": p.ChangesRequested, "approved": p.Approved, "ci": p.CIState(), "required_unknown": p.RequiredUnknown,
		}
	}
	if l := f.Lane; l != nil {
		m["lane"] = map[string]any{"paused": l.Paused, "open_proposals": l.OpenProposals}
	}
	return m
}

func strs(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
