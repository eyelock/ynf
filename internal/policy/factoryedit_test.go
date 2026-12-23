package policy

import (
	"errors"
	"strings"
	"testing"
)

const factoryText = `# the factory
version: 1

# enrolled
repos:
  - o/a   # first
  - "o/b"

trackers:
  jira:
    provider: mcp
    site: https://jira.example.com   # the tracker
    server: {url: "https://mcp.example.com"}
    get: {tool: get}
    comment: {tool: comment}
    label: {tool: label}
    fields: {title: result.title, labels: result.labels, status: result.status}
`

func factoryChange(t *testing.T, op, path, value string) Change {
	t.Helper()
	c := Change{Op: op, Path: path}
	if op == OpSet {
		v, err := ParseValue(value)
		if err != nil {
			t.Fatal(err)
		}
		c.Value = v
	}
	return c
}

func TestEditFactoryChangesOnlyTheLinesItTouches(t *testing.T) {
	for _, c := range []struct {
		name, op, path, value string
		old, new              string
	}{
		{"add a repo", OpSet, "/repos", `["o/a", "o/b", "o/c"]`,
			"  - o/a   # first\n  - \"o/b\"\n", "  - o/a\n  - \"o/b\"\n  - \"o/c\"\n"},
		{"a tracker setting", OpSet, "/trackers/jira/site", "https://other.example.com",
			"site: https://jira.example.com   #", "site: https://other.example.com   #"},
		{"a title", OpSet, "/title", "Payments",
			"result.status}\n", "result.status}\ntitle: Payments\n"},
		{"a description", OpSet, "/description", `"a: b"`,
			"result.status}\n", "result.status}\ndescription: \"a: b\"\n"},
	} {
		for _, ends := range []string{"\n", "\r\n"} {
			crlf := func(s string) string { return strings.ReplaceAll(s, "\n", ends) }
			e, err := EditFactory([]byte(crlf(factoryText)), []Change{factoryChange(t, c.op, c.path, c.value)})
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if want := crlf(strings.Replace(factoryText, c.old, c.new, 1)); string(e.Doc) != want {
				t.Errorf("%s:\n%q\nwant\n%q", c.name, e.Doc, want)
			}
			if !e.Shown.Complete || !e.Changed {
				t.Errorf("%s: %+v", c.name, e.Shown.Problems)
			}
			if lost := c.name == "add a repo"; lost != (len(e.Notices) == 1 && e.Notices[0].Code == NoticeCommentLost) {
				t.Errorf("%s: %+v", c.name, e.Notices)
			}
		}
	}
}

func TestEditFactoryUnsetsATitle(t *testing.T) {
	doc := "version: 1\ntitle: T\nrepos: [o/a]\n"
	e, err := EditFactory([]byte(doc), []Change{factoryChange(t, OpUnset, "/title", ""), factoryChange(t, OpUnset, "/description", "")})
	if err != nil {
		t.Fatal(err)
	}
	if string(e.Doc) != "version: 1\nrepos: [o/a]\n" || len(e.Notices) != 1 || e.Notices[0].Code != NoticeNothingToUnset {
		t.Errorf("%q %+v", e.Doc, e.Notices)
	}
}

func TestEditFactoryRefuses(t *testing.T) {
	for _, c := range []struct{ name, doc, op, path, value, reason string }{
		{"no repositories", factoryText, OpSet, "/repos", "[]", ReasonInvalid},
		{"repos unset", factoryText, OpUnset, "/repos", "", ReasonInvalid},
		{"a bad repository", factoryText, OpSet, "/repos", "[nope]", ReasonInvalid},
		{"an unknown key", factoryText, OpSet, "/lanes", "x", ReasonInvalid},
		{"a title that is no text", factoryText, OpSet, "/title", "[x]", ReasonInvalid},
		{"one entry of a list", factoryText, OpSet, "/repos/0", "o/z", ReasonBadChange},
		{"the root", factoryText, OpSet, "/", "x", ReasonBadChange},
		{"anchors", "version: 1\nrepos: &r [o/a]\n", OpSet, "/repos", "[o/b]", ReasonUnsupported},
		{"two documents", "version: 1\nrepos: [o/a]\n---\na: 1\n", OpSet, "/title", "x", ReasonUnsupported},
		{"not a mapping", "- a\n", OpSet, "/title", "x", ReasonInvalid},
		{"not YAML", "a: [\n", OpSet, "/title", "x", ReasonNotYAML},
	} {
		_, err := EditFactory([]byte(c.doc), []Change{factoryChange(t, c.op, c.path, c.value)})
		var e *EditError
		if !errors.As(err, &e) || e.Reason != c.reason {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestEditFactoryOfABrokenFile(t *testing.T) {
	broken := []byte("version: 2\nrepos: [o/a]\n")
	e, err := EditFactory(broken, []Change{factoryChange(t, OpSet, "/title", "x")})
	if err != nil || e.Shown.Complete || len(e.Shown.Problems) != 1 {
		t.Fatal(err, e)
	}
	if e, err = EditFactory(broken, []Change{factoryChange(t, OpSet, "/version", "1")}); err != nil || !e.Shown.Complete {
		t.Fatal(err, e)
	}
}

func TestNewFactory(t *testing.T) {
	e, err := NewFactory([]string{"o/a", "github.example.com/o/b"}, "Payments: core", "Two\nlines")
	if err != nil {
		t.Fatal(err)
	}
	f, err := LoadFactory(e.Doc)
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Payments: core" || f.Description != "Two\nlines" || len(f.Repos) != 2 {
		t.Errorf("%+v\n%s", f, e.Doc)
	}
	for _, repos := range [][]string{nil, {"nope"}, {"o/a", "o/a"}} {
		if _, err := NewFactory(repos, "", ""); err == nil {
			t.Errorf("%q taken", repos)
		}
	}
}
