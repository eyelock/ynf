package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/eyelock/ynf"
	"gopkg.in/yaml.v3"
)

// Where an effective value comes from.
const (
	SourceLane           = "lane"            // the lane in the file shown
	SourceDefaults       = "defaults"        // that file's defaults block
	SourceConfigLane     = "config-lane"     // the same lane in the base file
	SourceConfigDefaults = "config-defaults" // the base file's defaults block
	SourceBuiltin        = "builtin"         // ynf itself
	SourceFile           = "file"            // factory.yaml, which inherits nothing
)

// What Show says of a lane in its notes.
const (
	// NoVendorNote is said of a ynh lane that names no vendor.
	NoVendorNote = "run.ynh.vendor is not set: ynf runs claude (--backend claude), whatever YNH_VENDOR, " +
		"the harness or your ynh configuration says, and allows claude's API host. Set run.ynh.vendor to name the agent."
	// NoRunnerNote is said of a lane that names no runner.
	NoRunnerNote = "run.runner is not set: ynf chooses when the lane runs, ynh when the lane has a ynh block " +
		"and ynh is detected on the host, else its command block."
	// AnchorsNote is said of a lane the file writes with anchors, aliases or merge keys.
	AnchorsNote = "the lane uses anchors, aliases or merge keys, so it cannot be edited here: open the file"
)

// YAMLError is a file that is not YAML, so there is nothing to show.
type YAMLError struct {
	// Base is true when it is the base file rather than the file shown.
	Base bool
	Err  error
}

func (e *YAMLError) Error() string { return "not YAML: " + e.Err.Error() }
func (e *YAMLError) Unwrap() error { return e.Err }

// Shown is a lane file as it reads: what it says, and what ynf would do with it.
type Shown struct {
	// Fingerprint identifies the bytes of the file shown, not of the base file.
	Fingerprint string `json:"fingerprint"`
	// Complete is true when the file, over the base file when one is given, has no problem.
	Complete bool `json:"complete"`
	// Defaults is the file's own defaults block as written.
	Defaults any                   `json:"defaults,omitempty"`
	Lanes    map[string]*ShownLane `json:"lanes"`
	Problems []Problem             `json:"problems"`
	// NotChecked is what this offline reading of these files cannot say.
	NotChecked []Problem `json:"not_checked"`
}

// ShownLane is one lane.
type ShownLane struct {
	// InFile and InBase say which files declare the lane. InBase is absent when no base file
	// was given.
	InFile bool  `json:"in_file"`
	InBase *bool `json:"in_base,omitempty"`
	// Set is exactly what the file says for the lane, unknown keys included.
	Set any `json:"set"`
	// Effective is the lane with everything applied, and Sources says where each leaf of it came
	// from, by JSON Pointer within the lane; a list is one leaf.
	Effective map[string]any    `json:"effective,omitempty"`
	Sources   map[string]string `json:"sources,omitempty"`
	Notes     []Problem         `json:"notes,omitempty"`
}

