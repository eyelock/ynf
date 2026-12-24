package policy

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/eyelock/ynf"
)

const addSource = `version: 1
defaults:
  attempts: 2
lanes:
  tidy:
    # Searches once a quarter of an hour.
    id: team/tidy
    kind: originate
    intake: [{github.search: q, every: 15m}]   # the search
    run:
      command:
        # the command
        argv: [x]

    when: {converged: open_pr}
`

// add adds a lane and checks that what comes back is what a fresh show says.
func add(t *testing.T, doc, base string, n NewLane) (*Edited, error) {
	t.Helper()
	var in, under []byte
	if doc != "" {
		in = []byte(doc)
	}
	if base != "" {
		under = []byte(base)
	}
	e, err := Add(in, under, n)
	if string(in) != doc {
		t.Fatal("Add changed its input")
	}
	if err != nil {
		return nil, err
	}
	fresh := mustShow(t, string(e.Doc), base)
	if e.Shown.Fingerprint != fresh.Fingerprint || !e.Shown.Complete || !fresh.Complete {
		t.Errorf("not complete, or not what a fresh show says: %+v\n%s", fresh.Problems, e.Doc)
	}
	l := e.Shown.Lanes[n.Name]
	if len(e.Shown.Lanes) != 1 || l == nil || l.Effective["enabled"] != false || asMap(l.Set)["id"] != nil {
		t.Errorf("want only %s, switched off and without id: %+v", n.Name, l)
	}
	return e, nil
}

func refusedFor(t *testing.T, err error, reason string) *EditError {
	t.Helper()
	var e *EditError
	if !errors.As(err, &e) || e.Reason != reason {
		t.Fatalf("want %s, got %v", reason, err)
	}
	return e
}

func TestAddCopyKeepsTheLaneText(t *testing.T) {
	e, err := add(t, addSource, "", NewLane{Name: "tidy-2", Copy: "tidy"})
	if err != nil {
		t.Fatal(err)
	}
	want := addSource + `  tidy-2:
    # Searches once a quarter of an hour.
    kind: originate
    intake: [{github.search: q, every: 15m}]   # the search
    run:
      command:
        # the command
        argv: [x]

    when: {converged: open_pr}
    enabled: false
`
	if string(e.Doc) != want {
		t.Errorf("got:\n%s", e.Doc)
	}
	if len(e.Notices) != 0 {
		t.Errorf("notices: %+v", e.Notices)
	}
	if !slices.ContainsFunc(e.Shown.NotChecked, func(p Problem) bool { return p.Code == CodeNameNotChecked && p.Path == "/lanes/tidy-2" }) {
		t.Errorf("not checked: %+v", e.Shown.NotChecked)
	}
}

func TestAddFromAnotherFile(t *testing.T) {
	// A file written with four spaces, CRLF endings and a byte order mark keeps them.
	dest := "\ufeffversion: 1\r\nlanes:\r\n    a:\r\n        kind: originate\r\n        intake: [{github.search: q, every: 1m}]\r\n        run: {command: {argv: [x]}}\r\n        when: {converged: open_pr}\r\n\r\n    b:\r\n        kind: originate\r\n        intake: [{github.search: q, every: 1m}]\r\n        run: {command: {argv: [x]}}\r\n        when: {converged: open_pr}\r\n\r\n# the end\r\n"
	e, err := add(t, dest, "", NewLane{Name: "c", From: []byte(addSource), Lane: "tidy"})
	if err != nil {
		t.Fatal(err)
	}
	got := string(e.Doc)
	if !strings.HasPrefix(got, "\ufeff") || strings.Count(got, "\r\n") != strings.Count(got, "\n") ||
		!strings.Contains(got, "\r\n\r\n    c:\r\n      # Searches once") || !strings.HasSuffix(got, "# the end\r\n") {
		t.Errorf("%q", got)
	}
	// The source's defaults do not come with the lane.
	if !slices.Equal(noticeCodes(e), []string{NoticeInheritanceChanged}) || e.Notices[0].Path != "/lanes/c/attempts" {
		t.Errorf("%+v", e.Notices)
	}
}

const baseLanes = `version: 1
defaults:
  retention: 7d
lanes:
  docs:
    # From the configuration repository.
    id: config/docs
    enabled: true
    kind: originate
    intake: [{github.search: q, every: 1h}]
    run:
      command: {argv: [docs]}
    when:
      converged: open_pr
`

const overrideLanes = `version: 1
lanes:
  docs:
    # Ours is slower.
    attempts: 1
    run:
      command:
        argv: [ours]
`

