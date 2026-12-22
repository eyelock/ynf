package policy

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Why adding a lane is refused, besides the reasons of an edit.
const (
	ReasonLaneExists    = "lane_exists"
	ReasonNeedsBase     = "needs_base"
	ReasonNoSuchStarter = "no_such_starter"
)

// NewLane is where an added lane comes from: exactly one of Starter, Copy and From.
type NewLane struct {
	Name    string
	Starter string // a built-in starter
	Copy    string // a lane of the file added to
	From    []byte // another lanes file, and the lane to take from it
	Lane    string
}

// SourceError is another lanes file that cannot be read as YAML.
type SourceError struct{ Err error }

func (e *SourceError) Error() string { return "not YAML: " + e.Err.Error() }
func (e *SourceError) Unwrap() error { return e.Err }

// emptyLanes stands for a file that is not there yet, to tell what adding to it brings in.
const emptyLanes = "version: 1\nlanes: {}\n"

// Add adds a lane, switched off and without an id, to a lanes file, over a configuration
// repository's lanes when base is not nil. doc is nil when there is no file yet. Like Edit, it
// changes nothing else in the text and refuses what would add a problem.
func Add(doc, base []byte, add NewLane) (*Edited, error) {
	if add.Name == "" {
		return nil, refuse(ReasonBadChange, "a new lane needs a name")
	}
	var src []byte
	restore := func(b []byte) []byte { return b }
	if doc != nil {
		var err error
		if src, restore, err = editable(doc); err != nil {
			return nil, err
		}
	}
	var root yaml.Node
	if err := yaml.Unmarshal(src, &root); err != nil {
		return nil, &EditError{Reason: ReasonNotYAML, msg: "not YAML: " + err.Error(), Problems: []Problem{{Code: CodeNotYAML, Message: err.Error()}}}
	}
	measured := doc
	if len(root.Content) == 0 {
		measured = []byte(emptyLanes)
	}
	before, err := Show(measured, base)
	if err != nil {
		var y *YAMLError
		if errors.As(err, &y) && !y.Base {
			return nil, refuse(ReasonUnsupported, "the file cannot be read, so it cannot be edited here: %v", y.Err)
		}
		return nil, err
	}
	was, err := decodeAny(src)
	if err != nil || was != nil && asMap(was) == nil {
		return nil, &EditError{Reason: ReasonInvalid, msg: "the file is not a mapping, so a lane cannot be added to it", Problems: before.Problems}
	}
	at := Pointer("lanes", add.Name)
	if _, ok := asMap(asMap(was)["lanes"])[add.Name]; ok {
		return nil, refuse(ReasonLaneExists, "the file already has a lane %q", add.Name)
	}
	if _, ok := before.Lanes[add.Name]; ok {
		return nil, refuse(ReasonLaneExists, "the base file has a lane %q, which a new lane of this name would override", add.Name)
	}

	lane, err := newLane(src, base, before, add)
	if err != nil {
		return nil, err
	}
	out, err := insertLane(src, lane.lines)
	if err != nil {
		return nil, err
	}
	want := asMap(was)
	if want == nil {
		want = map[string]any{"version": 1}
	}
	lanes := asMap(want["lanes"])
	if lanes == nil {
		lanes = map[string]any{}
		want["lanes"] = lanes
	}
	lanes[add.Name] = lane.value
	got, err := decodeAny(out)
	if err != nil || !sameValue(got, want) {
		return nil, refuse(ReasonUnsupported, "ynf cannot add to this file without changing more than asked, so nothing was saved: edit it by hand")
	}

	out = restore(out)
	after, err := Show(out, base)
	if err != nil {
		return nil, err
	}
	list := []change{{Change{Op: OpSet, Path: at}, []string{"lanes", add.Name}}}
	if bad := newProblems(before.Problems, after.Problems, list, base != nil); len(bad) > 0 {
		return nil, refuseProblems(bad)
	}
	notices := []Problem{}
	if len(lane.lost) > 0 {
		notices = append(notices, Problem{NoticeCommentLost, at, "comments of the lane copied are not in the new one: " + strings.Join(lane.lost, " | ")})
	}
	if lane.from != nil {
		notices = append(notices, copyNotices(lane.from, after.Lanes[add.Name], add.Name)...)
	}
	if base == nil {
		after.NotChecked = append(after.NotChecked, Problem{CodeNameNotChecked, at, "the base file was not given (--base): if the configuration " +
			"repository has a lane of this name, the new lane overrides it"})
	}
	touchedOnly(after, list)
	return &Edited{Doc: out, Changed: true, Shown: after, Notices: notices}, nil
}

// copied is a lane ready to be written.
type copied struct {
	lines []string // "name:" and what follows it, at no indentation
	value any      // what the lines must read as
	from  *ShownLane
	lost  []string // comments of the source that the lines do not hold
}

