package cli_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/cli"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/store/sqlite"
)

func TestDismissAndUndo(t *testing.T) {
	for _, state := range []item.State{item.Escalated, item.Quarantined} {
		t.Run(string(state), func(t *testing.T) {
			e := setup(t)
			if code, _, _ := e.run("sweep"); code != 0 {
				t.Fatal("sweep")
			}
			k := item.IssueKey("127.0.0.1", "o/r", 5)
			setState(t, e.dir, k, state)
			editItem(t, e.dir, k, func(it *item.Item) { it.PR, it.Reason = 7, "why it stopped" })
			_, stats, _ := e.run("--format", "json", "stats")

			code, out, stderr := e.run("items", "dismiss", "o/r#5", "--reason", "fixed by hand")
			if code != 0 || !strings.Contains(out, "dismissed") {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			if _, out, _ := e.run("items", "ls"); strings.Contains(out, "o/r#5") {
				t.Fatalf("ls lists it:\n%s", out)
			}
			if _, out, _ := e.run("--format", "json", "items", "ls"); strings.Contains(out, "o/r#5") {
				t.Fatalf("json ls lists it:\n%s", out)
			}
			if _, out, _ := e.run("items", "ls", "--all"); !strings.Contains(out, "dismissed: fixed by hand") {
				t.Fatalf("ls --all:\n%s", out)
			}
			_, out, _ = e.run("items", "ls", "--all", "--format", "json")
			var listed struct{ Items []item.Item }
			if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed.Items) != 1 {
				t.Fatalf("%v\n%s", err, out)
			}
			got := listed.Items[0]
			if got.State != item.Closed || got.Reason != "why it stopped" || got.Dismissed == nil ||
				got.Dismissed.Reason != "fixed by hand" || got.Dismissed.From != state || got.NextDue != nil {
				t.Fatalf("%+v %+v", got, got.Dismissed)
			}
			if _, out, _ := e.run("items", "show", "o/r#5"); !strings.Contains(out, "fixed by hand") {
				t.Fatalf("show:\n%s", out)
			}
			if _, out, _ := e.run("items", "log", "o/r#5"); !strings.Contains(out, "fixed by hand") {
				t.Fatalf("log:\n%s", out)
			}
			// Rejected, yield and the rest of the pull request counts do not move; the states do.
			_, after, _ := e.run("--format", "json", "stats")
			if a, b := proposals(t, stats), proposals(t, after); !slices.Equal(a, b) {
				t.Fatalf("stats changed: %v -> %v", a, b)
			}
			if code, _, _ := e.run("items", "retry", "o/r#5"); code != cli.ExitUsage {
				t.Fatalf("retry of a dismissed item: %d", code)
			}

			if code, out, stderr := e.run("items", "dismiss", "o/r#5", "--undo"); code != 0 || !strings.Contains(out, "back to "+string(state)) {
				t.Fatalf("undo: %d %s %s", code, out, stderr)
			}
			_, out, _ = e.run("--format", "json", "items", "show", "o/r#5")
			if !strings.Contains(out, `"state": "`+string(state)+`"`) || !strings.Contains(out, "why it stopped") ||
				strings.Contains(out, `"dismissed"`) || !strings.Contains(out, `"next_due"`) {
				t.Fatalf("after undo:\n%s", out)
			}
		})
	}
}