// Fingerprint identifies a file's contents.
func Fingerprint(doc []byte) string {
	sum := sha256.Sum256(doc)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Show reads a lanes file, over a configuration repository's lanes when base is not nil, without
// the network. A file that breaks the schema is still shown, with its problems.
func Show(doc, base []byte) (*Shown, error) {
	own, err := decodeAny(doc)
	if err != nil {
		return nil, &YAMLError{Err: err}
	}
	var cfg any
	if base != nil {
		if cfg, err = decodeAny(base); err != nil {
			return nil, &YAMLError{Base: true, Err: err}
		}
	}
	s := &Shown{Fingerprint: Fingerprint(doc), Lanes: map[string]*ShownLane{}, Problems: []Problem{}, NotChecked: []Problem{}}
	ownMap, cfgMap := asMap(own), asMap(cfg)
	s.Defaults = ownMap["defaults"]

	whole := doc
	if base != nil {
		// As the engine reads the two, and refuses them: each must be a mapping.
		if whole, err = MergeLanes(base, doc); err != nil {
			code := CodeNotAMapping
			if _, ok := cfg.(map[string]any); cfg != nil && !ok {
				code = CodeBaseNotAMapping
			}
			s.Problems = append(s.Problems, Problem{Code: code, Message: err.Error()})
			whole = nil
		}
	}
	if whole != nil {
		s.Problems = append(s.Problems, laneProblems(whole)...)
	}
	if manyDocuments(doc) {
		s.Problems = append(s.Problems, Problem{Code: CodeMultiDocument, Message: multiDocumentMessage})
	}
	if base != nil && manyDocuments(base) {
		s.Problems = append(s.Problems, Problem{Code: CodeBaseMultiDocument, Message: "the base file " + multiDocumentMessage[len("the file "):]})
	}
	s.Complete = len(s.Problems) == 0

	ownLanes, cfgLanes := asMap(ownMap["lanes"]), asMap(cfgMap["lanes"])
	ownDefaults, cfgDefaults := asMap(ownMap["defaults"]), asMap(cfgMap["defaults"])
	defaults := layers{merge(cfgDefaults, ownDefaults), ownDefaults, SourceDefaults, SourceConfigDefaults}
	names := map[string]bool{}
	for n := range ownLanes {
		names[n] = true
	}
	for n := range cfgLanes {
		names[n] = true
	}
	anchored := anchoredLanes(doc, ownLanes)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		set, inFile := ownLanes[name]
		l := &ShownLane{InFile: inFile, Set: set}
		if base != nil {
			_, inBase := cfgLanes[name]
			l.InBase = &inBase
		}
		if !inFile {
			l.Set = map[string]any{}
		}
		s.Lanes[name] = l
		note := func(code, message string, keys ...string) {
			l.Notes = append(l.Notes, Problem{code, Pointer(append([]string{"lanes", name}, keys...)...), message})
		}
		if inFile && anchored[name] {
			note(CodeUsesAnchors, AnchorsNote)
		}
		// The merged lane: the file's value wins, unless both are mappings.
		merged, ok := merge(cfgLanes, ownLanes)[name].(map[string]any)
		if !ok {
			continue // not a mapping, which the problems say
		}
		lane := layers{merged, asMap(set), SourceLane, SourceConfigLane}
		l.Effective, l.Sources = effective(lane, defaults)
		run := asMap(l.Effective["run"])
		if r := asMap(merged["run"]); r != nil && empty(r["runner"]) {
			note(CodeRunnerNotSet, NoRunnerNote, "run", "runner")
		}
		if y, ok := run["ynh"].(map[string]any); ok && run["runner"] != "command" && empty(y["vendor"]) {
			delete(y, "vendor")
			delete(l.Sources, Pointer("run", "ynh", "vendor"))
			note(CodeVendorNotSet, NoVendorNote, "run", "ynh", "vendor")
		}
	}
	s.NotChecked = notChecked(s, base != nil)
	return s, nil
}

// laneProblems is everything Load would refuse in a lanes document. A file that breaks the schema
// has its harnesses checked as well, as far as it can be read, so that mending one thing does not
// uncover another.
func laneProblems(doc []byte) []Problem {
	err := ValidateYAML(ynf.LanesSchema, "https://eyelock.github.io/ynf/schema/lanes.schema.json", doc)
	var harness []Problem
	var f File
	readErr := yaml.Unmarshal(doc, &f)
	if readErr == nil {
		for name, l := range f.Lanes {
			l.Name = name
			f.Lanes[name] = f.Defaults.apply(l)
		}
		harness, _ = f.laneRuleProblems()
	}
	var bad *InvalidError
	switch {
	case errors.As(err, &bad):
		return append(bad.Problems, harness...)
	case err == nil && readErr == nil:
		return harness
	case err == nil:
		err = readErr
	}
	return []Problem{{Code: CodeInvalid, Message: err.Error()}}
}

