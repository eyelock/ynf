package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/store"
	"github.com/eyelock/ynf/internal/store/sqlite"
)

type countingStore struct {
	store.Store
	gets int
}

func (c *countingStore) Get(ctx context.Context, key string) ([]byte, string, error) {
	c.gets++
	return c.Store.Get(ctx, key)
}

// The count of open proposals is what a scan of every item gives, without reading the items that
// are not open proposals of the lane.
func TestOpenProposals(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "ynf.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := &countingStore{Store: db}
	e := &Engine{Store: st}
	put := func(key, repo, lane string, state item.State) {
		t.Helper()
		doc, _ := json.Marshal(item.Item{Key: key, Repo: repo, Lane: lane, State: state})
		if _, err := st.Put(ctx, key, doc, ""); err != nil {
			t.Fatal(err)
		}
	}
	// Stored as an older ynf left them: nothing lists the open proposals yet.
	put("item/a", "o/r", "fmt", item.Proposed)
	put("item/b", "o/r", "fmt", item.InReview)
	put("item/c", "o/r", "other", item.Proposed)
	put("item/d", "o/other", "fmt", item.Proposed)
	for i := range 50 {
		put(fmt.Sprintf("item/done%02d", i), "o/r", "fmt", item.Done)
	}
	count := func(want int) {
		t.Helper()
		l, err := e.laneFacts(ctx, e.repoOf(item.Item{Repo: "o/r"}), "fmt")
		if err != nil {
			t.Fatal(err)
		}
		if l.OpenProposals != want {
			t.Fatalf("open proposals = %d, want %d", l.OpenProposals, want)
		}
	}
	count(2)
	st.gets = 0
	count(2)
	// The lane's state, the index's flag and the three items listed under the lane.
	if st.gets != 5 {
		t.Errorf("a count read %d documents, want 5", st.gets)
	}

	save := func(key string, state item.State) {
		t.Helper()
		h, err := lease.Claim(ctx, st, key, "me", "step", time.Minute, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		it := h.Item()
		it.State = state
		if err := h.Save(ctx, it); err != nil {
			t.Fatal(err)
		}
		if err := h.Release(ctx); err != nil {
			t.Fatal(err)
		}
	}
	save("item/done00", item.Proposed)
	count(3)
	save("item/done00", item.InReview)
	count(3)
	save("item/done00", item.Done)
	save("item/a", item.Closed)
	count(1)
	if keys, _ := st.Keys(ctx, lease.OpenPrefix("fmt")); len(keys) != 2 {
		t.Errorf("markers after items left review: %v", keys)
	}
	// A marker a crash left behind, for an item that is not open or not there, is not counted.
	for _, key := range []string{"item/a", "item/gone"} {
		if err := lease.MarkOpen(ctx, st, item.Item{Key: key, Lane: "fmt"}); err != nil {
			t.Fatal(err)
		}
	}
	count(1)
	// One saved by an older ynf since the index was built is listed by the next sweep.
	put("item/late", "o/r", "fmt", item.Proposed)
	count(1)
	items, err := e.allItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.markOpen(ctx, items); err != nil {
		t.Fatal(err)
	}
	count(2)
}
