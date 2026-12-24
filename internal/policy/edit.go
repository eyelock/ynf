package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Change is one setting to set or unset, at a JSON Pointer from the root of a lanes file: under
// /lanes/<name> or /defaults. Unsetting /lanes/<name> removes the lane.
type Change struct {
	Op    string
	Path  string
	Value *yaml.Node // for set
}

// The operations of a Change.
const (
	OpSet   = "set"
	OpUnset = "unset"
)

// Why an edit is refused.
const (
	ReasonBadChange   = "bad_change"
	ReasonUnsupported = "unsupported"
	ReasonNoSuchLane  = "no_such_lane"
	ReasonLastLane    = "last_lane"
	ReasonInvalid     = "invalid"
	ReasonNotYAML     = "not_yaml"
)

// EditError is an edit ynf refuses: nothing is changed.
type EditError struct {
	Reason   string
	Problems []Problem
	msg      string
}

func (e *EditError) Error() string { return e.msg }

func refuse(reason, format string, args ...any) error {
	return &EditError{Reason: reason, msg: fmt.Sprintf(format, args...)}
}

// Edited is a lanes file after changes.
type Edited struct {
	// Doc is the new text of the file.
	Doc     []byte
	Changed bool
	// Shown is the new file as Show reads it, its lanes cut down to the ones the changes touch.
	Shown   *Shown
	Notices []Problem
}