func TestDismissRefusals(t *testing.T) {
	e := setup(t)
	if code, _, _ := e.run("sweep"); code != 0 {
		t.Fatal("sweep")
	}
	k := item.IssueKey("127.0.0.1", "o/r", 5)
	for _, state := range []item.State{item.Ignored, item.InReview, item.Done, item.Closed, item.Running} {
		setState(t, e.dir, k, state)
		code, _, stderr := e.run("items", "dismiss", "o/r#5", "--reason", "x")
		if code != cli.ExitUsage || !strings.Contains(stderr, "is "+string(state)+"; dismiss is only for") {
			t.Fatalf("%s: %d %s", state, code, stderr)
		}
	}
	setState(t, e.dir, k, item.Escalated)
	for _, args := range [][]string{
		{"o/r#5"}, {"o/r#5", "--reason", " "}, {"o/r#5", "--undo", "--reason", "x"},
		{"o/r#5", "o/r#6", "--reason", "x"}, {"--reason", "x"}, {"o/r#5", "--undo"},
	} {
		if code, _, stderr := e.run(append([]string{"items", "dismiss"}, args...)...); code != cli.ExitUsage {
			t.Errorf("%v: %d %s", args, code, stderr)
		}
	}
	st, _ := sqlite.Open(filepath.Join(e.dir, "state.db"))
	if _, err := lease.Claim(context.Background(), st, k, "other", "s", time.Hour, time.Now); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if code, _, stderr := e.run("items", "dismiss", "o/r#5", "--reason", "x"); code != cli.ExitAdapter || !strings.Contains(stderr, "being worked on by other") {
		t.Fatalf("%d %s", code, stderr)
	}
}

func TestUndoRefusedWithLaterRound(t *testing.T) {
	e := setup(t)
	if code, _, _ := e.run("sweep"); code != 0 {
		t.Fatal("sweep")
	}
	k := item.IssueKey("127.0.0.1", "o/r", 5)
	setState(t, e.dir, k, item.Escalated)
	if code, _, stderr := e.run("items", "dismiss", "o/r#5", "--reason", "x"); code != 0 {
		t.Fatal(stderr)
	}

	st, err := sqlite.Open(filepath.Join(e.dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := lease.Load(context.Background(), st, k)
	if err != nil {
		t.Fatal(err)
	}
	later := first
	later.Key, later.Round = first.NextRoundKey(), 2
	// Any state counts, a dismissed round included.
	later.State, later.Dismissed = item.Closed, &item.Dismissal{At: time.Now(), Reason: "y", From: item.Escalated}
	if err := lease.Create(context.Background(), st, later); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	_, before, _ := e.run("--format", "json", "items", "show", k)
	code, _, stderr := e.run("items", "dismiss", k, "--undo")
	if code != cli.ExitUsage || !strings.Contains(stderr, later.Key) {
		t.Fatalf("%d %s", code, stderr)
	}
	if _, after, _ := e.run("--format", "json", "items", "show", k); after != before {
		t.Fatalf("round 1 changed:\n%s\n%s", before, after)
	}
	if code, out, stderr := e.run("items", "dismiss", later.Key, "--undo"); code != 0 || !strings.Contains(out, "back to escalated") {
		t.Fatalf("undo of the last round: %d %s %s", code, out, stderr)
	}
}

func TestVersionListsDismiss(t *testing.T) {
	e := setup(t)
	if _, out, _ := e.run("--format", "json", "version"); !strings.Contains(out, `"items-dismiss"`) {
		t.Fatal(out)
	}
}

// proposals is each lane's proposed, merged, rejected and yield from `stats --format json`.
func proposals(t *testing.T, out string) []float64 {
	t.Helper()
	var s struct {
		Lanes []struct{ Proposed, Merged, Rejected, Yield float64 }
	}
	if err := json.Unmarshal([]byte(out), &s); err != nil || len(s.Lanes) == 0 {
		t.Fatalf("%v\n%s", err, out)
	}
	var n []float64
	for _, l := range s.Lanes {
		n = append(n, l.Proposed, l.Merged, l.Rejected, l.Yield)
	}
	return n
}

func editItem(t *testing.T, dir, k string, edit func(*item.Item)) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	doc, v, err := st.Get(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	var it item.Item
	if err := json.Unmarshal(doc, &it); err != nil {
		t.Fatal(err)
	}
	edit(&it)
	b, _ := json.Marshal(it)
	if _, err := st.Put(ctx, k, b, v); err != nil {
		t.Fatal(err)
	}
}
