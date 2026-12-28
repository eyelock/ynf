package item_test

import (
	"testing"

	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/tracker"
)

func TestRoundsHaveTheirOwnKeysAndBranches(t *testing.T) {
	ref := tracker.Ref{Host: "alerts.example.test", Key: "PLAT-881"}
	first := item.Item{Key: item.Key(ref), Ticket: ref}
	second := item.Item{Key: first.NextRoundKey(), Ticket: ref, Round: 2}
	for got, want := range map[string]string{
		first.NextRoundKey():                            "item/alerts.example.test/PLAT-881/round-2",
		second.NextRoundKey():                           "item/alerts.example.test/PLAT-881/round-3",
		item.RoundKey(first.Key, 1):                     first.Key,
		first.BranchName():                              "ynf/plat-881",
		second.BranchName():                             "ynf/plat-881-round-2",
		(item.Item{Round: 1, Ticket: ref}).BranchName(): "ynf/plat-881",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if !item.Merged.Settled() || item.Merged.Final() {
		t.Error("merged is settled and not final")
	}
}
