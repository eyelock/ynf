package cmdtracker_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/tracker"
	"github.com/eyelock/ynf/internal/tracker/cmdtracker"
)

// script is a tracker command: a shell script, run with the operation as $1 and its argument as $2.
func script(t *testing.T, body string, edit ...func(*cmdtracker.Config)) (*cmdtracker.Tracker, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "source")
	if err := os.WriteFile(path, []byte("#!/bin/sh\ncd '"+dir+"'\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	c := cmdtracker.Config{Provider: "command", Site: "https://source.example.test", Command: []string{path}, Comment: true, Label: true}
	for _, f := range edit {
		f(&c)
	}
	tr, err := cmdtracker.New(c)
	if err != nil {
		t.Fatal(err)
	}
	return tr, dir
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSearchAndGet(t *testing.T) {
	ctx := context.Background()
	tr, dir := script(t, `echo "$@" >>args; cat >stdin
case $1 in
search) echo '{"jobs":[{"key":"A-1","signals":["s1","s2"]},{"key":"A-2"},{"key":"A-1"}]}' ;;
get) echo '{"ticket":{"title":"T","body":"B","url":"https://source.example.test/A-1","state":"closed","labels":["b","a"],"repo":"o/r","checked_at":"2026-12-29T10:00:00Z"}}' ;;
esac`)
	jobs, err := tr.Search(ctx, "github.com/o/r")
	if err != nil || len(jobs) != 2 || jobs[0].Key != "A-1" || !slices.Equal(jobs[0].Signals, []string{"s1", "s2"}) {
		t.Fatalf("%+v %v", jobs, err)
	}
	if got := read(t, dir, "stdin"); got != `{"repo":"github.com/o/r"}` {
		t.Fatal(got)
	}
	ft, text, err := tr.Get(ctx, "A-1")
	if err != nil || ft.State != "closed" || ft.Repo != "o/r" || !slices.Equal(ft.Labels, []string{"a", "b"}) ||
		ft.CheckedAt == nil || !ft.CheckedAt.Equal(time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", ft, err)
	}
	if text != (tracker.Text{Title: "T", Body: "B", URL: "https://source.example.test/A-1"}) {
		t.Fatalf("%+v", text)
	}
	if got := read(t, dir, "args"); got != "search github.com/o/r\nget A-1\n" {
		t.Fatalf("%q", got)
	}
}

func TestNullAndAbsent(t *testing.T) {
	ctx := context.Background()
	tr, _ := script(t, `case $1 in
search) echo '{"jobs":[]}' ;;
get) if [ "$2" = gone ]; then echo '{"ticket":null}'; else echo '{"ticket":{"title":"T","body":null,"repo":null,"url":null,"checked_at":null,"state":"open","labels":[]}}'; fi ;;
esac`)
	if jobs, err := tr.Search(ctx, "h/o/r"); err != nil || len(jobs) != 0 {
		t.Fatalf("%v %v", jobs, err)
	}
	if _, _, err := tr.Get(ctx, "gone"); !errors.Is(err, tracker.ErrNotFound) {
		t.Fatal(err)
	}
	ft, text, err := tr.Get(ctx, "A-1")
	if err != nil || ft.CheckedAt != nil || ft.Repo != "" || text.URL != "" {
		t.Fatalf("%+v %+v %v", ft, text, err)
	}
}

func TestComment(t *testing.T) {
	tr, dir := script(t, `echo "$@" >args; cat >stdin; echo '{}'`)
	if err := tr.Comment(context.Background(), "A-1", "<!-- m -->", "hello"); err != nil {
		t.Fatal(err)
	}
	want := `{"key":"A-1","marker":"\u003c!-- m --\u003e","text":"hello\n\n\u003c!-- m --\u003e"}`
	if got := read(t, dir, "stdin"); got != want {
		t.Fatal(got)
	}
	if got := read(t, dir, "args"); got != "comment A-1\n" {
		t.Fatal(got)
	}
}

func TestLabel(t *testing.T) {
	tr, dir := script(t, `cat >stdin; echo '{}'`)
	if err := tr.Label(context.Background(), "A-1", []string{"x"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, "stdin"); got != `{"add":["x"],"key":"A-1","remove":[]}` {
		t.Fatal(got)
	}
}

// TestUndeclaredWrites: a command that does not declare a write is never run for it.
func TestUndeclaredWrites(t *testing.T) {
	ctx := context.Background()
	tr, dir := script(t, `touch ran; echo '{}'`, func(c *cmdtracker.Config) { c.Comment, c.Label = false, false })
	if tr.Takes() != (tracker.Takes{}) {
		t.Fatal(tr.Takes())
	}
	if tr.Comment(ctx, "A-1", "m", "b") == nil || tr.Label(ctx, "A-1", []string{"x"}, nil) == nil {
		t.Fatal("a write it does not take")
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("it ran")
	}
}

// TestErrorsAreNeverEmptyResults: a failing command, or one writing something else, is an error.
func TestErrorsAreNeverEmptyResults(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct{ body, want string }{
		"non-zero exit":     {`echo '{"jobs":[],"ticket":null}'; echo "no token" >&2; exit 3`, "exit status 3: no token"},
		"silent failure":    {`exit 1`, "exit status 1"},
		"nothing written":   {`true`, "not one JSON value"},
		"two values":        {`echo '{"jobs":[],"ticket":null} {}'`, "not one JSON value"},
		"an empty object":   {`echo '{}'`, "does not match the schema"},
		"a mistyped member": {`echo '{"jobz":[]}'`, "does not match the schema"},
		"too much":          {`head -c 9000000 /dev/zero`, "wrote more than"},
	} {
		tr, _ := script(t, c.body)
		_, serr := tr.Search(ctx, "h/o/r")
		_, _, gerr := tr.Get(ctx, "A-1")
		for _, err := range []error{serr, gerr} {
			if err == nil || !strings.Contains(err.Error(), c.want) || errors.Is(err, tracker.ErrNotFound) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	tr, _ := script(t, `echo '{"ticket":{"title":"T","state":"open","labels":[],"checked_at":"yesterday"}}'`)
	if _, _, err := tr.Get(ctx, "A-1"); err == nil || !strings.Contains(err.Error(), "RFC 3339") {
		t.Fatal(err)
	}
}

// TestNoShellAndOnlyTheNamedVariables: an argument is passed as it is, and ynf's other variables
// are not passed at all.
func TestNoShellAndOnlyTheNamedVariables(t *testing.T) {
	t.Setenv("SOURCE_TOKEN", "s3cret")
	t.Setenv("YNF_FORGE_SECRET", "forge")
	tr, dir := script(t, `printf '%s' "$2" >arg; env >env; echo '{"ticket":null}'`,
		func(c *cmdtracker.Config) { c.Env = []string{"SOURCE_TOKEN", "UNSET_ONE"} })
	key := "a;$(touch${IFS}pwned)"
	if _, _, err := tr.Get(context.Background(), key); !errors.Is(err, tracker.ErrNotFound) {
		t.Fatal(err)
	}
	if got := read(t, dir, "arg"); got != key {
		t.Fatal(got)
	}
	env := read(t, dir, "env")
	if !strings.Contains(env, "SOURCE_TOKEN=s3cret") || strings.Contains(env, "forge") || strings.Contains(env, "UNSET_ONE") {
		t.Fatal(env)
	}
}

func TestLongStderrKeepsItsEnd(t *testing.T) {
	tr, _ := script(t, `head -c 5000 /dev/zero | tr '\0' x >&2; echo the-end >&2; exit 1`)
	_, err := tr.Search(context.Background(), "h/o/r")
	if err == nil || !strings.HasSuffix(err.Error(), "the-end") || len(err.Error()) > 2200 {
		t.Fatal(err)
	}
}

func TestNewAndCheck(t *testing.T) {
	ctx := context.Background()
	c, err := cmdtracker.Parse(map[string]any{"provider": "command", "site": "https://s.example.test", "command": []any{"sh"}, "done": "cleared", "reports_checked_at": true})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := cmdtracker.New(c)
	if err != nil {
		t.Fatal(err)
	}
	if got := tr.Completion(); !got.Cleared || !got.ReportsCheckedAt || got.RecheckAfter != tracker.DefaultRecheckAfter {
		t.Fatalf("%+v", got)
	}
	if tr.Host() != "s.example.test" || !tr.Searching().Scoped || !tr.Searching().FullNames || tr.Check(ctx) != nil {
		t.Fatal(tr.Host(), tr.Searching(), tr.Check(ctx))
	}
	c.Command = []string{"ynf-no-such-program"}
	if tr, err = cmdtracker.New(c); err != nil || tr.Check(ctx) == nil {
		t.Fatal("a command that is not there")
	}
	if _, err := cmdtracker.Parse(map[string]any{"server": 1}); err == nil {
		t.Fatal("an unknown key")
	}
	for _, edit := range []func(*cmdtracker.Config){
		func(c *cmdtracker.Config) { c.Site = "nowhere" },
		func(c *cmdtracker.Config) { c.Command = nil },
		func(c *cmdtracker.Config) { c.Done = "later" },
		func(c *cmdtracker.Config) { c.Done = "merged" },
		func(c *cmdtracker.Config) { c.RecheckAfter = "soon" },
	} {
		bad := c
		edit(&bad)
		if _, err := cmdtracker.New(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