func TestAddCopiesAnOverrideMerged(t *testing.T) {
	_, err := add(t, overrideLanes, "", NewLane{Name: "docs-2", Copy: "docs"})
	if e := refusedFor(t, err, ReasonNeedsBase); len(e.Problems) == 0 {
		t.Error("no problems given")
	}
	e, err := add(t, overrideLanes, baseLanes, NewLane{Name: "docs-2", Copy: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	got := string(e.Doc)
	for _, want := range []string{"# From the configuration repository.", "# Ours is slower.", "[ours]", "attempts: 1", "enabled: false"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if !strings.HasPrefix(got, overrideLanes) || strings.Contains(got, "config/docs") || len(e.Notices) != 0 {
		t.Errorf("%+v\n%s", e.Notices, got)
	}
	// A lane taken from the base file stands alone.
	e, err = add(t, overrideLanes, baseLanes, NewLane{Name: "docs-3", From: []byte(baseLanes), Lane: "docs"})
	if err != nil || !strings.Contains(string(e.Doc), "[docs]") || len(e.Notices) != 0 {
		t.Fatalf("%v %+v", err, e)
	}
	// An override in another file is merged with the base file.
	e, err = add(t, "version: 1\nlanes: {}\n", baseLanes, NewLane{Name: "x", From: []byte(overrideLanes), Lane: "docs"})
	if err != nil || !strings.Contains(string(e.Doc), "[ours]") {
		t.Fatal(err)
	}
}

func TestAddStarters(t *testing.T) {
	for _, s := range Starters {
		if s.Description == "" {
			t.Errorf("%s has no description", s.Name)
		}
		// A factory with no lanes file gets a valid one.
		e, err := add(t, "", "", NewLane{Name: "first", Starter: s.Name})
		if err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
		if err := ValidateYAML(ynf.LanesSchema, "https://eyelock.github.io/ynf/schema/lanes.schema.json", e.Doc); err != nil {
			t.Errorf("%s: %v", s.Name, err)
		}
		if _, err := Load(e.Doc); err != nil {
			t.Errorf("%s: %v\n%s", s.Name, err, e.Doc)
		}
		for _, never := range []string{"vendor", "_KEY", "_TOKEN", "claude", "codex", "cursor", "env:"} {
			if strings.Contains(string(e.Doc), never) {
				t.Errorf("%s names %q", s.Name, never)
			}
		}
		if _, err := add(t, string(e.Doc), "", NewLane{Name: "second", Starter: s.Name}); err != nil {
			t.Errorf("%s: %v", s.Name, err)
		}
	}
}

func TestAddIntoFilesWithNoLanes(t *testing.T) {
	for _, doc := range []string{
		"# mine\n", "version: 1\n", "version: 1\nlanes:\n", "version: 1\nlanes: {}   # none yet\n", "version: 1\nlanes: ~\n",
		"version: 1\nlanes: null # none\ndefaults:\n  attempts: 2\n",
	} {
		e, err := add(t, doc, "", NewLane{Name: "a", Starter: "command"})
		if err != nil {
			t.Errorf("%q: %v", doc, err)
			continue
		}
		if i := strings.Index(doc, "#"); i >= 0 {
			if c, _, _ := strings.Cut(doc[i:], "\n"); !strings.Contains(string(e.Doc), c) {
				t.Errorf("%q lost %q:\n%s", doc, c, e.Doc)
			}
		}
	}
}

func TestAddRefuses(t *testing.T) {
	for _, c := range []struct {
		name, doc, base, reason string
		add                     NewLane
	}{
		{"a name in the file", addSource, "", ReasonLaneExists, NewLane{Name: "tidy", Starter: "command"}},
		{"a name only in the base", addSource, baseLanes, ReasonLaneExists, NewLane{Name: "docs", Starter: "command"}},
		{"a bad name", addSource, "", ReasonInvalid, NewLane{Name: "Not A Name", Starter: "command"}},
		{"no name", addSource, "", ReasonBadChange, NewLane{Starter: "command"}},
		{"no such starter", addSource, "", ReasonNoSuchStarter, NewLane{Name: "a", Starter: "nope"}},
		{"no such lane", addSource, "", ReasonNoSuchLane, NewLane{Name: "a", Copy: "nope"}},
		{"a lane only in the base", addSource, baseLanes, ReasonNoSuchLane, NewLane{Name: "a", Copy: "docs"}},
		{"a source with no lanes", addSource, "", ReasonNoSuchLane, NewLane{Name: "a", From: []byte("x: 1\n"), Lane: "tidy"}},
		{"a wrong source lane", addSource, "", ReasonInvalid, NewLane{Name: "a", From: []byte(strings.Replace(addSource, "originate", "nope", 1)), Lane: "tidy"}},
		{"anchors", addSource, "", ReasonUnsupported, NewLane{Name: "a", From: []byte("lanes: {t: &x {kind: originate}}\n"), Lane: "t"}},
		{"flow lanes", "version: 1\nlanes: {a: {kind: originate}}\n", "", ReasonUnsupported, NewLane{Name: "b", Starter: "command"}},
		{"not a mapping", "- a\n", "", ReasonInvalid, NewLane{Name: "b", Starter: "command"}},
		{"two documents", addSource + "---\na: 1\n", "", ReasonUnsupported, NewLane{Name: "b", Starter: "command"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := add(t, c.doc, c.base, c.add)
			_ = refusedFor(t, err, c.reason)
		})
	}
	var other *SourceError
	if _, err := Add([]byte(addSource), nil, NewLane{Name: "a", From: []byte(":\n :["), Lane: "x"}); !errors.As(err, &other) {
		t.Errorf("%v", err)
	}
}

func TestAddCopiesAFlowLane(t *testing.T) {
	doc := "version: 1\nlanes:\n  a: {kind: originate, id: x, intake: [{github.search: q, every: 1m}], run: {command: {argv: [x]}}, when: {converged: open_pr}}   # one line\n"
	e, err := add(t, doc, "", NewLane{Name: "b", Copy: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(e.Doc), doc) || !strings.Contains(string(e.Doc), "  b: {kind: originate, intake") {
		t.Errorf("%s", e.Doc)
	}
}

func TestAddReportsALostComment(t *testing.T) {
	doc := strings.Replace(addSource, "id: team/tidy", "id: team/tidy   # kept by the team", 1)
	e, err := add(t, doc, "", NewLane{Name: "b", Copy: "tidy"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(noticeCodes(e), []string{NoticeCommentLost}) || !strings.Contains(e.Notices[0].Message, "kept by the team") {
		t.Errorf("%+v", e.Notices)
	}
}