func notChecked(s *Shown, hasBase bool) []Problem {
	out := []Problem{}
	if !hasBase {
		out = append(out, Problem{Code: CodeBaseNotGiven, Message: "the configuration repository's lanes were not given (--base): what they set is not shown, " +
			"so a value shown as from this file's defaults or built in may differ, and a lane that only overrides one there is incomplete here"})
	}
	if !hasBase {
		for _, name := range slices.Sorted(maps.Keys(s.Lanes)) {
			path := Pointer("lanes", name)
			if slices.ContainsFunc(s.Problems, func(p Problem) bool {
				return (p.Code == CodeMissing || p.Code == CodeNeedsOneOf) && (p.Path == path || strings.HasPrefix(p.Path, path+"/"))
			}) {
				out = append(out, Problem{CodeIncompleteLane, path, "the lane is incomplete without the base file, so what needs the whole lane is not checked"})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Lanes)) {
		h, _ := asMap(asMap(s.Lanes[name].Effective["run"])["ynh"])["harness"].(string)
		if h == "" {
			continue
		}
		path := Pointer("lanes", name, "run", "ynh", "harness")
		if _, isPin, err := ParsePin(h); isPin && err == nil {
			out = append(out, Problem{CodePinnedRefNotRead, path, "the pinned ref is not read from its repository (needs the network)"})
		} else if err == nil {
			out = append(out, Problem{CodeHarnessNotRead, path, "the harness is not read: its includes, focus and budgets are not checked"})
		}
	}
	return out
}

// layers is one block as merged from the file and the base file, with what the file itself holds,
// so that each value can be traced to one of them.
type layers struct {
	merged, own  map[string]any
	ownSrc, base string
}

// source is where the value at keys came from.
func (l layers) source(keys []string) string {
	m := l.own
	for i, k := range keys {
		v, ok := m[k]
		if !ok {
			return l.base
		}
		if i == len(keys)-1 {
			return l.ownSrc
		}
		if m, ok = v.(map[string]any); !ok {
			return l.base
		}
	}
	return l.base
}

// effective applies a merged lane's inheritance as Defaults.apply does, and records the source of
// every leaf. TestShowAgreesWithLoad holds the two together.
func effective(lane, defaults layers) (map[string]any, map[string]string) {
	out := clone(lane.merged)
	src := map[string]string{}
	walk(lane.merged, nil, func(keys []string) { src[Pointer(keys...)] = lane.source(keys) })

	// drop forgets a value and everything under it.
	drop := func(keys ...string) {
		m := out
		for _, k := range keys[:len(keys)-1] {
			m = asMap(m[k])
		}
		delete(m, keys[len(keys)-1])
		p := Pointer(keys...)
		maps.DeleteFunc(src, func(k, _ string) bool { return k == p || strings.HasPrefix(k, p+"/") })
	}
	// put sets a value, making the mappings above it. Where something other than a mapping is in
	// the way, the file is broken there and nothing is put.
	put := func(v any, from func(keys []string) string, keys ...string) {
		m := out
		for i, k := range keys[:len(keys)-1] {
			next, ok := m[k].(map[string]any)
			if !ok {
				if m[k] != nil {
					return
				}
				next = map[string]any{}
				m[k] = next
			}
			delete(src, Pointer(keys[:i+1]...))
			m = next
		}
		drop(keys...)
		last := keys[len(keys)-1]
		if sub, ok := v.(map[string]any); ok {
			// A copy, since what is put below it must not reach the other lanes' defaults.
			m[last] = clone(sub)
			if len(sub) > 0 {
				walk(sub, keys, func(k []string) { src[Pointer(k...)] = from(k) })
				return
			}
		} else {
			m[last] = v
		}
		src[Pointer(keys...)] = from(keys)
	}
	get := func(m map[string]any, keys ...string) any {
		for _, k := range keys[:len(keys)-1] {
			m = asMap(m[k])
		}
		return m[keys[len(keys)-1]]
	}
	builtin := func(v any, keys ...string) {
		put(v, func([]string) string { return SourceBuiltin }, keys...)
	}
	// inherit takes the value at from in the defaults for the value at keys in the lane.
	inherit := func(from []string, keys ...string) bool {
		v := get(defaults.merged, from...)
		if empty(v) {
			return false
		}
		put(v, func(k []string) string {
			return defaults.source(append(slices.Clone(from), k[len(keys):]...))
		}, keys...)
		return true
	}

	if get(out, "enabled") == nil {
		builtin(BuiltinEnabled, "enabled")
	}
	if empty(out["executor"]) {
		drop("executor")
		inherit([]string{"executor"}, "executor")
	}
	if empty(get(out, "run", "executor")) {
		if v := out["executor"]; !empty(v) {
			from := src[Pointer("executor")]
			put(v, func([]string) string { return from }, "run", "executor")
		} else {
			builtin(BuiltinExecutor, "run", "executor")
		}
	}
	if empty(out["attempts"]) && !inherit([]string{"attempts"}, "attempts") {
		builtin(BuiltinAttempts, "attempts")
	}
	if empty(out["retention"]) {
		drop("retention")
		inherit([]string{"retention"}, "retention")
	}
	// As RetentionFor: a duration that cannot be used is the built-in one.
	if s, _ := out["retention"].(string); !usable(s) {
		builtin(builtinRetention, "retention")
	}
	if empty(out["no_ci_after"]) && !inherit([]string{"no_ci_after"}, "no_ci_after") {
		builtin(builtinNoCIAfter, "no_ci_after")
	}
	if get(out, "run", "egress") == nil {
		drop("run", "egress")
		if d, ok := defaults.merged["egress"].(map[string]any); ok {
			put(d, func(k []string) string { return defaults.source(append([]string{"egress"}, k[2:]...)) }, "run", "egress")
		}
	}
	// An egress block, or none, that lists no host allows none.
	if eg, ok := get(out, "run", "egress").(map[string]any); get(out, "run", "egress") == nil || ok && eg["allow"] == nil {
		from := SourceBuiltin
		if s, ok := src[Pointer("run", "egress")]; ok {
			from = s
		}
		put([]any{}, func([]string) string { return from }, "run", "egress", "allow")
	}
	if _, ok := defaults.merged["labels"].(map[string]any); ok {
		for _, on := range []string{"on_claim", "on_propose", "on_review", "on_escalate", "on_done"} {
			if get(out, "labels", on) == nil {
				inherit([]string{"labels", on}, "labels", on)
			}
		}
	}
	// defaults.ynh reaches only a lane on the ynh runner, as Defaults.apply does.
	if y, ok := get(out, "run", "ynh").(map[string]any); ok && get(out, "run", "runner") != "command" {
		for _, k := range []string{"vendor", "model", "effort"} {
			if empty(y[k]) {
				inherit([]string{"ynh", k}, "run", "ynh", k)
			}
		}
	}
	// stop is inherited whole, and only by a lane whose own says nothing.
	if d, ok := defaults.merged["stop"].(map[string]any); ok && zeroStop(out["stop"]) {
		drop("stop")
		put(d, func(k []string) string { return defaults.source(k) }, "stop")
	}
	if empty(get(out, "stop", "min_sample")) {
		builtin(BuiltinMinSample, "stop", "min_sample")
	}
	if _, ok := defaults.merged["pr"].(map[string]any); ok {
		for _, k := range []string{"allowed_paths", "protected_paths", "append_only_paths", "review_paths", "draft"} {
			if get(out, "pr", k) == nil {
				if v := get(defaults.merged, "pr", k); v != nil {
					put(v, func([]string) string { return defaults.source([]string{"pr", k}) }, "pr", k)
				}
			}
		}
	}
	if get(out, "pr", "draft") == nil {
		builtin(BuiltinDraft, "pr", "draft")
	}
	return out, src
}

// empty reports a setting that is absent as the engine reads it.
func empty(v any) bool { return v == nil || v == "" || v == 0 }

func usable(retention string) bool {
	d, err := ParseDuration(retention)
	return retention != "" && err == nil && d > time.Duration(0)
}

// zeroStop reports a lane's stop block that decodes to nothing.
func zeroStop(v any) bool {
	var s Stop
	b, err := yaml.Marshal(v)
	return v == nil || err == nil && yaml.Unmarshal(b, &s) == nil && s == (Stop{})
}

// walk calls leaf for every leaf under m: anything but a mapping with something in it.
func walk(m map[string]any, prefix []string, leaf func(keys []string)) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		keys := append(slices.Clone(prefix), k)
		if sub, ok := m[k].(map[string]any); ok && len(sub) > 0 {
			walk(sub, keys, leaf)
			continue
		}
		leaf(keys)
	}
}

