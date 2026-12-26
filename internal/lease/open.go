package lease

import (
	"context"
	"errors"

	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/store"
)

// A lane's open proposals are listed in the store, one marker document each, so a step can count
// them without reading every item. A marker is written before its item is saved as open and
// removed after it is saved as anything else, so a crash leaves a marker too many, never one too
// few: whoever counts reads each marked item and counts only those still open. Only the item's
// lease holder removes its marker.

// OpenPrefix is where a lane's markers are; what follows it is the item's key.
func OpenPrefix(lane string) string { return "open/" + lane + "/" }

// Open reports whether an item is a proposal awaiting review.
func Open(s item.State) bool { return s == item.Proposed || s == item.InReview }

// MarkOpen lists an item among its lane's open proposals. Marking it twice is not an error.
func MarkOpen(ctx context.Context, s store.Store, it item.Item) error {
	_, err := s.Put(ctx, OpenPrefix(it.Lane)+it.Key, []byte("{}"), "")
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}

func unmarkOpen(ctx context.Context, s store.Store, it item.Item) error {
	key := OpenPrefix(it.Lane) + it.Key
	_, v, err := s.Get(ctx, key)
	if err == nil {
		err = s.Delete(ctx, key, v)
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}