// newLane makes the lane to add. file is the text of the file added to, and before what it shows.
func newLane(file, base []byte, before *Shown, add NewLane) (*copied, error) {
	if add.Starter != "" {
		s, ok := starter(add.Starter)
		if !ok {
			return nil, refuse(ReasonNoSuchStarter, "there is no starter %q: see lanes starters", add.Starter)
		}
		lines := strings.Split(strings.TrimSuffix(s.lane, "\n"), "\n")
		lines[0] = keyText(add.Name) + ":" + lines[0]
		value, ok := readLane(lines, add.Name)
		if !ok {
			return nil, refuse(ReasonBadChange, "%q cannot be used as a lane name", add.Name)
		}
		return &copied{lines: lines, value: value}, nil
	}

	src, name := file, add.Copy
	if add.From != nil {
		src, name = add.From, add.Lane
	}
	src = bytes.ReplaceAll(bytes.TrimPrefix(src, []byte("\ufeff")), []byte("\r\n"), []byte("\n"))
	var root yaml.Node
	if err := yaml.Unmarshal(src, &root); err != nil {
		return nil, &SourceError{err}
	}
	var lanes, key, node *yaml.Node
	if len(root.Content) > 0 {
		lanes = mappingValue(root.Content[0], "lanes")
	}
	if lanes != nil && lanes.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(lanes.Content); i += 2 {
			if lanes.Content[i].Value == name {
				key, node = lanes.Content[i], lanes.Content[i+1]
			}
		}
	}
	if node == nil {
		if _, ok := before.Lanes[name]; ok && add.From == nil {
			return nil, refuse(ReasonNoSuchLane, "lane %q is only in the base file: add it with --from <base file> %s", name, name)
		}
		return nil, refuse(ReasonNoSuchLane, "there is no lane %q to copy", name)
	}
	if anchors(node) || lanes.Anchor != "" {
		return nil, refuse(ReasonUnsupported, "lane %q is written with anchors, aliases or merge keys, so it cannot be copied here", name)
	}
	if node.Kind != yaml.MappingNode {
		return nil, refuse(ReasonInvalid, "lane %q is not a mapping", name)
	}

	// What the source lane is: alone, and whether it lacks settings the base file may have.
	alone, err := Show(src, nil)
	if err != nil {
		return nil, &SourceError{err}
	}
	var lacks []Problem
	for _, p := range alone.Problems {
		if (p.Code == CodeMissing || p.Code == CodeNeedsOneOf) && strings.HasPrefix(p.Path+"/", Pointer("lanes", name)+"/") {
			lacks = append(lacks, p)
		}
	}
	var under *yaml.Node
	var baseSrc []byte
	if base != nil {
		baseSrc = bytes.ReplaceAll(bytes.TrimPrefix(base, []byte("\ufeff")), []byte("\r\n"), []byte("\n"))
		var cfg yaml.Node
		if yaml.Unmarshal(baseSrc, &cfg) == nil && len(cfg.Content) > 0 {
			if l := mappingValue(cfg.Content[0], "lanes"); l != nil {
				under = mappingValue(l, name)
			}
		}
	}
	// A lane of the file that the base file also has is copied merged; one from another file only
	// when it cannot stand alone.
	merged := under != nil && (add.From == nil || len(lacks) > 0)
	switch {
	case !merged && base == nil && len(lacks) > 0:
		return nil, &EditError{Reason: ReasonNeedsBase, Problems: lacks, msg: fmt.Sprintf("lane %q is not complete without the lanes it overrides: give them with --base", name)}
	case merged && anchors(under):
		return nil, refuse(ReasonUnsupported, "lane %q of the base file is written with anchors, aliases or merge keys, so it cannot be copied here", name)
	}

	decoded, err := decodeAny(src)
	if err != nil {
		return nil, &SourceError{err}
	}
	value := asMap(asMap(decoded)["lanes"])[name]
	original := comments([]byte(strings.Join(laneLines(src, lanes, key, node, name), "\n")))
	from := alone.Lanes[name]
	if merged {
		cfg, err := decodeAny(baseSrc)
		if err != nil {
			return nil, &YAMLError{Base: true, Err: err}
		}
		value = merge(asMap(asMap(cfg)["lanes"]), asMap(asMap(decoded)["lanes"]))[name]
		both, err := Show(src, base)
		if err != nil {
			return nil, err
		}
		from = both.Lanes[name]
		var cfgRoot yaml.Node
		if err := yaml.Unmarshal(baseSrc, &cfgRoot); err != nil {
			return nil, &YAMLError{Base: true, Err: err}
		}
		original = append(original, comments([]byte(encodeLane(add.Name, under)))...)
		node = mergeNodes(under, node)
	}
	own := asMap(value)
	if own == nil {
		return nil, refuse(ReasonInvalid, "lane %q is not a mapping", name)
	}
	own = maps.Clone(own)
	delete(own, "id")
	own["enabled"] = false

	// The lane's own text, kept as it is written; where that cannot be done, or two lanes are
	// merged, it is written out again with its comments.
	var candidates [][]string
	if !merged && lanes.Style&yaml.FlowStyle == 0 {
		candidates = append(candidates, laneLines(src, lanes, key, node, add.Name))
	}
	candidates = append(candidates, strings.Split(encodeLane(add.Name, node), "\n"))
	for _, lines := range candidates {
		lines, err := switchedOff(lines, add.Name)
		if err != nil {
			continue
		}
		if got, ok := readLane(lines, add.Name); ok && sameValue(got, own) {
			return &copied{lines: lines, value: own, from: from, lost: missingFrom(original, comments([]byte(strings.Join(lines, "\n"))))}, nil
		}
	}
	return nil, refuse(ReasonUnsupported, "ynf cannot copy lane %q as it is written: copy it by hand", name)
}