// clone copies the mappings of m, leaving lists and scalars shared.
func clone(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if sub, ok := v.(map[string]any); ok {
			v = clone(sub)
		}
		out[k] = v
	}
	return out
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// decodeAny reads a YAML document into values JSON can carry: every key a string.
func decodeAny(doc []byte) (any, error) {
	var v any
	if err := yaml.Unmarshal(doc, &v); err != nil {
		return nil, err
	}
	return jsonable(v), nil
}

func jsonable(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = jsonable(x)
		}
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[fmt.Sprint(k)] = jsonable(x)
		}
		return m
	case []any:
		for i, x := range t {
			t[i] = jsonable(x)
		}
	case float64:
		if _, err := json.Marshal(t); err != nil {
			return fmt.Sprint(t) // .nan and .inf have no JSON form
		}
	}
	return v
}

// ShownFactory is a factory.yaml as it reads. It inherits nothing and ynf adds nothing to it, so
// what is set is what is effective.
type ShownFactory struct {
	Fingerprint string            `json:"fingerprint"`
	Complete    bool              `json:"complete"`
	Set         any               `json:"set"`
	Effective   any               `json:"effective"`
	Sources     map[string]string `json:"sources"`
	Problems    []Problem         `json:"problems"`
	NotChecked  []Problem         `json:"not_checked"`
}

// ShowFactory reads a factory.yaml without the network. A file that breaks the schema is still
// shown, with its problems.
func ShowFactory(doc []byte) (*ShownFactory, error) {
	v, err := decodeAny(doc)
	if err != nil {
		return nil, &YAMLError{Err: err}
	}
	s := &ShownFactory{Fingerprint: Fingerprint(doc), Set: v, Effective: v, Sources: map[string]string{}, Problems: []Problem{},
		NotChecked: []Problem{{Code: CodeServicesNotContacted, Message: "the enrolled repositories, trackers and forges are not contacted, and their tokens are not read"}}}
	walk(asMap(v), nil, func(keys []string) { s.Sources[Pointer(keys...)] = SourceFile })
	if _, err := LoadFactory(doc); err != nil {
		var bad *InvalidError
		if errors.As(err, &bad) {
			s.Problems = bad.Problems
		} else {
			s.Problems = []Problem{{Code: CodeInvalid, Message: err.Error()}}
		}
	}
	if manyDocuments(doc) {
		s.Problems = append(s.Problems, Problem{Code: CodeMultiDocument, Message: multiDocumentMessage})
	}
	s.Complete = len(s.Problems) == 0
	return s, nil
}
