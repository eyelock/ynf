package policy

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const showFile = `version: 1
defaults:
  attempts: 5
  stop: {max_open_proposals: 3}
  egress: {allow: [example.com]}
lanes:
  tidy:
    kind: originate
    intake:
      - {github.search: "label:tidy", every: 5m, colour: red}
    run: {ynh: {harness: "."}}
    when: {converged: open_pr}
    pr: {allowed_paths: []}
    future_key: {nested: true}
`

const showBase = `version: 1
defaults:
  attempts: 2
  retention: 7d
  pr: {protected_paths: ["a/**"]}
lanes:
  shared:
    kind: originate
    intake: [{github.search: "label:shared", every: 1h}]
    run: {command: {argv: ["true"]}}
    when: {converged: open_pr}
`

const override = `version: 1
lanes:
  shared:
    enabled: false
`

func mustShow(t *testing.T, doc, base string) *Shown {
	t.Helper()
	var b []byte
	if base != "" {
		b = []byte(base)
	}
	s, err := Show([]byte(doc), b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// everyLeafHasASource fails when a value in effective has no source, or a source names no value.
func everyLeafHasASource(t *testing.T, l *ShownLane) {
	t.Helper()
	var leaves []string
	walk(l.Effective, nil, func(k []string) { leaves = append(leaves, Pointer(k...)) })
	for _, p := range leaves {
		if l.Sources[p] == "" {
			t.Errorf("effective %s has no source", p)
		}
	}
	for p := range l.Sources {
		if !slices.Contains(leaves, p) {
			t.Errorf("source %s names no effective value", p)
		}
	}
}

func TestShowSaysWhereEachValueComesFrom(t *testing.T) {
	s := mustShow(t, showFile, "")
	l := s.Lanes["tidy"]
	everyLeafHasASource(t, l)
	for p, want := range map[string]string{
		"/kind": SourceLane, "/intake": SourceLane, "/pr/allowed_paths": SourceLane, "/future_key/nested": SourceLane,
		"/attempts": SourceDefaults, "/stop/max_open_proposals": SourceDefaults, "/run/egress/allow": SourceDefaults,
		"/enabled": SourceBuiltin, "/retention": SourceBuiltin, "/no_ci_after": SourceBuiltin, "/pr/draft": SourceBuiltin,
		"/run/executor": SourceBuiltin, "/stop/min_sample": SourceBuiltin,
	} {
		if got := l.Sources[p]; got != want {
			t.Errorf("%s: source %q, want %q", p, got, want)
		}
	}
	// Unknown keys, and unknown intake settings, are shown as set, and named as problems.
	set, _ := json.Marshal(l.Set)
	for _, want := range []string{`"future_key":{"nested":true}`, `"colour":"red"`} {
		if !strings.Contains(string(set), want) {
			t.Errorf("set lost %s: %s", want, set)
		}
	}
	// An inherited value is never listed as set.
	for _, inherited := range []string{"attempts", "stop", "egress", "enabled", "retention"} {
		if strings.Contains(string(set), `"`+inherited+`"`) {
			t.Errorf("set lists the inherited %s: %s", inherited, set)
		}
	}
	if s.Complete || len(s.Problems) == 0 {
		t.Errorf("unknown keys are problems: %+v", s.Problems)
	}
	if !slices.Contains(l.Notes, NoVendorNote) || l.Sources["/run/ynh/vendor"] != "" {
		t.Errorf("a lane with no vendor: %v", l.Notes)
	}
	if !strings.Contains(NoVendorNote, "ynf sets none and leaves the choice to ynh") || !strings.Contains(NoVendorNote, "assumes claude") {
		t.Error(NoVendorNote)
	}
	if s.Fingerprint != Fingerprint([]byte(showFile)) || !strings.HasPrefix(s.Fingerprint, "sha256:") {
		t.Error(s.Fingerprint)
	}
}

func TestShowAnOverrideFileWithAndWithoutItsBase(t *testing.T) {
	alone := mustShow(t, override, "")
	if alone.Complete {
		t.Error("an override alone is incomplete")
	}
	paths := []string{}
	for _, p := range alone.Problems {
		paths = append(paths, p.Path)
	}
	for _, want := range []string{"/lanes/shared/intake", "/lanes/shared/kind", "/lanes/shared/run", "/lanes/shared/when"} {
		if !slices.Contains(paths, want) {
			t.Errorf("no problem at %s: %v", want, paths)
		}
	}
	everyLeafHasASource(t, alone.Lanes["shared"])
	if len(alone.NotChecked) == 0 || !strings.Contains(alone.NotChecked[0].Message, "--base") {
		t.Error(alone.NotChecked)
	}

	over := mustShow(t, override, showBase)
	if !over.Complete {
		t.Fatalf("complete over its base: %+v", over.Problems)
	}
	l := over.Lanes["shared"]
	everyLeafHasASource(t, l)
	for p, want := range map[string]string{
		"/enabled": SourceLane, "/kind": SourceConfigLane, "/attempts": SourceConfigDefaults,
		"/retention": SourceConfigDefaults, "/pr/protected_paths": SourceConfigDefaults,
	} {
		if got := l.Sources[p]; got != want {
			t.Errorf("%s: source %q, want %q", p, got, want)
		}
	}
	if set, _ := json.Marshal(l.Set); string(set) != `{"enabled":false}` {
		t.Errorf("set is what the file says: %s", set)
	}
	if !l.InFile || !l.InBase || l.Effective["enabled"] != false {
		t.Errorf("%+v", l)
	}
	// A lane only the base declares is shown, with nothing set.
	only := mustShow(t, "version: 1\nlanes: {}\n", showBase).Lanes["shared"]
	if set, _ := json.Marshal(only.Set); only.InFile || string(set) != `{}` || only.Sources["/kind"] != SourceConfigLane {
		t.Errorf("%+v", only)
	}
}

// A configuration lane beats the file's own defaults, as the engine merges before it applies them.
func TestShowConfigLaneBeatsTheFilesDefaults(t *testing.T) {
	s := mustShow(t, "version: 1\ndefaults: {attempts: 9}\nlanes: {shared: {enabled: false}}\n",
		strings.Replace(showBase, "    kind: originate\n", "    kind: originate\n    attempts: 4\n", 1))
	l := s.Lanes["shared"]
	if l.Effective["attempts"] != 4 || l.Sources["/attempts"] != SourceConfigLane {
		t.Errorf("%v %s", l.Effective["attempts"], l.Sources["/attempts"])
	}
}

func TestShowABrokenFile(t *testing.T) {
	for _, doc := range []string{
		"", "[1]", "version: 1\nlanes: 3\n", "version: 1\nlanes: {x: null, y: 4}\n",
		"version: 1\ndefaults: 3\nlanes: {x: {run: 7, stop: 2, pr: [], labels: 1}}\n",
		"version: 1\ndefaults: {stop: {}, egress: {}}\nlanes: {a: {}, b: {stop: {yield_floor: 0}}}\n",
		"version: 1\nlanes:\n  x: {kind: originate, run: {ynh: {harness: 'github.com/o/r@a b'}}, intake: [{github.search: q, every: 1m}], when: {converged: open_pr}}\n",
		"version: 1\nlanes: {x: {1: .nan}}\n",
	} {
		s := mustShow(t, doc, "")
		if s.Complete || len(s.Problems) == 0 {
			t.Errorf("%q: no problem", doc)
		}
		if _, err := json.Marshal(s); err != nil {
			t.Errorf("%q: %v", doc, err)
		}
		for _, l := range s.Lanes {
			everyLeafHasASource(t, l)
		}
	}
	var y *YAMLError
	if _, err := Show([]byte("a: ["), nil); !errors.As(err, &y) || y.Base {
		t.Errorf("%v", err)
	}
	if _, err := Show([]byte(override), []byte("a: [")); !errors.As(err, &y) || !y.Base {
		t.Errorf("%v", err)
	}
	if s := mustShow(t, override, "[1]"); s.Complete {
		t.Error("a base that is not a mapping")
	}
}

func TestProblemsNameTheSetting(t *testing.T) {
	for doc, want := range map[string]Problem{
		"{converged: {retry: 2}}":                  {"/lanes/x/when/converged/then", "required, and missing"},
		"{converged: open_prr}":                    {"/lanes/x/when/converged", "value must be one of"},
		"{converged: open_pr, a~b/c: escalate}":    {"/lanes/x/when/a~0b~1c", "not a known setting"},
		"{converged: open_pr, no_ci: {retry: 1}}":  {"/lanes/x/when/no_ci/then", "required"},
		"{converged: open_pr, ci_failed: [retry]}": {"/lanes/x/when/ci_failed", "value must be one of"},
	} {
		s := mustShow(t, "version: 1\nlanes:\n  x: {kind: originate, intake: [{github.search: q, every: 1m}], run: {command: {argv: [a]}}, when: "+doc+"}\n", "")
		if !slices.ContainsFunc(s.Problems, func(p Problem) bool { return p.Path == want.Path && strings.HasPrefix(p.Message, want.Message) }) {
			t.Errorf("%s: %+v", doc, s.Problems)
		}
	}
	s := mustShow(t, "version: 1\nlanes: {x: {kind: originate, intake: [{}], run: {}, when: {converged: open_pr}}}\n", "")
	got, _ := json.Marshal(s.Problems)
	for _, want := range []string{`needs one of: \"ynh\"; \"command\"`, `\"github.search\" and \"every\"`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}

// Show works out inheritance on the file's own mappings, so as to keep keys the types do not
// have; this holds it to what Load gives the engine, over many mixes of files.
func TestShowAgreesWithLoad(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	pick := func(out map[string]any, key string, values ...string) {
		if r.IntN(3) != 0 {
			return
		}
		var v any
		if err := yaml.Unmarshal([]byte(values[r.IntN(len(values))]), &v); err != nil {
			t.Fatal(err)
		}
		out[key] = v
	}
	block := func() map[string]any {
		m := map[string]any{}
		pick(m, "executor", "process", "ecs")
		pick(m, "attempts", "1", "7")
		pick(m, "retention", "0s", "1d", "48h")
		pick(m, "no_ci_after", "0s", "2h")
		pick(m, "stop", "{}", "{yield_floor: 0}", "{yield_floor: 0.5}", "{max_open_proposals: 2}", "{min_sample: 3}")
		pick(m, "pr", "{}", "{draft: false}", "{draft: true}", "{allowed_paths: []}", "{allowed_paths: [a], review_paths: [b]}",
			"{protected_paths: [c], append_only_paths: []}")
		pick(m, "labels", "{}", "{on_claim: {add: [a]}}", "{on_done: {}, on_review: {remove: [b]}}")
		return m
	}
	lane := func(whole bool) map[string]any {
		m := block()
		run := map[string]any{}
		pick(run, "executor", "k8s-job", "docker")
		pick(run, "egress", "{}", "{allow: []}", "{allow: [a.example.com]}")
		pick(m, "enabled", "true", "false")
		if whole {
			run["command"] = map[string]any{"argv": []any{"true"}}
			m["kind"], m["when"] = "originate", map[string]any{"converged": "open_pr"}
			m["intake"] = []any{map[string]any{"github.search": "q", "every": "1m"}}
		}
		if len(run) > 0 {
			m["run"] = run
		}
		return m
	}
	doc := func(whole bool) []byte {
		defaults := block()
		delete(defaults, "executor")
		pick(defaults, "executor", "process", "ecs")
		pick(defaults, "egress", "{}", "{allow: []}", "{allow: [d.example.com]}")
		b, err := yaml.Marshal(map[string]any{"version": 1, "defaults": defaults, "lanes": map[string]any{"x": lane(whole)}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	norm := func(l Lane) string {
		on, draft := l.On(), l.PR.IsDraft()
		l.Name, l.Enabled, l.PR.Draft = "", &on, &draft
		l.Retention, l.NoCIAfter = l.RetentionFor().String(), l.NoCIWait().String()
		if l.Stop.MinSample == 0 {
			l.Stop.MinSample = BuiltinMinSample
		}
		for _, s := range []*[]string{&l.PR.AllowedPaths, &l.PR.ProtectedPaths, &l.PR.AppendOnlyPaths, &l.PR.ReviewPaths, &l.Run.Egress.Allow} {
			if len(*s) == 0 {
				*s = nil
			}
		}
		if l.Labels == nil {
			l.Labels = &Labels{}
		}
		b, _ := json.Marshal(l)
		return string(b)
	}
	checked := 0
	for i := range 600 {
		file, base := doc(true), []byte(nil)
		if i%2 == 1 {
			base, file = doc(true), doc(false)
		}
		whole := file
		if base != nil {
			var err error
			if whole, err = MergeLanes(base, file); err != nil {
				t.Fatal(err)
			}
		}
		loaded, err := Load(whole)
		if err != nil {
			continue // a mix the schema refuses, such as a block with only null
		}
		checked++
		s := mustShow(t, string(file), string(base))
		if !s.Complete {
			t.Fatalf("Load takes it and Show does not: %+v\n%s\n---\n%s", s.Problems, file, base)
		}
		everyLeafHasASource(t, s.Lanes["x"])
		b, err := yaml.Marshal(s.Lanes["x"].Effective)
		if err != nil {
			t.Fatal(err)
		}
		var got Lane
		if err := yaml.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got.Run.Egress == nil {
			t.Fatalf("no egress:\n%s", b)
		}
		if g, w := norm(got), norm(loaded.Lanes["x"]); g != w {
			t.Fatalf("show and load disagree (case %d)\nshow %s\nload %s\nfile:\n%s\nbase:\n%s", i, g, w, file, base)
		}
		if t.Failed() {
			t.Fatalf("case %d\n%s\n%s", i, file, base)
		}
	}
	if checked < 400 {
		t.Fatalf("only %d of the mixes loaded", checked)
	}
}

func TestShowFactory(t *testing.T) {
	s, err := ShowFactory([]byte("version: 1\nrepos: [o/r]\n"))
	if err != nil || !s.Complete || s.Sources["/repos"] != SourceFile || len(s.NotChecked) == 0 {
		t.Fatalf("%+v %v", s, err)
	}
	s, err = ShowFactory([]byte("version: 1\nrepos: []\nfoo: 1\n"))
	if err != nil || s.Complete || len(s.Problems) != 2 || s.Problems[0].Path != "/foo" || s.Problems[1].Path != "/repos" {
		t.Fatalf("%+v %v", s, err)
	}
	if set, _ := json.Marshal(s.Set); !strings.Contains(string(set), `"foo":1`) {
		t.Errorf("%s", set)
	}
	var y *YAMLError
	if _, err := ShowFactory([]byte("a: [")); !errors.As(err, &y) || y.Unwrap() == nil || y.Error() == "" {
		t.Error(err)
	}
}
