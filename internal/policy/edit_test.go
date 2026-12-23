package policy

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eyelock/ynf"
)

// edit makes the changes, given as JSON, and checks that what comes back is what a fresh show says.
func edit(t *testing.T, doc, base, changes string) (*Edited, error) {
	t.Helper()
	list, err := ParseChanges([]byte(changes))
	if err != nil {
		return nil, err
	}
	var under []byte
	if base != "" {
		under = []byte(base)
	}
	in := []byte(doc)
	e, err := Edit(in, under, list)
	if string(in) != doc {
		t.Fatal("Edit changed its input")
	}
	if err != nil {
		return nil, err
	}
	fresh := mustShow(t, string(e.Doc), base)
	if e.Shown.Fingerprint != fresh.Fingerprint || e.Shown.Complete != fresh.Complete || !reflect.DeepEqual(e.Shown.Problems, fresh.Problems) {
		t.Errorf("not what a fresh show says: %+v", e.Shown)
	}
	for name, l := range e.Shown.Lanes {
		got, _ := json.Marshal(l)
		want, _ := json.Marshal(fresh.Lanes[name])
		if string(got) != string(want) {
			t.Errorf("lane %s\n got %s\nwant %s", name, got, want)
		}
	}
	return e, nil
}

// diff is the lines only in a and only in b, between what they begin and end with alike.
func diff(a, b string) (removed, added []string) {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	p := 0
	for p < len(x) && p < len(y) && x[p] == y[p] {
		p++
	}
	s := 0
	for s < len(x)-p && s < len(y)-p && x[len(x)-1-s] == y[len(y)-1-s] {
		s++
	}
	return x[p : len(x)-s], y[p : len(y)-s]
}

func wantDiff(t *testing.T, doc, changes string, removed, added []string) *Edited {
	t.Helper()
	e, err := edit(t, doc, "", changes)
	if err != nil {
		t.Errorf("%s: %v", changes, err)
		return &Edited{Shown: &Shown{}}
	}
	r, a := diff(doc, string(e.Doc))
	if !slices.Equal(r, removed) && (len(r) > 0 || len(removed) > 0) || !slices.Equal(a, added) && (len(a) > 0 || len(added) > 0) {
		t.Errorf("%s\nremoved %q\nwant    %q\nadded %q\nwant  %q", changes, r, removed, a, added)
	}
	return e
}

func noticeCodes(e *Edited) []string { return codes(e.Notices) }

// refused checks an edit is refused for reason, and returns the problems it was refused with.
func refused(t *testing.T, doc, base, changes, reason string) []Problem {
	t.Helper()
	_, err := edit(t, doc, base, changes)
	var e *EditError
	if !errors.As(err, &e) || e.Reason != reason || e.Error() == "" {
		t.Errorf("%s: %v, want %s", changes, err, reason)
		return nil
	}
	return e.Problems
}

func set(path, value string) string {
	return `{"op":"set","path":"` + path + `","value":` + value + `}`
}
func unset(path string) string { return `{"op":"unset","path":"` + path + `"}` }
func all(c ...string) string   { return "[" + strings.Join(c, ",") + "]" }

