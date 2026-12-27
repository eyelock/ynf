package lease_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/store"
)

// A store that fails every call on a marker.
type noMarkers struct{ store.Store }

var errMarker = errors.New("no markers")

func (s noMarkers) Put(ctx context.Context, key string, doc []byte, v string) (string, error) {
	if key == lease.OpenPrefix("")+item.IssueKey("github.com", "o/r", 1) {
		return "", errMarker
	}
	return s.Store.Put(ctx, key, doc, v)
}

func TestOpenMarkers(t *testing.T) {
	ctx := context.Background()
	s, key := setup(t)
	listed := func() int {
		t.Helper()
		keys, err := s.Keys(ctx, lease.OpenPrefix(""))
		if err != nil {
			t.Fatal(err)
		}
		return len(keys)
	}
	save := func(st store.Store, state item.State) error {
		t.Helper()
		h, err := lease.Claim(ctx, st, key, "me", "step", time.Minute, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		it := h.Item()
		it.State = state
		return h.Save(ctx, it)
	}
	// An item that cannot be listed is not saved as open.
	if err := save(noMarkers{s}, item.Proposed); !errors.Is(err, errMarker) {
		t.Fatalf("save: %v, want the marker's error", err)
	}
	if it, _, _ := lease.Load(ctx, s, key); it.State != item.Ready {
		t.Fatalf("state %s, want ready", it.State)
	}
	if err := save(s, item.Proposed); err != nil || listed() != 1 {
		t.Fatalf("proposed: %v, %d listed", err, listed())
	}
	if err := save(s, item.Done); err != nil || listed() != 0 {
		t.Fatalf("done: %v, %d listed", err, listed())
	}
	// Marking a listed item again is not an error.
	it := item.Item{Key: key, State: item.InReview}
	if err := lease.MarkOpen(ctx, s, it); err != nil {
		t.Fatal(err)
	}
	if err := lease.MarkOpen(ctx, s, it); err != nil {
		t.Fatalf("marking twice: %v", err)
	}
}
