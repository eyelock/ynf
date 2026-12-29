package codescan

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/tracker"
)

// TestKeysReadBack: whatever a tool and a rule are called, the key is one reference segment and
// names them again.
func TestKeysReadBack(t *testing.T) {
	for _, c := range []struct{ tool, rule string }{
		{"CodeQL", "go/path-injection"},
		{"Semgrep OSS", "a.b..c:d#e~f%g h"},
	} {
		k := key("o/r", c.tool, c.rule, 0)
		j, err := parseKey(k)
		if err != nil || j.repo != "o/r" || j.tool != c.tool || j.rule != c.rule || j.alert != 0 {
			t.Fatalf("%q: %+v %v", k, j, err)
		}
		for _, bad := range []string{"/", " ", "#", ".."} {
			if strings.Contains(k, bad) {
				t.Fatalf("%q holds %q", k, bad)
			}
		}
	}
	if j, err := parseKey(key("o/r", "CodeQL", "x", 12)); err != nil || j.alert != 12 {
		t.Fatalf("%+v %v", j, err)
	}
	for _, k := range []string{"o/r#1", "code-scanning:o:r:CodeQL", "code-scanning:o:r:CodeQL:x:nope"} {
		if _, err := parseKey(k); err == nil {
			t.Fatalf("%q was read", k)
		}
	}
}

func TestParse(t *testing.T) {
	c, err := Parse(map[string]any{"provider": "github", "source": "code-scanning"})
	if err != nil || c != Default() {
		t.Fatalf("%+v %v", c, err)
	}
	for _, m := range []map[string]any{
		{"source": "dependabot"}, {"source": "code-scanning", "min_severity": "error"},
		{"source": "code-scanning", "group_by": "file"}, {"source": "code-scanning", "recheck_after": "soon"},
		{"source": "code-scanning", "site": "x"},
	} {
		if _, err := Parse(m); err == nil {
			t.Fatalf("%v was accepted", m)
		}
	}
}

type fake struct {
	alerts []forge.Alert
	err    error
}

func (f fake) CodeAlerts(context.Context, string, string) ([]forge.Alert, error) {
	return slices.Clone(f.alerts), f.err
}

func (f fake) CodeAnalysed(context.Context, string, string, string) (time.Time, error) {
	return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), f.err
}

func (f fake) DefaultBranch(context.Context, string) (string, error) { return "main", f.err }

// TestJobs: one job per rule of the alerts severe enough, on any forge, open while one is.
func TestJobs(t *testing.T) {
	ctx := context.Background()
	f := fake{alerts: []forge.Alert{
		{Number: 3, Rule: "r", Tool: "Semgrep OSS", Severity: "critical", Path: "b.go", Line: 2, Message: "two\nlines", URL: "u3"},
		{Number: 1, Rule: "r", Tool: "Semgrep OSS", Severity: "high", Path: "a.go", Line: 1, Message: "m", URL: "u1"},
		{Number: 2, Rule: "quiet", Tool: "Semgrep OSS", Severity: "medium"},
		{Number: 4, Rule: "style", Tool: "Semgrep OSS"},
	}}
	tr := New(Default(), "ghe.example.test", f)
	jobs, err := tr.Search(ctx, "ghe.example.test/o/r")
	if err != nil || len(jobs) != 1 || !slices.Equal(jobs[0].Signals, []string{"1", "3"}) {
		t.Fatalf("%+v %v", jobs, err)
	}
	tk, text, err := tr.Get(ctx, jobs[0].Key)
	if err != nil || tk.State != "open" || tk.Repo != "ghe.example.test/o/r" || tk.CheckedAt == nil ||
		!slices.Equal(tk.Labels, []string{"rule:r", "severity:critical", "tool:Semgrep-OSS"}) {
		t.Fatalf("%+v %v", tk, err)
	}
	if text.Body != "- a.go:1: m\n  u1\n- b.go:2: two lines\n  u3\n" || text.Title != "Fix code scanning alerts for r (Semgrep OSS)" ||
		text.URL != "https://ghe.example.test/o/r/security/code-scanning?query=is%3Aopen+rule%3Ar" {
		t.Fatalf("%+v", text)
	}
	if tk, _, err := New(Default(), "github.com", fake{}).Get(ctx, jobs[0].Key); err != nil || tk.State != "closed" {
		t.Fatalf("%+v %v", tk, err)
	}
	down := New(Default(), "github.com", fake{err: errors.New("403")})
	if _, _, err := down.Get(ctx, jobs[0].Key); err == nil || errors.Is(err, tracker.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := down.Search(ctx, "o/r"); err == nil {
		t.Fatal("an unreadable repository had no alerts")
	}
	if down.Check(ctx, "o/r") == nil || tr.Check(ctx, "o/r") != nil {
		t.Fatal("check")
	}
	if tr.Comment(ctx, "", "", "") == nil || tr.Label(ctx, "", nil, nil) == nil || tr.Takes() != (tracker.Takes{}) {
		t.Fatal("it takes no write")
	}
	c := Default()
	c.RecheckAfter = "2h"
	if got := New(c, "github.com", f).Completion(); got != (tracker.Completion{Cleared: true, RecheckAfter: 2 * time.Hour, ReportsCheckedAt: true}) {
		t.Fatalf("%+v", got)
	}
	if s := tr.Searching(); !s.Can || !s.Scoped {
		t.Fatalf("%+v", s)
	}
}