func example(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/lanes-example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEditTouchesOnlyTheLinesOfWhatIsChanged(t *testing.T) {
	doc := example(t)
	const l = "/lanes/app-docs/"
	wantDiff(t, doc, all(set(l+"enabled", "true")), []string{"    enabled: false"}, []string{"    enabled: true"})
	// A trailing comment stays.
	wantDiff(t, doc, all(set(l+"run/egress/allow", `["example.com"]`)),
		[]string{"        allow: []   # ynf adds the model's API host; nothing else is reachable"},
		[]string{"        allow: [example.com]   # ynf adds the model's API host; nothing else is reachable"})
	wantDiff(t, doc, all(set(l+"run/ynh/model", `"sonnet"`)), nil, []string{"        model: sonnet"})
	wantDiff(t, doc, all(set(l+"stop/yield_floor", "0.5")), nil, []string{"      yield_floor: 0.5"})
	// A list keeps the style of the one it replaces, and its quotes.
	wantDiff(t, doc, all(set(l+"intake", `[{"github.search":"repo:x is:open","every":"30m"},{"github.search":"z","every":"1h"}]`)),
		[]string{`      - github.search: 'repo:example-org/app is:issue is:open label:"ynf:docs"'`, "        every: 15m"},
		[]string{"      - github.search: 'repo:x is:open'", "        every: 30m", "      - github.search: 'z'", "        every: 1h"})
	// A new label map is written as its neighbours are, aligned with them.
	wantDiff(t, doc, all(set(l+"labels/on_review", `{"add":["a:b"]}`)), nil, []string{`      on_review:   {add: ["a:b"]}`})
	wantDiff(t, doc, all(unset(l+"labels/on_claim/add")),
		[]string{"      on_claim:    { add: ['ynf:working'], remove: ['ynf:docs'] }"}, []string{"      on_claim:    { remove: ['ynf:docs'] }"})
	wantDiff(t, doc, all(unset(l+"labels/on_done")), []string{"      on_done:     { remove: ['ynf:proposed', 'ynf:working', 'ynf:needs-human'] }"}, nil)
	wantDiff(t, doc, all(unset(l+"stop/max_open_proposals")), []string{"    stop:", "      max_open_proposals: 2"}, []string{"    stop: {}"})
	wantDiff(t, doc, all(unset(l+"stop")), []string{"    stop:", "      max_open_proposals: 2"}, nil)
	wantDiff(t, doc, all(set(l+"guards/eligible", `"true && false"`)), nil, []string{"    guards:", "      eligible: true && false"})
	e := wantDiff(t, doc, all(set("/defaults/retention", `"7d"`)), []string{"  retention: 30d"}, []string{"  retention: 7d"})
	if !slices.Equal(noticeCodes(e), []string{NoticeInheritanceChanged}) || e.Notices[0].Path != l+"retention" {
		t.Errorf("%+v", e.Notices)
	}
	wantDiff(t, doc, all(unset("/defaults")), []string{"defaults:", "  executor: docker", "  attempts: 3", "  retention: 30d", ""}, nil)
	// The only lane stays.
	refused(t, doc, "", all(unset("/lanes/app-docs")), ReasonLastLane)
}

const twoLanes = `version: 1
lanes:
  # the first
  one:
    kind: originate
    intake:
      - {github.search: q, every: 1m}   # search
    run:
      command:
        argv: [a]
    when: {converged: open_pr}
    guards:
      eligible: >
        facts.a &&
        facts.b

  # the second
  two:
    kind: originate
    intake:
    - github.search: q
      every: 1m
    run: {command: {argv: [a]}}
    when: {converged: open_pr}
`

func TestEditFoldedTextFlowAndRemovingLanes(t *testing.T) {
	wantDiff(t, twoLanes, all(set("/lanes/one/attempts", "2")), nil, []string{"    attempts: 2"})
	wantDiff(t, twoLanes, all(set("/lanes/one/guards/eligible", `"facts.a || facts.b"`)),
		[]string{"      eligible: >", "        facts.a &&", "        facts.b"}, []string{"      eligible: facts.a || facts.b"})
	wantDiff(t, twoLanes, all(set("/lanes/two/run/command/argv", `["b","c d"]`)),
		[]string{"    run: {command: {argv: [a]}}"}, []string{"    run: {command: {argv: [b, c d]}}"})
	wantDiff(t, twoLanes, all(set("/lanes/two/run/runner", `"command"`)),
		[]string{"    run: {command: {argv: [a]}}"}, []string{"    run: {command: {argv: [a]}, runner: command}"})
	wantDiff(t, twoLanes, all(set("/lanes/two/pr/draft", "false")), nil, []string{"    pr: {draft: false}"})
	wantDiff(t, twoLanes, all(set("/defaults/attempts", "2")), nil, []string{"defaults:", "  attempts: 2", ""})

	e := wantDiff(t, twoLanes, all(unset("/lanes/two")), []string{"  # the second", "  two:", "    kind: originate", "    intake:",
		"    - github.search: q", "      every: 1m", "    run: {command: {argv: [a]}}", "    when: {converged: open_pr}", ""}, nil)
	if !slices.Equal(noticeCodes(e), []string{NoticeCommentLost, NoticeBaseUnknown}) || !strings.Contains(e.Notices[0].Message, "# the second") {
		t.Errorf("%+v", e.Notices)
	}
	if len(e.Shown.Lanes) != 0 {
		t.Errorf("%v", e.Shown.Lanes)
	}
	e, err := edit(t, twoLanes, "", all(unset("/lanes/one")))
	if err != nil || !strings.HasPrefix(string(e.Doc), "version: 1\nlanes:\n  # the second\n  two:\n") {
		t.Fatalf("%v", err)
	}
	// Both changes, or neither.
	refused(t, twoLanes, "", all(unset("/lanes/one"), unset("/lanes/two")), ReasonLastLane)

	// A comment lost with the list that held it is reported.
	e = wantDiff(t, twoLanes, all(set("/lanes/one/intake", `[{"github.search":"r","every":"2m"}]`)),
		[]string{"      - {github.search: q, every: 1m}   # search"}, []string{"      - {github.search: r, every: 2m}"})
	if !slices.Equal(noticeCodes(e), []string{NoticeCommentLost}) || !strings.Contains(e.Notices[0].Message, "# search") {
		t.Errorf("%+v", e.Notices)
	}
}

func TestEditKeepsLineEndingsAndByteOrderMark(t *testing.T) {
	doc := "\ufeff" + strings.ReplaceAll(twoLanes, "\n", "\r\n")
	e, err := edit(t, doc, "", all(set("/lanes/two/enabled", "false")))
	if err != nil || string(e.Doc) != doc+"    enabled: false\r\n" {
		t.Fatalf("%v %q", err, e.Doc)
	}
	refused(t, strings.Replace(doc, "\r\n", "\n", 1), "", all(set("/lanes/two/enabled", "false")), ReasonUnsupported)
}

// Changes that are only right together are made together, and one wrong one saves nothing.
func TestEditAllOrNone(t *testing.T) {
	const l = "/lanes/two/run"
	refused(t, twoLanes, "", all(set(l+"/runner", `"ynh"`)), ReasonInvalid)
	e, err := edit(t, twoLanes, "", all(set(l+"/runner", `"ynh"`), set(l+"/ynh/harness", `"."`), unset(l+"/command")))
	if err != nil || !e.Shown.Complete || !strings.Contains(string(e.Doc), "run: {runner: ynh, ynh: {harness: .}}") {
		t.Fatalf("%v %s", err, e.Doc)
	}
	bad := refused(t, twoLanes, "", all(set("/lanes/one/attempts", "2"), set("/lanes/two/attempts", "99")), ReasonInvalid)
	if len(bad) != 1 || bad[0].Path != "/lanes/two/attempts" || bad[0].Code != CodeOutOfRange {
		t.Errorf("%+v", bad)
	}
	// A complete lane made incomplete.
	refused(t, twoLanes, "", all(unset("/lanes/two/when")), ReasonInvalid)
	refused(t, twoLanes, "", all(set("/lanes/two/future", "1")), ReasonInvalid)
}

func TestEditAnOverrideFileWithAndWithoutItsBase(t *testing.T) {
	doc := "version: 1\nlanes:\n  shared:\n    enabled: false\n"
	// Without the base, what the lane lacks may be there.
	e := wantDiff(t, doc, all(set("/lanes/shared/run/ynh/model", `"sonnet"`)), nil,
		[]string{"    run:", "      ynh:", "        model: sonnet"})
	if !slices.Contains(codes(e.Shown.NotChecked), CodeIncompleteLane) || !slices.Contains(codes(e.Shown.NotChecked), CodeBaseNotGiven) {
		t.Errorf("%+v", e.Shown.NotChecked)
	}
	refused(t, doc, "", all(set("/lanes/shared/attempts", "0.5")), ReasonInvalid)
	refused(t, doc, showBase, all(set("/lanes/shared/run/ynh/model", `"sonnet"`)), ReasonInvalid)
	e, err := edit(t, doc, showBase, all(set("/lanes/shared/attempts", "4")))
	if err != nil || !e.Shown.Complete || e.Shown.Lanes["shared"].Sources["/attempts"] != SourceLane {
		t.Fatalf("%+v %v", e, err)
	}

	// A lane only the base has can be overridden when the base is given.
	empty := "version: 1\nlanes: {}\n"
	refused(t, empty, "", all(set("/lanes/shared/enabled", "false")), ReasonNoSuchLane)
	refused(t, empty, showBase, all(set("/lanes/other/enabled", "false")), ReasonNoSuchLane)
	refused(t, empty, showBase, all(unset("/lanes/shared")), ReasonNoSuchLane)
	e, err = edit(t, empty, showBase, all(set("/lanes/shared/enabled", "false")))
	if err != nil || string(e.Doc) != "version: 1\nlanes:\n  shared:\n    enabled: false\n" {
		t.Fatalf("%v %+v", err, e)
	}

	// Removing an override brings the base's lane back.
	over := doc + "  other: {kind: originate, intake: [{github.search: q, every: 1m}], run: {command: {argv: [a]}}, when: {converged: open_pr}}\n"
	e, err = edit(t, over, showBase, all(unset("/lanes/shared")))
	if err != nil || !slices.Equal(noticeCodes(e), []string{NoticeBaseLaneReturns}) || !strings.HasSuffix(e.Notices[0].Message, "switched on") {
		t.Fatalf("%v %+v", err, e)
	}
	e, err = edit(t, over, "", all(unset("/lanes/shared")))
	if err != nil || !slices.Equal(noticeCodes(e), []string{NoticeBaseUnknown}) {
		t.Fatalf("%v %+v", err, e)
	}
}

func TestEditSaysWhatIsInherited(t *testing.T) {
	doc := "version: 1\ndefaults:\n  stop: {max_open_proposals: 3}\nlanes:\n  a: {kind: originate, intake: [{github.search: q, every: 1m}], run: {command: {argv: [a]}}, when: {converged: open_pr}}\n"
	// stop is inherited whole: setting one key of it drops the others.
	e, err := edit(t, doc, "", all(set("/lanes/a/stop/yield_floor", "0.5")))
	if err != nil || !slices.Equal(noticeCodes(e), []string{NoticeInheritanceLost}) || e.Notices[0].Path != "/lanes/a/stop/max_open_proposals" {
		t.Fatalf("%v %+v", err, e)
	}
	e, err = edit(t, string(e.Doc), "", all(unset("/lanes/a/stop")))
	if err != nil || !slices.Equal(noticeCodes(e), []string{NoticeInheritanceGained}) {
		t.Fatalf("%v %+v", err, e)
	}
	// Unsetting is not setting an empty list.
	doc = "version: 1\ndefaults:\n  pr: {allowed_paths: [x]}\nlanes:\n  a:\n    kind: originate\n    intake: [{github.search: q, every: 1m}]\n    run: {command: {argv: [a]}}\n    when: {converged: open_pr}\n    pr:\n      allowed_paths: [y]\n"
	e, err = edit(t, doc, "", all(set("/lanes/a/pr/allowed_paths", "[]")))
	if err != nil || e.Shown.Lanes["a"].Sources["/pr/allowed_paths"] != SourceLane || len(e.Notices) != 0 {
		t.Fatalf("%v %+v", err, e.Notices)
	}
	e, err = edit(t, doc, "", all(unset("/lanes/a/pr/allowed_paths")))
	if err != nil || e.Shown.Lanes["a"].Sources["/pr/allowed_paths"] != SourceDefaults {
		t.Fatalf("%v %+v", err, e)
	}
	// Nothing to unset: nothing changes.
	e, err = edit(t, doc, "", all(unset("/lanes/a/attempts"), unset("/lanes/a/labels/on_done")))
	if err != nil || e.Changed || !slices.Equal(noticeCodes(e), []string{NoticeNothingToUnset, NoticeNothingToUnset}) {
		t.Fatalf("%v %+v", err, e)
	}
}

// A guard is compiled as a decision compiles it: a bad one is a problem, and is not brought in.
func TestABadGuard(t *testing.T) {
	const at = "/lanes/two/guards/eligible"
	for _, expr := range []string{"facts.ticket.(", "1 + 1", "nothing"} {
		bad := refused(t, twoLanes, "", all(set(at, strconv.Quote(expr))), ReasonInvalid)
		if len(bad) != 1 || bad[0].Code != CodeBadGuard || bad[0].Path != at || bad[0].Message == "" {
			t.Errorf("%s: %+v", expr, bad)
		}
		doc := twoLanes + "    guards: {eligible: " + strconv.Quote(expr) + "}\n"
		if _, err := Load([]byte(doc)); err == nil || !strings.Contains(err.Error(), "lane two: guards.eligible") {
			t.Errorf("%s: load: %v", expr, err)
		}
		s, err := Show([]byte(doc), nil)
		if err != nil || s.Complete || len(s.Problems) != 1 || s.Problems[0].Path != at {
			t.Errorf("%s: show: %v %+v", expr, err, s)
		}
		// A file that holds one can still be edited, but not to another bad one.
		if _, err := edit(t, doc, "", all(set("/lanes/one/attempts", "2"))); err != nil {
			t.Errorf("%s: %v", expr, err)
		}
		refused(t, doc, "", all(set(at, `"also bad ("`)), ReasonInvalid)
		if e, err := edit(t, doc, "", all(set(at, `"true"`))); err != nil || !e.Shown.Complete {
			t.Errorf("%s: mend: %v", expr, err)
		}
	}
}

// A file that already has a mistake can be edited when the edit adds no new one.
func TestEditABrokenFile(t *testing.T) {
	doc := strings.Replace(twoLanes, "  two:\n    kind: originate\n", "  two:\n    kind: wrong\n    colour: red\n", 1)
	e, err := edit(t, doc, "", all(set("/lanes/one/attempts", "2")))
	if err != nil || e.Shown.Complete || len(e.Shown.Problems) != 2 {
		t.Fatalf("%v %+v", err, e)
	}
	refused(t, doc, "", all(set("/lanes/one/attempts", "99")), ReasonInvalid)
	refused(t, doc, "", all(set("/lanes/two/kind", `"also wrong"`)), ReasonInvalid)
	e, err = edit(t, doc, "", all(set("/lanes/two/kind", `"adopt"`), unset("/lanes/two/colour")))
	if err != nil || !e.Shown.Complete {
		t.Fatalf("%v %+v", err, e)
	}
}

func TestEditRefuses(t *testing.T) {
	one := "  one: {kind: originate, intake: [{github.search: q, every: 1m}], run: {command: {argv: [a]}}, when: {converged: open_pr}}\n"
	head := "version: 1\nlanes:\n" + one
	for doc, change := range map[string]string{
		head + "  two: &x {kind: originate}\n":                   set("/lanes/two/kind", `"adopt"`),
		head + "  x: &x {enabled: false}\n  two: *x\n":           set("/lanes/two/enabled", "true"),
		head + "  x: &x {enabled: false}\n  two: {<<: *x}\n":     set("/lanes/two/enabled", "true"),
		head + "  one: {}\n":                                     set("/lanes/one/attempts", "2"),
		head + "---\nversion: 1\n":                               set("/lanes/one/attempts", "2"),
		"version: 1\ndefaults: &d {attempts: 2}\nlanes:\n" + one: set("/defaults/attempts", "3"),
		"version: 1\nlanes: 3\n":                                 set("/lanes/one/attempts", "3"),
	} {
		refused(t, doc, "", all(change), ReasonUnsupported)
	}
	refused(t, "[1]", "", all(set("/defaults/attempts", "1")), ReasonInvalid)
	refused(t, "a: [", "", all(set("/defaults/attempts", "1")), ReasonNotYAML)
	var y *YAMLError
	if _, err := edit(t, head, "a: [", all(set("/defaults/attempts", "1"))); !errors.As(err, &y) || !y.Base {
		t.Error(err)
	}
	refused(t, head, "", all(set("/lanes/nope/attempts", "1")), ReasonNoSuchLane)
	for _, changes := range []string{
		"", "{}", "[]", "[] []", `[{"op":"set","path":"/defaults/attempts","value":1,"x":1}]`,
		`[{"op":"set","path":"/defaults/attempts"}]`, `[{"op":"unset","path":"/defaults/attempts","value":1}]`,
		`[{"op":"add","path":"/defaults/attempts"}]`, all(set("/version", "1")), all(set("/lanes", "{}")),
		all(set("defaults", "{}")), all(set("/lanes//x", "1")),
		// A list is replaced whole.
		all(set("/lanes/one/intake/0/every", `"1h"`)), all(unset("/lanes/one/kind/x")),
	} {
		refused(t, head, "", changes, ReasonBadChange)
	}
	for _, v := range []string{"a: [", "&a x", "*a"} {
		if _, err := ParseValue(v); err == nil {
			t.Errorf("%q", v)
		}
	}
}

// Values are decoded as JSON: YAML refuses \/ and surrogate pairs, and each type is kept.
func TestParseChangesDecodesValuesAsJSON(t *testing.T) {
	for in, want := range map[string]any{
		`"a\/b == \"x\""`:                `a/b == "x"`,
		`"\ud83d\ude00"`:                 "😀",
		`"2"`:                            "2",
		`2`:                              2,
		`1.5`:                            1.5,
		`1e3`:                            1000.0,
		`true`:                           true,
		`"true"`:                         "true",
		`null`:                           nil,
		`[]`:                             []any{},
		`{}`:                             map[string]any{},
		`{"z":["a\/b",1,{}],	"a":false}`: map[string]any{"z": []any{"a/b", 1, map[string]any{}}, "a": false},
	} {
		list, err := ParseChanges([]byte(`[{"op":"set","path":"/defaults/x","value":` + in + `}]`))
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		var got any
		if err := list[0].Value.Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %#v %v, want %#v", in, got, err, want)
		}
	}
}

