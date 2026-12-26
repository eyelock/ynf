package engine

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCommitSubject(t *testing.T) {
	conv := []string{"feat: a", "fix(x): b", "tidy up"}
	plain := []string{"engine: a", "Tidy up", "fix: one of three"}
	long := "Report the refused hosts in the run record, and say which lane asked for each of them"
	for name, c := range map[string]struct {
		title, task string
		subjects    []string
		want        string
	}{
		"the run's title":                {"Format the package", "Issue 1", plain, "Format the package"},
		"its own type is kept":           {"fix(fmt): format it", "Issue 1", conv, "fix(fmt): format it"},
		"a type is added":                {"Format the package", "Issue 1", conv, "chore: Format the package"},
		"multi-line":                     {"\n\n# Format it\n\nCo-Authored-By: x", "Issue 1", plain, "Format it"},
		"empty falls back":               {"", "Issue 1", plain, "Issue 1"},
		"a placeholder falls back":       {"…", "Issue 1", conv, "chore(l): Issue 1"},
		"nothing at all":                 {"", "  ", plain, "changes from lane l"},
		"over-long ends on a word":       {"", long, plain, "Report the refused hosts in the run record, and say which lane asked for"},
		"over-long with a prefix":        {long, "", conv, "chore: Report the refused hosts in the run record, and say which lane"},
		"a closing keyword":              {"fix: #12 crash", "", conv, "fix: see #12 crash"},
		"a closing keyword from a task":  {"", "Resolves o/r#3 at last", plain, "Resolves see o/r#3 at last"},
		"a mention":                      {"Thank @org/team", "", plain, "Thank @\u200borg/team"},
		"a marker":                       {"a <!-- ynf:item=x -->", "", plain, "a < !-- ynf:item=x -->"},
		"hidden characters are dropped":  {"Clo\u200bses #4\u202e", "", plain, "Closes see #4"},
		"one word longer than the bound": {strings.Repeat("é", 100), "", plain, strings.Repeat("é", 72)},
	} {
		if got := commitSubject("l", c.title, c.task, c.subjects); got != c.want {
			t.Errorf("%s: got %q want %q", name, got, c.want)
		} else if utf8.RuneCountInString(strings.ReplaceAll(got, "\u200b", "")) > maxSubject {
			t.Errorf("%s: %d runes", name, utf8.RuneCountInString(got))
		}
	}
}

func TestCommitSubjectWithALongLaneName(t *testing.T) {
	if got := commitSubject(strings.Repeat("l", 80), "", "Issue 1", []string{"feat: a"}); got != "chore: Issue 1" {
		t.Fatal(got)
	}
}

func TestCleanDescription(t *testing.T) {
	for in, want := range map[string]string{
		"":                                     "",
		" … \n":                                "",
		"Fixes: #1":                            "Fixes: see #1",
		"**closed** [#2](u)":                   "**closed** [see #2](u)",
		"resolve\nGH-3":                        "resolve\nsee GH-3",
		"close https://github.com/o/r/3":       "close see https://github.com/o/r/3",
		"it fixes the parser, see #5":          "it fixes the parser, see #5",
		"a <details> b < c, &#64;x":            "a < details> b < c, & #64;x",
		"<<!---- x":                            "<< !---- x",
		"mail a@b.c":                           "mail a@\u200bb.c",
		"```go\nx := 1":                        "```go\nx := 1\n```",
		"````\n```\n````\nand ~~~ inline":      "````\n```\n````\nand ~~~ inline",
		"```go test``` now passes.":            "```go test``` now passes.",
		"~~~ a`b\nx":                           "~~~ a`b\nx\n~~~",
		"1. step\n\n   ```\n   code":           "1. step\n\n```\n   code\n```",
		"```\nx\n```\u00a0\ny":                 "```\nx\n```\u00a0\ny\n```",
		"fixes [this](https://x/o/r/issues/3)": "fixes [see this](https://x/o/r/issues/3)",
		"Closes: [the [old] bug][1]":           "Closes: [see the [old] bug][1]",
		"fix the [docs](u)":                    "fix the [docs](u)",
		"[fix typo in docs](u)":                "[fix typo in docs](u)",
		"[how to resolve conflicts](u)":        "[how to resolve conflicts](u)",
		"[parser fix](u)":                      "[parser fix](u)",
		"fixes [the docs](https://x/guide)":    "fixes [the docs](https://x/guide)",
		"[fix a, closes #1](u)":                "[fix a, closes see #1](u)",
		"- ```bash\n  ls\n  ```\n\ntext":       "- ```bash\n  ls\n  ```\n\ntext",
		"1. a\n2. ~~~\n\n   x\n   ~~~\ntext":   "1. a\n2. ~~~\n\n   x\n   ~~~\ntext",
		"10. ```\n    x\n    ```\ntext":        "10. ```\n    x\n    ```\ntext",
		"- ```\n  x\n\ntext":                   "- ```\n  x\n\ntext",
		"text\n2. ```\n   ```\nmore":           "text\n2. ```\n```\nmore\n```",
	} {
		if got := cleanDescription(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	long := cleanDescription(strings.Repeat("word ", 2000))
	if n := utf8.RuneCountInString(long); n > maxDescription+2 || !strings.HasSuffix(long, "word …") {
		t.Errorf("%d runes, ends %q", n, long[len(long)-10:])
	}
}

func TestTheTaskAsksForTheTitleAndQuotesRecentSubjects(t *testing.T) {
	got := askForText([]string{"feat: a"})
	for _, want := range []string{"<pr-title>", "<pr-description>", "> feat: a\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("task lacks %q:\n%s", want, got)
		}
	}
}