// ParseChanges reads a JSON list of {"op": "set"|"unset", "path": …, "value": …}. Each value is
// decoded as JSON, not read as YAML.
func ParseChanges(data []byte) ([]Change, error) {
	var raw []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		Value json.RawMessage `json:"value"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&raw); err != nil {
		return nil, refuse(ReasonBadChange, "the changes are not a JSON list of {op, path, value}: %v", err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, refuse(ReasonBadChange, "there is more after the list of changes")
	}
	var out []Change
	for _, r := range raw {
		c := Change{Op: r.Op, Path: r.Path}
		if r.Value != nil {
			v, err := jsonNode(r.Value)
			if err != nil {
				return nil, refuse(ReasonBadChange, "%q: the value cannot be read: %v", r.Path, err)
			}
			c.Value = v
		}
		out = append(out, c)
	}
	return out, nil
}

// jsonNode is a JSON value as the node a file is written from. It is not read as YAML, which
// reads some JSON strings otherwise or not at all, such as \/ and a surrogate pair.
func jsonNode(data []byte) (*yaml.Node, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return nextNode(d)
}

// nextNode is the next value of d, a mapping's keys in the order they are given.
func nextNode(d *json.Decoder) (*yaml.Node, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	scalar := func(tag, value string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value} }
	switch v := t.(type) {
	case string:
		return scalar("!!str", v), nil
	case bool:
		return scalar("!!bool", strconv.FormatBool(v)), nil
	case nil:
		return scalar("!!null", "null"), nil
	case json.Number:
		return ParseValue(v.String()) // typed as the file will read it
	}
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	if t == json.Delim('{') {
		n.Kind, n.Tag = yaml.MappingNode, "!!map"
	}
	for d.More() {
		c, err := nextNode(d) // in a mapping, each key and then its value
		if err != nil {
			return nil, err
		}
		n.Content = append(n.Content, c)
	}
	_, err = d.Token() // the closing bracket
	return n, err
}

// ParseValue reads a value as YAML, which is how people type one.
func ParseValue(s string) (*yaml.Node, error) {
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(s), &n); err != nil {
		return nil, refuse(ReasonBadChange, "the value %q cannot be read: %v", s, err)
	}
	if len(n.Content) == 0 {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
	if anchors(n.Content[0]) {
		return nil, refuse(ReasonBadChange, "the value %q uses anchors, aliases or merge keys", s)
	}
	return n.Content[0], nil
}

// pointerKeys splits a JSON Pointer.
func pointerKeys(p string) ([]string, bool) {
	if !strings.HasPrefix(p, "/") {
		return nil, false
	}
	keys := strings.Split(p[1:], "/")
	for i, k := range keys {
		keys[i] = strings.ReplaceAll(strings.ReplaceAll(k, "~1", "/"), "~0", "~")
	}
	return keys, true
}

type change struct {
	Change
	keys []string
}

func (c change) lane() string {
	if c.keys[0] == "lanes" {
		return c.keys[1]
	}
	return ""
}

func (c change) removesLane() bool {
	return c.Op == OpUnset && c.keys[0] == "lanes" && len(c.keys) == 2
}

func checkChanges(changes []Change) ([]change, error) {
	if len(changes) == 0 {
		return nil, refuse(ReasonBadChange, "no changes given")
	}
	var out []change
	for _, c := range changes {
		keys, ok := pointerKeys(c.Path)
		switch {
		case !ok || (keys[0] != "lanes" || len(keys) < 2) && keys[0] != "defaults" || slices.Contains(keys, ""):
			return nil, refuse(ReasonBadChange, "%q: a path is a JSON Pointer to /lanes/<name>/… or /defaults/…", c.Path)
		case c.Op != OpSet && c.Op != OpUnset:
			return nil, refuse(ReasonBadChange, "%q: op is %q or %q", c.Path, OpSet, OpUnset)
		case c.Op == OpSet && c.Value == nil:
			return nil, refuse(ReasonBadChange, "%q: set needs a value", c.Path)
		case c.Op == OpUnset && c.Value != nil:
			return nil, refuse(ReasonBadChange, "%q: unset takes no value", c.Path)
		}
		out = append(out, change{c, keys})
	}
	return out, nil
}

// Edit makes changes to a lanes file, over a configuration repository's lanes when base is not nil,
// all of them or none. The new text differs from doc only where a setting changed. It is refused
// when the changes would add a problem the file does not have; a file that already has one can be
// edited, and the problems that remain are in the result.
func Edit(doc, base []byte, changes []Change) (*Edited, error) {
	list, err := checkChanges(changes)
	if err != nil {
		return nil, err
	}
	src, restore, err := editable(doc)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(src, &root); err != nil {
		return nil, &EditError{Reason: ReasonNotYAML, msg: "not YAML: " + err.Error(), Problems: []Problem{{Code: CodeNotYAML, Message: err.Error()}}}
	}
	before, err := Show(doc, base)
	if err != nil {
		var y *YAMLError
		if errors.As(err, &y) && !y.Base {
			// The text parses but holds, for one, the same key twice.
			return nil, refuse(ReasonUnsupported, "the file cannot be read, so it cannot be edited here: %v", y.Err)
		}
		return nil, err
	}
	was, err := decodeAny(src)
	if err != nil || asMap(was) == nil {
		return nil, &EditError{Reason: ReasonInvalid, msg: "the file is not a mapping, so there is nothing to edit in it", Problems: before.Problems}
	}
	if err := checkTargets(root.Content[0], list, base, before); err != nil {
		return nil, err
	}

	want := asMap(was)
	out, notices, err := applyChanges(src, want, list)
	if err != nil {
		return nil, err
	}
	if len(asMap(want["lanes"])) == 0 && slices.ContainsFunc(list, change.removesLane) {
		return nil, refuse(ReasonLastLane, "a lanes file needs at least one lane: switch the lane off with enabled: false, or delete the file")
	}
	if err := readsAs(out, want); err != nil {
		return nil, err
	}

	lost := lostComments(src, out)
	out = restore(out)
	after, err := Show(out, base)
	if err != nil {
		return nil, err
	}
	if bad := newProblems(before.Problems, after.Problems, list, base != nil); len(bad) > 0 {
		return nil, refuseProblems(bad)
	}
	notices = append(notices, lostNotices(lost, list)...)
	notices = append(notices, inheritanceNotices(before, after, list)...)
	notices = append(notices, removalNotices(after, list, base != nil)...)
	result := &Edited{Doc: out, Changed: !bytes.Equal(out, doc), Shown: after, Notices: notices}
	if result.Notices == nil {
		result.Notices = []Problem{}
	}
	touchedOnly(after, list)
	return result, nil
}

// applyChanges makes the changes to the file's text, and to want, its decoded form, which is what
// the new text must then read as.
func applyChanges(src []byte, want map[string]any, list []change) (out []byte, notices []Problem, err error) {
	out = src
	for _, c := range list {
		done, err := applyExpected(want, c)
		if err != nil {
			return nil, nil, err
		}
		if !done {
			notices = append(notices, Problem{NoticeNothingToUnset, c.Path, "not set in the file, so there is nothing to unset"})
			continue
		}
		if out, err = applyText(out, c); err != nil {
			return nil, nil, err
		}
	}
	return out, notices, nil
}

// readsAs refuses a new text that holds anything but what was asked for.
func readsAs(out []byte, want any) error {
	got, err := decodeAny(out)
	if err != nil || !sameValue(got, want) {
		return refuse(ReasonUnsupported, "ynf cannot change this file without changing more than asked, so nothing was saved: edit it by hand")
	}
	return nil
}

func lostNotices(lost []string, list []change) []Problem {
	if len(lost) == 0 {
		return nil
	}
	return []Problem{{NoticeCommentLost, list[0].Path, "comments in what was replaced or removed are gone: " + strings.Join(lost, " | ")}}
}

// editable is a file's text without its byte order mark and with LF line endings, and the way
// back to the file's own form. It refuses a file whose text cannot be edited.
func editable(doc []byte) (src []byte, restore func([]byte) []byte, err error) {
	src, bom := bytes.CutPrefix(doc, []byte("\ufeff"))
	crlf := bytes.Count(src, []byte("\r\n"))
	if crlf > 0 {
		if crlf != bytes.Count(src, []byte("\n")) {
			return nil, nil, refuse(ReasonUnsupported, "the file mixes line endings: edit it by hand")
		}
		src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	}
	if manyDocuments(src) {
		return nil, nil, refuse(ReasonUnsupported, "the file holds more than one YAML document: edit it by hand")
	}
	return src, func(out []byte) []byte {
		if crlf > 0 {
			out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
		}
		if bom {
			out = append([]byte("\ufeff"), out...)
		}
		return out
	}, nil
}

// refuseProblems refuses changes for the problems they would bring in.
func refuseProblems(bad []Problem) error {
	var text []string
	for _, p := range bad {
		text = append(text, strings.TrimPrefix(p.Path+": "+p.Message, ": "))
	}
	return &EditError{Reason: ReasonInvalid, Problems: bad, msg: "the changes would make the file wrong, so nothing was saved:\n  " + strings.Join(text, "\n  ")}
}

// touchedOnly cuts the shown lanes down to the ones the changes touch: all of them for a change to
// the defaults, and none that was removed.
func touchedOnly(s *Shown, list []change) {
	all, names := false, map[string]bool{}
	for _, c := range list {
		if c.keys[0] == "defaults" {
			all = true
		} else if !c.removesLane() {
			names[c.lane()] = true
		}
	}
	maps.DeleteFunc(s.Lanes, func(n string, l *ShownLane) bool {
		removed := slices.ContainsFunc(list, func(c change) bool { return c.removesLane() && c.lane() == n }) && !l.InFile
		return removed || !all && !names[n]
	})
}

// checkTargets refuses a change to a lane that is not there, or to text that uses anchors, aliases
// or merge keys, which would change more than the setting named.
func checkTargets(root *yaml.Node, list []change, base []byte, before *Shown) error {
	lanes := mappingValue(root, "lanes")
	for _, c := range list {
		var at *yaml.Node
		if c.keys[0] == "defaults" {
			at = mappingValue(root, "defaults")
		} else {
			if lanes == nil || lanes.Kind != yaml.MappingNode || mappingValue(lanes, "<<") != nil || lanes.Kind == yaml.AliasNode {
				return refuse(ReasonUnsupported, "%s: the file's lanes are not a plain mapping, so they cannot be edited here", c.Path)
			}
			at = mappingValue(lanes, c.lane())
			if at == nil {
				l, known := before.Lanes[c.lane()]
				switch {
				case c.removesLane() && known:
					return refuse(ReasonNoSuchLane, "lane %q is only in the base file: switch it off with enabled: false", c.lane())
				case !known || c.removesLane() || base == nil || l.InBase == nil || !*l.InBase:
					return refuse(ReasonNoSuchLane, "the file has no lane %q", c.lane())
				}
			}
		}
		if at != nil && anchors(at) || root.Anchor != "" || lanes != nil && lanes.Anchor != "" && c.keys[0] == "lanes" {
			return refuse(ReasonUnsupported, "%s: written with anchors, aliases or merge keys, so it cannot be edited here: open the file", c.Path)
		}
	}
	return nil
}

// applyExpected makes a change to the decoded file, which is what the new text must read as. It is
// false when there is nothing to unset.
func applyExpected(doc map[string]any, c change) (bool, error) {
	var value any
	if c.Op == OpSet {
		var v any
		if err := c.Value.Decode(&v); err != nil {
			return false, refuse(ReasonBadChange, "%s: the value cannot be read: %v", c.Path, err)
		}
		value = jsonable(v)
	}
	m := doc
	for i, k := range c.keys[:len(c.keys)-1] {
		next, present := m[k]
		sub, ok := next.(map[string]any)
		switch {
		case ok:
			m = sub
		case next == nil && c.Op == OpSet:
			sub = map[string]any{}
			m[k] = sub
			m = sub
		case !present || next == nil:
			return false, nil
		default:
			return false, refuse(ReasonBadChange, "%s: %s is not a mapping (a list is replaced whole, not one entry of it)", c.Path, Pointer(c.keys[:i+1]...))
		}
	}
	last := c.keys[len(c.keys)-1]
	if c.Op == OpSet {
		m[last] = value
		return true, nil
	}
	_, ok := m[last]
	delete(m, last)
	return ok, nil
}

// applyText makes a change to the file's text.
func applyText(src []byte, c change) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(src, &root); err != nil || len(root.Content) == 0 {
		return nil, refuse(ReasonUnsupported, "%s: ynf cannot read its own change back: edit the file by hand", c.Path)
	}
	t := newText(src)
	m := root.Content[0]
	// The file's indentation: that of its lanes, or of the first mapping or list it indents.
	indented := []*yaml.Node{mappingValue(m, "lanes")}
	for i := 1; i < len(m.Content); i += 2 {
		indented = append(indented, m.Content[i])
	}
	for _, n := range indented {
		if n != nil && blockCollection(n) && len(n.Content) > 0 && n.Column > 1 {
			t.step = n.Column - 1
			break
		}
	}
	var parent *yaml.Node
	for i, key := range c.keys {
		j := 0
		for j+1 < len(m.Content) && m.Content[j].Value != key {
			j += 2
		}
		if j+1 >= len(m.Content) {
			if c.Op == OpUnset {
				return src, nil
			}
			return t.insert(parent, m, key, wrap(c.keys[i+1:], c.Value)), nil
		}
		k, v := m.Content[j], m.Content[j+1]
		if i == len(c.keys)-1 {
			if c.Op == OpUnset {
				return t.remove(parent, m, j, c.removesLane()), nil
			}
			return t.replace(k, v, c.Value, flowStyle(m)), nil
		}
		if v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null" {
			if c.Op == OpUnset {
				return src, nil
			}
			return t.replace(k, v, wrap(c.keys[i+1:], c.Value), flowStyle(m)), nil
		}
		parent, m = k, v
	}
	return src, nil
}

// wrap is v under the mappings keys name.
func wrap(keys []string, v *yaml.Node) *yaml.Node {
	for _, k := range slices.Backward(keys) {
		v = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, v}}
	}
	return v
}

func sameValue(a, b any) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// lostComments is the comments of before that after no longer has.
func lostComments(before, after []byte) []string {
	left := map[string]int{}
	for _, c := range comments(after) {
		left[c]++
	}
	var lost []string
	for _, c := range comments(before) {
		if left[c] > 0 {
			left[c]--
			continue
		}
		lost = append(lost, c)
	}
	return lost
}

// newProblems is what the changes bring in: a problem the file did not have, or a wrong value set.
// Without the base file, a lane that was already incomplete may lack more, since what it lacks may
// be in the configuration repository: the vendor it names, or lists, among them.
func newProblems(before, after []Problem, list []change, hasBase bool) []Problem {
	lacking := func(p Problem) bool { return p.Code == CodeMissing || p.Code == CodeNeedsOneOf }
	// What the configuration repository may yet supply. The vendor rules are about two settings,
	// either of which may be there, but do not by themselves make a lane incomplete.
	mayLack := func(p Problem) bool {
		return lacking(p) || p.Code == CodeVendorUnnamed || p.Code == CodeVendorUnlisted
	}
	laneOf := func(p Problem) string {
		keys, _ := pointerKeys(p.Path)
		if len(keys) < 2 || keys[0] != "lanes" {
			return ""
		}
		return keys[1]
	}
	had, incomplete := map[string]bool{}, map[string]bool{}
	for _, p := range before {
		had[p.Code+" "+p.Path] = true
		if lacking(p) {
			incomplete[laneOf(p)] = true
		}
	}
	var out []Problem
	for _, p := range after {
		brought := !had[p.Code+" "+p.Path]
		for _, c := range list {
			// A value set where the file was already wrong must not be wrong itself.
			if c.Op == OpSet && !mayLack(p) && (p.Path == c.Path || strings.HasPrefix(p.Path, c.Path+"/")) {
				brought = true
			}
		}
		if brought && (hasBase || !mayLack(p) || laneOf(p) == "" || !incomplete[laneOf(p)]) {
			out = append(out, p)
		}
	}
	return out
}

// inheritanceNotices says what a lane newly takes from elsewhere, no longer does, or takes
// differently, as a result of the changes.
func inheritanceNotices(before, after *Shown, list []change) []Problem {
	var out []Problem
	for _, name := range slices.Sorted(maps.Keys(after.Lanes)) {
		b, a := before.Lanes[name], after.Lanes[name]
		if b == nil || !a.InFile && slices.ContainsFunc(list, func(c change) bool { return c.removesLane() && c.lane() == name }) {
			continue
		}
		set := func(keys []string) bool {
			p := Pointer(append([]string{"lanes", name}, keys...)...)
			return slices.ContainsFunc(list, func(c change) bool { return c.Op == OpSet && (p == c.Path || strings.HasPrefix(p, c.Path+"/")) })
		}
		all := maps.Clone(b.Sources)
		if all == nil {
			all = map[string]string{}
		}
		maps.Copy(all, a.Sources)
		for _, p := range slices.Sorted(maps.Keys(all)) {
			keys, _ := pointerKeys(p)
			path := Pointer(append([]string{"lanes", name}, keys...)...)
			was, is := b.Sources[p], a.Sources[p]
			same := was != "" && is != "" && sameValue(at(b.Effective, p), at(a.Effective, p))
			switch {
			case set(keys) || same && (was == is || is == SourceLane) || was == SourceLane && is == SourceLane:
			case is == "" && was != SourceLane:
				out = append(out, Problem{NoticeInheritanceLost, path, fmt.Sprintf("no longer inherited: %s from %s", jsonValue(at(b.Effective, p)), was)})
			case is != "" && is != SourceLane && was != "" && was != SourceLane:
				out = append(out, Problem{NoticeInheritanceChanged, path, fmt.Sprintf("inherited value changed: was %s from %s, now %s from %s",
					jsonValue(at(b.Effective, p)), was, jsonValue(at(a.Effective, p)), is)})
			case is != "" && is != SourceLane:
				out = append(out, Problem{NoticeInheritanceGained, path, fmt.Sprintf("now inherited: %s from %s", jsonValue(at(a.Effective, p)), is)})
			}
		}
	}
	return out
}

// removalNotices says what a removed lane may leave behind.
func removalNotices(after *Shown, list []change, hasBase bool) []Problem {
	var out []Problem
	for _, c := range list {
		if !c.removesLane() {
			continue
		}
		l := after.Lanes[c.lane()]
		switch {
		case !hasBase:
			out = append(out, Problem{NoticeBaseUnknown, c.Path, "if the configuration repository declares this lane, its version comes back and " +
				"may be switched on: that cannot be known without --base"})
		case l != nil:
			state := "switched off"
			if l.Effective["enabled"] != false {
				state = "switched on"
			}
			out = append(out, Problem{NoticeBaseLaneReturns, c.Path, "the base file's lane of this name applies again, " + state})
		}
	}
	return out
}

// at is the value a JSON Pointer names within m.
func at(m map[string]any, pointer string) any {
	var v any = m
	keys, _ := pointerKeys(pointer)
	for _, k := range keys {
		obj, _ := v.(map[string]any)
		v = obj[k]
	}
	return v
}

// At is the value a JSON Pointer names within m, for printing a lane's settings.
func At(m map[string]any, pointer string) any { return at(m, pointer) }

func jsonValue(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