// missingFrom is the comments of had that have does not hold.
func missingFrom(had, have []string) []string {
	left := map[string]int{}
	for _, c := range have {
		left[c]++
	}
	var out []string
	for _, c := range had {
		if left[c] > 0 {
			left[c]--
			continue
		}
		out = append(out, c)
	}
	return out
}

func keyText(name string) string {
	return scalarText(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, nil, false)
}

// laneLines is the text of a lane of a block mapping, under a new name and at no indentation.
func laneLines(src []byte, lanes, key, node *yaml.Node, name string) []string {
	if lanes.Style&yaml.FlowStyle != 0 {
		return strings.Split(encodeLane(name, node), "\n")
	}
	t := newText(src)
	colon := t.colon(key)
	first := t.lineOf(colon)
	lines := []string{keyText(name) + ":" + string(t.b[colon:t.lineEnd(first)])}
	for i, last := first+1, t.lastLine(key, node); i <= last; i++ {
		l := t.line(i)
		lines = append(lines, l[min(key.Column-1, indentOf(l)):])
	}
	return lines
}

// encodeLane writes a lane out from its nodes, comments included.
func encodeLane(name string, node *yaml.Node) string {
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	doc := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, node}}
	if e.Encode(doc) != nil || e.Close() != nil {
		return ""
	}
	return strings.TrimRight(b.String(), "\n")
}

// mergeNodes lays own over under as merge does, keeping the comments of both.
func mergeNodes(under, own *yaml.Node) *yaml.Node {
	if under.Kind != yaml.MappingNode || own.Kind != yaml.MappingNode {
		return own
	}
	out := *under
	out.Style = under.Style & own.Style
	out.Content = slices.Clone(under.Content)
	for i := 0; i+1 < len(own.Content); i += 2 {
		k, v := own.Content[i], own.Content[i+1]
		found := false
		for j := 0; j+1 < len(out.Content); j += 2 {
			if out.Content[j].Value != k.Value {
				continue
			}
			found = true
			was := out.Content[j+1]
			merged := mergeNodes(was, v)
			key := *k
			key.HeadComment = joinComments(out.Content[j].HeadComment, k.HeadComment)
			key.LineComment = firstComment(k.LineComment, out.Content[j].LineComment)
			out.Content[j], out.Content[j+1] = &key, merged
		}
		if !found {
			out.Content = append(out.Content, k, v)
		}
	}
	return &out
}

func joinComments(a, b string) string {
	if a == "" || a == b {
		return b
	}
	if b == "" {
		return a
	}
	return a + "\n" + b
}

func firstComment(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// switchedOff drops the lane's id and switches it off, as edits of its text.
func switchedOff(lines []string, name string) ([]string, error) {
	doc := []byte("lanes:\n" + strings.Join(indented(lines, 2), "\n") + "\n")
	no, err := ParseValue("false")
	if err != nil {
		return nil, err
	}
	for _, c := range []change{
		{Change{Op: OpUnset, Path: Pointer("lanes", name, "id")}, []string{"lanes", name, "id"}},
		{Change{Op: OpSet, Path: Pointer("lanes", name, "enabled"), Value: no}, []string{"lanes", name, "enabled"}},
	} {
		if doc, err = applyText(doc, c); err != nil {
			return nil, err
		}
	}
	out := strings.Split(strings.TrimRight(string(doc), "\n"), "\n")[1:]
	for i, l := range out {
		out[i] = l[min(2, indentOf(l)):]
	}
	return out, nil
}

func indented(lines []string, n int) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		if l != "" {
			out[i] = strings.Repeat(" ", n) + l
		}
	}
	return out
}

