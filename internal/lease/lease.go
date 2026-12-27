// Package lease gives one ynf instance an exclusive, fault-tolerant claim on a work item
// (ADR-005): a compare-and-swap on the item document that bumps an epoch, a heartbeat that
// renews it, and fencing so a holder that lost its lease without knowing cannot write.
package lease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/store"
)

// ErrHeld means another owner holds a live lease on the item.
var ErrHeld = errors.New("lease: held by another owner")

// ErrLost means this holder no longer owns the item; it must stop and write nothing more.
var ErrLost = errors.New("lease: lost")

// Load reads an item document.
func Load(ctx context.Context, s store.Store, key string) (item.Item, string, error) {
	doc, v, err := s.Get(ctx, key)
	if err != nil {
		return item.Item{}, "", err
	}
	var it item.Item
	if err := json.Unmarshal(doc, &it); err != nil {
		return item.Item{}, "", fmt.Errorf("item %s: %w", key, err)
	}
	return it, v, nil
}

// Create writes a new item document; ErrConflict if one exists.
func Create(ctx context.Context, s store.Store, it item.Item) error {
	doc, err := json.Marshal(it)
	if err != nil {
		return err
	}
	_, err = s.Put(ctx, it.Key, doc, "")
	return err
}

// Holder is a live claim on one item.
type Holder struct {
	s     store.Store
	key   string
	owner string
	ttl   time.Duration
	now   func() time.Time

	// expired is set when the claim took over a lease that had run out: its holder died or stalled.
	expired bool

	mu      sync.Mutex
	version string
	item    item.Item
	lost    bool
}

// Claim takes the item unless a live lease held by another owner is on it. It does take over a
// live lease whose Owner is the same: that is a restart of this instance, which has lost the step
// the lease was for. The lease cannot tell that from a second step of this very process, so a
// caller that may step one item concurrently in one process must keep a second step off it before
// claiming (engine.Handle's in-flight set does), or the running step loses its lease on its next
// renewal. stepID identifies this step's side effects (ADR-005: idempotency per step).
func Claim(ctx context.Context, s store.Store, key, owner, stepID string, ttl time.Duration, now func() time.Time) (*Holder, error) {
	it, v, err := Load(ctx, s, key)
	if err != nil {
		return nil, err
	}
	t := now()
	if it.Lease.Held(t) && it.Lease.Owner != owner {
		return nil, ErrHeld
	}
	var epoch int64 = 1
	expired := it.Lease != nil && !it.Lease.Held(t)
	if it.Lease != nil {
		epoch = it.Lease.Epoch + 1
	}
	it.Lease = &item.Lease{Owner: owner, Epoch: epoch, StepID: stepID, Acquired: t, ExpiresAt: t.Add(ttl)}
	doc, err := json.Marshal(it)
	if err != nil {
		return nil, err
	}
	nv, err := s.Put(ctx, key, doc, v)
	if errors.Is(err, store.ErrConflict) {
		return nil, ErrHeld
	}
	if err != nil {
		return nil, err
	}
	return &Holder{s: s, key: key, owner: owner, ttl: ttl, now: now, version: nv, item: it, expired: expired}, nil
}

// Expired reports whether this claim took over a lease that had run out, which means its holder
// died or stalled without releasing it.
func (h *Holder) Expired() bool { return h.expired }

// Item returns the item as this holder last wrote it.
func (h *Holder) Item() item.Item {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.item
}

// Epoch is this claim's epoch.
func (h *Holder) Epoch() int64 { return h.Item().Lease.Epoch }

// StepID is this claim's step id.
func (h *Holder) StepID() string { return h.Item().Lease.StepID }

// Save writes the item, fenced: it fails with ErrLost unless this holder's version is still
// current, which is only true while no one else has claimed the item.
func (h *Holder) Save(ctx context.Context, it item.Item) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lost {
		return ErrLost
	}
	it.Lease = h.item.Lease
	it.Updated = h.now()
	return h.put(ctx, it)
}

// Renew extends the lease. A holder whose renewal fails must stop. A released holder has no
// lease to extend, so a renewal that loses the race with Release (a heartbeat tick already
// taken when the step ended) reports ErrLost rather than dereferencing the cleared lease.
func (h *Holder) Renew(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lost || h.item.Lease == nil {
		return ErrLost
	}
	it := h.item
	l := *it.Lease
	l.ExpiresAt = h.now().Add(h.ttl)
	it.Lease = &l
	return h.put(ctx, it)
}

// Release clears the lease, keeping the item as last saved.
func (h *Holder) Release(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lost {
		return ErrLost
	}
	it := h.item
	it.Lease = nil
	return h.put(ctx, it)
}

// Heartbeat renews every interval until ctx ends, calling onRenewed (if set) with the item after
// each renewal. If a renewal fails, it calls onLost once and returns: the holder must stop the
// work it is doing.
func (h *Holder) Heartbeat(ctx context.Context, interval time.Duration, onRenewed func(item.Item), onLost func(error)) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := h.Renew(ctx); err != nil {
				if ctx.Err() == nil {
					onLost(err)
				}
				return
			}
			if onRenewed != nil {
				onRenewed(h.Item())
			}
		}
	}
}

// put writes with the held version; caller holds mu.
func (h *Holder) put(ctx context.Context, it item.Item) error {
	doc, err := json.Marshal(it)
	if err != nil {
		return err
	}
	was, is := Open(h.item.State), Open(it.State)
	if is && !was {
		if err := MarkOpen(ctx, h.s, it); err != nil {
			return err
		}
	}
	nv, err := h.s.Put(ctx, h.key, doc, h.version)
	if errors.Is(err, store.ErrConflict) {
		h.lost = true
		return ErrLost
	}
	if err != nil {
		return err
	}
	h.version, h.item = nv, it
	if was && !is {
		// The item is saved: a marker left behind costs one read and is not counted.
		_ = unmarkOpen(ctx, h.s, it)
	}
	return nil
}
