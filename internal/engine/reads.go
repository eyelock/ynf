package engine

import (
	"context"
	"sync"

	"github.com/eyelock/ynf/internal/facts"
	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/tracker"
)

// ticketReads keeps the tickets read during one step, or one start and its first step, so
// consecutive readers share one request. A ticket is read again only after something that can have
// changed it: a run, which can take hours, or a label ynf wrote.
type ticketReads struct {
	mu sync.Mutex
	m  map[tracker.Ref]ticketRead
}

type ticketRead struct {
	ticket facts.Ticket
	text   tracker.Text
}

type ticketReadsKey struct{}

// withTicketReads gives ctx somewhere to keep ticket reads, unless it already has one.
func withTicketReads(ctx context.Context) context.Context {
	if ctx.Value(ticketReadsKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, ticketReadsKey{}, &ticketReads{m: map[tracker.Ref]ticketRead{}})
}

// readTicket is tr.Get, answered from ctx's reads when the ticket is in them. Errors are not kept.
func readTicket(ctx context.Context, tr tracker.Tracker, ref tracker.Ref) (facts.Ticket, tracker.Text, error) {
	r, _ := ctx.Value(ticketReadsKey{}).(*ticketReads)
	if r == nil {
		return tr.Get(ctx, ref.Key)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if got, ok := r.m[ref]; ok {
		return got.ticket, got.text, nil
	}
	t, text, err := tr.Get(ctx, ref.Key)
	if err == nil {
		r.m[ref] = ticketRead{t, text}
	}
	return t, text, err
}

// forgetTicket makes the next readTicket of ref ask the tracker again.
func forgetTicket(ctx context.Context, ref tracker.Ref) {
	if r, _ := ctx.Value(ticketReadsKey{}).(*ticketReads); r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.m, ref)
	}
}

// defaultBranch is repo's default branch, read once until ResetPolicies, as its lanes are. repo is
// qualified; name is its owner/name on fg.
func (e *Engine) defaultBranch(ctx context.Context, fg forge.Forge, repo, name string) (string, error) {
	e.mu.Lock()
	b, ok := e.branches[repo]
	e.mu.Unlock()
	if ok {
		return b, nil
	}
	b, err := fg.DefaultBranch(ctx, name)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.branches == nil {
		e.branches = map[string]string{}
	}
	e.branches[repo] = b
	return b, nil
}
