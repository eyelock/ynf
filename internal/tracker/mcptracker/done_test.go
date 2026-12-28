package mcptracker_test

import (
	"context"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/tracker"
	"github.com/eyelock/ynf/internal/tracker/mcptracker"
)

func TestDoneAndWhatItTakes(t *testing.T) {
	c := config(t, map[string]any{"issueKey": "{key}"})
	tr := connect(t, &fakeJira{status: "Open", labels: []string{"a"}}, c)
	if got := tracker.CompletionOf(tr); got != (tracker.Completion{}) {
		t.Fatalf("%+v", got)
	}
	if got := tracker.TakesOf(tr); !got.Comments || !got.Labels {
		t.Fatalf("%+v", got)
	}

	c.Done, c.Comment.Tool, c.Label.Tool = "cleared", "", ""
	tr = connect(t, &fakeJira{status: "Open", labels: []string{"a"}}, c)
	if got := tracker.CompletionOf(tr); got != (tracker.Completion{Cleared: true, RecheckAfter: 24 * time.Hour}) {
		t.Fatalf("%+v", got)
	}
	if got := tracker.TakesOf(tr); got.Comments || got.Labels {
		t.Fatalf("%+v", got)
	}
	if err := tr.Check(context.Background()); err != nil {
		t.Fatal(err)
	}

	c.RecheckAfter, c.Fields.CheckedAt = "2d", `"2026-12-01T10:00:00Z"`
	tr = connect(t, &fakeJira{status: "Open", labels: []string{"a"}}, c)
	if got := tracker.CompletionOf(tr); got.RecheckAfter != 48*time.Hour || !got.ReportsCheckedAt {
		t.Fatalf("%+v", got)
	}
	ft, _, err := tr.Get(context.Background(), "PLAT-1")
	if err != nil || ft.CheckedAt == nil || !ft.CheckedAt.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", ft, err)
	}
	c.Fields.CheckedAt = `"yesterday"`
	if _, _, err := connect(t, &fakeJira{status: "Open", labels: []string{"a"}}, c).Get(context.Background(), "PLAT-1"); err == nil {
		t.Fatal("a time that is not RFC 3339 should be refused")
	}
}

func TestBadDoneSettingsFailWhenRead(t *testing.T) {
	for name, set := range map[string][3]string{
		"unknown done":            {"gone", "", ""},
		"recheck without cleared": {"", "1h", ""},
		"bad recheck":             {"cleared", "soon", ""},
		"checked_at when merged":  {"merged", "", "result.x"},
	} {
		c := config(t, map[string]any{})
		c.Done, c.RecheckAfter, c.Fields.CheckedAt = set[0], set[1], set[2]
		if _, err := mcptracker.New(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
