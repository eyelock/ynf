package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/eyelock/ynf/internal/decide"
	"github.com/eyelock/ynf/internal/event"
	"github.com/eyelock/ynf/internal/facts"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/store"
	"github.com/eyelock/ynf/internal/telemetry"
	"github.com/eyelock/ynf/internal/tracker"
)

// doneRule is the fact a decision reads about when the item's work is finished: nil for a tracker
// whose work a merge finishes.
func (e *Engine) doneRule(it item.Item) *facts.Done {
	tr, err := e.instance(it.Ticket, it.Tracker)
	if err != nil {
		return nil
	}
	c := tracker.CompletionOf(tr)
	if !c.Cleared {
		return nil
	}
	return &facts.Done{RecheckAfter: c.RecheckAfter, ReportsCheckedAt: c.ReportsCheckedAt}
}

// createRound stores the item that follows prev, due at once, and reports whether this call made
// it: the write only creates, so a round is made once however often it is asked for. A round
// already stored and never stepped is scheduled again, in case the call that made it could not.
func (e *Engine) createRound(ctx context.Context, prev item.Item, uncleared int, feedback string, signals []string) (item.Item, bool, error) {
	now := e.Now()
	next := item.Item{
		Key: prev.NextRoundKey(), Kind: prev.Kind, Lane: prev.Lane, Ticket: prev.Ticket, Tracker: prev.Tracker,
		Forge: prev.Forge, Repo: prev.Repo, Number: prev.Number, State: item.Intake,
		Round: max(prev.Round, 1) + 1, Uncleared: uncleared, Feedback: feedback, Signals: signals,
		NextDue: &now, Created: now, Updated: now,
	}
	switch err := lease.Create(ctx, e.Store, next); {
	case errors.Is(err, store.ErrConflict):
		stored, _, err := lease.Load(ctx, e.Store, next.Key)
		if err != nil {
			return next, false, err
		}
		return stored, false, e.reschedule(ctx, stored)
	case err != nil:
		return next, false, err
	}
	e.log().Info("tracking", "item", next.Key, "lane", next.Lane, "round", next.Round)
	return next, true, e.Store.Schedule(ctx, next.Key, now)
}

// reschedule puts the timer back on an item still in intake with no step on it. The item and its
// timer are two writes, so a failure or a death between them leaves an item nothing would step.
func (e *Engine) reschedule(ctx context.Context, it item.Item) error {
	if it.State != item.Intake || it.Lease != nil || it.NextDue == nil {
		return nil
	}
	return e.Store.Schedule(ctx, it.Key, *it.NextDue)
}

// newRound makes the next item for a job whose merged fix did not clear the signal. It is told
// which pull request that was; the next sweep steps it.
func (s *step) newRound(it item.Item) event.Event {
	feedback := fmt.Sprintf("A pull request merged for this work did not clear the signal: https://%s/%s/pull/%d. Find out why before changing anything.",
		it.Forge, it.Repo, it.PR)
	next, _, err := s.e.createRound(s.ctx, it, it.Uncleared+1, feedback, it.Signals)
	s.e.log().Info("action", "item", it.Key, "action", decide.NewRound, "ok", err == nil, "next", next.Key)
	s.recordAction(it.Key, ActionRecord{Action: decide.NewRound, OK: err == nil, Detail: errString(err), PR: it.PR})
	return s.event(event.ActionDone, it, map[string]any{"action": decide.NewRound, "ok": err == nil, "key": next.Key, "reason": errString(err)})
}

// foundAgain is a search finding a job that already has items. Only a tracker done when the signal
// clears makes another: after one that finished, when the signal is there again; after a pull
// request closed unmerged, or a dismissal, only for a signal that item never saw. One in progress, escalated or
// quarantined is left alone.
func (e *Engine) foundAgain(ctx context.Context, lane policy.Lane, last item.Item, j tracker.Job) error {
	tr, err := e.instance(last.Ticket, last.Tracker)
	if err != nil {
		return err
	}
	if !tracker.CompletionOf(tr).Cleared {
		return nil
	}
	for {
		next, _, err := lease.Load(ctx, e.Store, last.NextRoundKey())
		if errors.Is(err, store.ErrNotFound) {
			break
		}
		if err != nil {
			return err
		}
		last = next
	}
	uncleared := 0
	switch {
	case last.State == item.Intake:
		return e.reschedule(ctx, last)
	case last.State == item.Done || last.State == item.Closed && last.Cleared:
	case last.State == item.Closed && (last.PR > 0 || last.Dismissed != nil) && slices.ContainsFunc(j.Signals, func(s string) bool { return !slices.Contains(last.Signals, s) }):
		uncleared = last.Uncleared
	default:
		return nil
	}
	// A search can lag what it reports: only a signal still there makes a round.
	ticket, _, err := e.traceTracker(tr).Get(ctx, last.Ticket.Key)
	switch {
	case errors.Is(err, tracker.ErrNotFound):
		return nil
	case err != nil:
		return err
	case ticket.State == "closed":
		return nil
	}
	next, created, err := e.createRound(ctx, last, uncleared, "", j.Signals)
	if err != nil || !created {
		return err
	}
	ev := event.New(e.NewID(), "ynf/search", event.TicketMatched, next.Subject(), e.Now(), map[string]any{"lane": lane.Name})
	return e.Handle(e.MirrorIntake(ctx, ev, next.Key, telemetry.OutcomeAccepted), next.Key, ev)
}
