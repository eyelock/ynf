// Package tracker is ynf's port to where work items live (ADR-003): GitHub Issues, JIRA and
// others. It is separate from the forge, where code lives, even when one system is both.
package tracker

import (
	"context"
	"errors"
	"time"

	"github.com/eyelock/ynf/internal/facts"
)

// ErrNotFound means the tracker has no such item.
var ErrNotFound = errors.New("tracker: not found")

// Ref names a ticket: the tracker instance's host and the tracker's own key, such as
// {github.com, eyelock/ynh#77} or {example.atlassian.net, PLAT-881} (ADR-002).
type Ref struct {
	Host string `json:"host"`
	Key  string `json:"key"`
}

// String is the reference people and event subjects use: github.com/eyelock/ynh#77.
func (r Ref) String() string { return r.Host + "/" + r.Key }

// Text is a ticket's free text. It reaches the agent as quoted data and nothing else (NFR-5).
type Text struct {
	Title string
	Body  string
	URL   string
}

// Job is work a tracker's search found: one item of ynf's.
type Job struct {
	// Key is the tracker's own key, the same each time the same work is found.
	Key string
	// Signals are the ids of the signals in the job, such as the alerts of one rule; none for a
	// tracker whose jobs are single tickets.
	Signals []string
}

// Search is how a tracker's search stands, as configured.
type Search struct {
	// Can is whether the tracker can search at all.
	Can bool
	// Scoped is whether the search is asked for one repository's work.
	Scoped bool
	// NamesRepo is whether a ticket says which repository its code goes to.
	NamesRepo bool
	// FullNames is whether the search is asked with host/owner/name, on the default forge too,
	// rather than the name the repository is enrolled by.
	FullNames bool
}

// ErrMorePages means a search stopped at its page limit: the jobs returned with it are good, and
// there are more.
var ErrMorePages = errors.New("tracker: the search has more pages than ynf reads")

// Searcher is a tracker that can find work. It is optional: a lane's tracker intake needs it.
type Searcher interface {
	Searching() Search
	// Search returns the jobs for repo, which is named as it is enrolled.
	Search(ctx context.Context, repo string) ([]Job, error)
}

// Takes is what a tracker can be written to.
type Takes struct{ Comments, Labels bool }

// Limited is a tracker that cannot take every write. It is optional: a tracker without it takes
// them all.
type Limited interface{ Takes() Takes }

// TakesOf is what t can be written to.
func TakesOf(t Tracker) Takes {
	if l, ok := t.(Limited); ok {
		return l.Takes()
	}
	return Takes{Comments: true, Labels: true}
}

// DefaultRecheckAfter is how long after a merge a signal may still be there before a new round.
const DefaultRecheckAfter = 24 * time.Hour

// Completion is when a tracker's work is finished. The zero value is the default: on merge.
type Completion struct {
	// Cleared means the work is finished only when the signal goes away.
	Cleared      bool
	RecheckAfter time.Duration
	// ReportsCheckedAt means the tickets say when the signal was last checked.
	ReportsCheckedAt bool
}

// Completing is a tracker that says when its work is finished. It is optional.
type Completing interface{ Completion() Completion }

// CompletionOf is when t's work is finished.
func CompletionOf(t Tracker) Completion {
	if c, ok := t.(Completing); ok {
		return c.Completion()
	}
	return Completion{}
}

// Tracker is the port. Keys are the tracker's own, without the host.
type Tracker interface {
	// Get reads the ticket: its structured facts, and its text for the agent.
	Get(ctx context.Context, key string) (facts.Ticket, Text, error)
	// Comment posts body unless a comment containing marker exists: side effects are
	// idempotent per step (ADR-005).
	Comment(ctx context.Context, key, marker, body string) error
	// Label adds and removes labels; adding one present or removing one absent is not an error.
	Label(ctx context.Context, key string, add, remove []string) error
}