// readLane is what the lines of a lane read as.
func readLane(lines []string, name string) (any, bool) {
	v, err := decodeAny([]byte("lanes:\n" + strings.Join(indented(lines, 2), "\n") + "\n"))
	if err != nil {
		return nil, false
	}
	l, ok := asMap(asMap(v)["lanes"])[name]
	return l, ok
}

// insertLane puts a lane after the file's other lanes, making what the file lacks of version and
// lanes when it holds nothing.
func insertLane(src []byte, lane []string) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(src, &root); err != nil {
		return nil, refuse(ReasonUnsupported, "ynf cannot read the file: edit it by hand")
	}
	// atEnd puts the lines after everything in the file.
	atEnd := func(lines ...string) []byte {
		head := bytes.TrimRight(src, "\n")
		if len(head) > 0 {
			head = append(slices.Clone(head), '\n')
		}
		return append(slices.Clone(head), strings.Join(lines, "\n")+"\n"...)
	}
	block := func(n int) string { return strings.Join(indented(lane, n), "\n") }
	if len(root.Content) == 0 {
		return atEnd("version: 1", "lanes:", block(2)), nil
	}
	m := root.Content[0]
	if m.Kind != yaml.MappingNode || flowStyle(m) || m.Anchor != "" {
		return nil, refuse(ReasonUnsupported, "the file is not written as a plain block mapping, so a lane cannot be added here: open the file")
	}
	var key, lanes *yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "lanes" {
			key, lanes = m.Content[i], m.Content[i+1]
		}
	}
	if key == nil {
		return atEnd("lanes:", block(2)), nil
	}
	t := newText(src)
	null := lanes.Kind == yaml.ScalarNode && lanes.ShortTag() == "!!null"
	if lanes.Anchor != "" || !null && lanes.Kind != yaml.MappingNode || flowStyle(lanes) && len(lanes.Content) > 0 {
		return nil, refuse(ReasonUnsupported, "the file's lanes are not a block mapping, so a lane cannot be added here: open the file")
	}
	if null || len(lanes.Content) == 0 {
		colon := t.colon(key)
		end := t.lineEnd(t.lineOf(colon))
		if !null {
			end = t.lineEnd(t.lineOf(t.bracketEnd(t.start(lanes)) - 1))
		} else if !emptyNull(lanes) {
			end = t.lineEnd(t.lineOf(t.start(lanes)))
		}
		comment := ""
		if _, c, ok := strings.Cut(string(t.b[colon:end]), "#"); ok {
			comment = " #" + c
		}
		return t.splice(colon, end, comment+"\n"+block(2)), nil
	}
	k, v := lanes.Content[len(lanes.Content)-2], lanes.Content[len(lanes.Content)-1]
	text := "\n" + block(k.Column-1)
	if len(lanes.Content) >= 4 {
		if first := t.headStart(t.lineOf(t.offset(k)), k.Column-1); first > 0 && strings.TrimSpace(t.line(first-1)) == "" {
			text = "\n" + text
		}
	}
	end := t.lineEnd(t.lastLine(k, v))
	return t.splice(end, end, text), nil
}

// copyNotices says what the new lane takes from elsewhere that differs from the lane it copies.
func copyNotices(from, to *ShownLane, name string) []Problem {
	all := maps.Clone(from.Sources)
	if all == nil {
		all = map[string]string{}
	}
	maps.Copy(all, to.Sources)
	var out []Problem
	for _, p := range slices.Sorted(maps.Keys(all)) {
		was, is := from.Sources[p], to.Sources[p]
		keys, _ := pointerKeys(p)
		if p == "/enabled" || p == "/id" || was == SourceLane && (is == SourceLane || is == "") || is == SourceLane && was == "" ||
			was != "" && is != "" && sameValue(at(from.Effective, p), at(to.Effective, p)) {
			continue
		}
		path := Pointer(append([]string{"lanes", name}, keys...)...)
		switch {
		case is == "":
			out = append(out, Problem{NoticeInheritanceLost, path, fmt.Sprintf("the lane copied takes %s from %s: the new lane does not", jsonValue(at(from.Effective, p)), was)})
		case was == "":
			out = append(out, Problem{NoticeInheritanceGained, path, fmt.Sprintf("the new lane takes %s from %s, which the lane copied does not", jsonValue(at(to.Effective, p)), is)})
		default:
			out = append(out, Problem{NoticeInheritanceChanged, path, fmt.Sprintf("the lane copied takes %s from %s: the new lane takes %s from %s",
				jsonValue(at(from.Effective, p)), was, jsonValue(at(to.Effective, p)), is)})
		}
	}
	return out
}