func TestComments(t *testing.T) {
	got := comments([]byte("# head\na: 'x # no'  # one\nb: [ # two\n  \"# no\", y#no\n]\nc: | # three\n  # text\nd: it's # four\n"))
	want := []string{"# head", "# one", "# two", "# three", "# four"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// A key with nothing, or null, after it can be given something.
func TestEditWhereNothingIsWritten(t *testing.T) {
	doc := "version: 1\nlanes:\n  a:\n    kind: originate\n    intake: [{github.search: q, every: 1m}]\n    run: {command: {argv: [a]}}\n    when: {converged: open_pr}\n    stop:   # none yet\n    pr: null\n    labels: ~\n"
	wantDiff(t, doc, all(set("/lanes/a/stop/yield_floor", "0.5")), nil, []string{"      yield_floor: 0.5"})
	wantDiff(t, doc, all(set("/lanes/a/pr/draft", "false")), []string{"    pr: null"}, []string{"    pr:", "      draft: false"})
	wantDiff(t, doc, all(set("/lanes/a/labels", "{}")), []string{"    labels: ~"}, []string{"    labels: {}"})
	wantDiff(t, doc, all(unset("/lanes/a/stop")), []string{"    stop:   # none yet"}, nil)
	// Strings that would read as something else are quoted.
	e, err := edit(t, doc, "", all(set("/lanes/a/guards/eligible", `"true"`), set("/lanes/a/stop", `{"review_time_ceiling":"5m"}`)))
	if err != nil || !strings.Contains(string(e.Doc), `eligible: "true"`) {
		t.Fatalf("%v %s", err, e.Doc)
	}
}

func TestDottedPath(t *testing.T) {
	lane := []string{"lanes", "a"}
	for in, want := range map[string]string{
		"attempts": "/lanes/a/attempts", "run.ynh.vendor": "/lanes/a/run/ynh/vendor", "intake": "/lanes/a/intake",
		"when.outcome.stuck": "/lanes/a/when/outcome.stuck", "when.outcome.stuck.then": "/lanes/a/when/outcome.stuck/then",
		"when.converged.resume_with": "/lanes/a/when/converged/resume_with", "labels.on_claim.add": "/lanes/a/labels/on_claim/add",
		"run.ynh.sensor_scope.go.test": "/lanes/a/run/ynh/sensor_scope/go.test", "pr": "/lanes/a/pr",
		"run.ynh.vendors.codex": "/lanes/a/run/ynh/vendors/codex", "run.ynh.vendors.codex.env": "/lanes/a/run/ynh/vendors/codex/env",
	} {
		if got, err := DottedPath(lane, in); err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	if got, err := DottedPath([]string{"defaults"}, "stop.min_sample"); err != nil || got != "/defaults/stop/min_sample" {
		t.Errorf("%q %v", got, err)
	}
	for _, in := range []string{"", "atempts", "run.nope", "intake.every.x", "when.outcome", "kind.x", "run.ynh.vendors.codex.nope"} {
		if got, err := DottedPath(lane, in); err == nil {
			t.Errorf("%s: %q", in, got)
		}
	}
	if _, err := DottedPath([]string{"defaults"}, "kind"); err == nil {
		t.Error("kind is not a default")
	}
}

func TestEditAVendorsEnvByDottedPath(t *testing.T) {
	doc := "version: 1\nlanes:\n  docs: {kind: originate, intake: [{github.search: q, every: 1m}], run: {ynh: {harness: '.', vendor: claude, vendors: {claude: {env: [A]}}}}, when: {converged: open_pr}}\n"
	at := func(dotted string) string {
		p, err := DottedPath([]string{"lanes", "docs"}, dotted)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, change := range []string{
		set(at("run.ynh.vendors.codex.env"), `["O"]`),
		set(at("run.ynh.vendors.claude.env"), `["Z"]`),
		unset(at("run.ynh.vendors.claude.env")),
	} {
		e, err := edit(t, doc, "", all(change))
		if err != nil || !e.Changed || len(e.Notices) != 0 {
			t.Errorf("%s: %+v %v", change, e, err)
		}
	}
}

// The validator visits mappings in no fixed order, so this is tried many times over.
func TestEditAFileWithABadName(t *testing.T) {
	lane := "{kind: originate, intake: [{github.search: q, every: 1m}], run: {ynh: {harness: '.', vendor: claude, vendors: {claude: {}, copilot: {}}}}, when: {converged: open_pr}}\n"
	doc := "version: 1\nlanes:\n  docs: " + lane + "  tidy: " + lane + "  Bad: " + lane
	want := []string{
		"/lanes/Bad", "/lanes/Bad/run/ynh/vendors/copilot",
		"/lanes/docs/run/ynh/vendors/copilot", "/lanes/tidy/run/ynh/vendors/copilot",
	}
	for range 100 {
		var got []string
		for _, p := range mustShow(t, doc, "").Problems {
			if p.Code == CodeBadName {
				got = append(got, p.Path)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		if _, err := edit(t, doc, "", all(set("/lanes/docs/attempts", "4"))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBadNameSites(t *testing.T) {
	for _, schema := range [][]byte{ynf.LanesSchema, ynf.FactorySchema, ynf.ConfigSchema} {
		var v any
		if err := json.Unmarshal(schema, &v); err != nil {
			t.Fatal(err)
		}
		var walk func(v any, at string)
		walk = func(v any, at string) {
			switch v := v.(type) {
			case map[string]any:
				for k, sub := range v {
					here := at + "/" + k
					if k == "propertyNames" {
						known := false
						for end := range nameSites {
							known = known || strings.HasSuffix("#"+here, end)
						}
						if !known {
							t.Errorf("#%s is not in nameSites", here)
						}
					}
					walk(sub, here)
				}
			case []any:
				for _, sub := range v {
					walk(sub, at)
				}
			}
		}
		walk(v, "")
	}
}

func TestEditVendorsOfAnOverrideWithoutItsBase(t *testing.T) {
	doc := "version: 1\nlanes:\n  shared:\n    enabled: false\n"
	for _, changes := range []string{
		all(set("/lanes/shared/run/ynh/vendors", `{"codex": {"env": ["O"]}}`)),
		all(set("/lanes/shared/run/ynh/vendors", `{"codex": {}}`), set("/lanes/shared/run/ynh/vendor", `"claude"`)),
	} {
		e, err := edit(t, doc, "", changes)
		if err != nil || !slices.Contains(codes(e.Shown.NotChecked), CodeIncompleteLane) {
			t.Errorf("%s: %+v %v", changes, e, err)
		}
		// With the base, which names no vendor and lists none, both are checked.
		refused(t, doc, showBase, changes, ReasonInvalid)
	}
	// A complete lane is not left without a vendor, or with one it does not list.
	full := "version: 1\nlanes:\n  docs: {kind: originate, intake: [{github.search: q, every: 1m}], run: {ynh: {harness: '.'}}, when: {converged: open_pr}}\n"
	refused(t, full, "", all(set("/lanes/docs/run/ynh/vendors", `{"codex": {}}`)), ReasonInvalid)
	refused(t, full, "", all(set("/lanes/docs/run/ynh/vendors", `{"codex": {}}`), set("/lanes/docs/run/ynh/vendor", `"claude"`)), ReasonInvalid)
}
