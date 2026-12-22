package policy

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// EditedFactory is a factory.yaml after changes, or a new one.
type EditedFactory struct {
	// Doc is the new text of the file.
	Doc     []byte
	Changed bool
	// Shown is the new file as ShowFactory reads it.
	Shown   *ShownFactory
	Notices []Problem
}

// EditFactory makes changes to a factory.yaml, all of them or none, each at a JSON Pointer from
// the root of the file. It keeps the text as Edit does, and refuses what would add a problem.
func EditFactory(doc []byte, changes []Change) (*EditedFactory, error) {
	if len(changes) == 0 {
		return nil, refuse(ReasonBadChange, "no changes given")
	}
	var list []change
	for _, c := range changes {
		keys, ok := pointerKeys(c.Path)
		switch {
		case !ok || slices.Contains(keys, ""):
			return nil, refuse(ReasonBadChange, "%q: a path is a JSON Pointer to a setting, such as /repos or /title", c.Path)
		case c.Op != OpSet && c.Op != OpUnset:
			return nil, refuse(ReasonBadChange, "%q: op is %q or %q", c.Path, OpSet, OpUnset)
		case c.Op == OpSet && c.Value == nil:
			return nil, refuse(ReasonBadChange, "%q: set needs a value", c.Path)
		case c.Op == OpUnset && c.Value != nil:
			return nil, refuse(ReasonBadChange, "%q: unset takes no value", c.Path)
		}
		list = append(list, change{c, keys})
	}
	src, restore, err := editable(doc)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(src, &root); err != nil {
		return nil, &EditError{Reason: ReasonNotYAML, msg: "not YAML: " + err.Error(), Problems: []Problem{{Code: CodeNotYAML, Message: err.Error()}}}
	}
	before, err := ShowFactory(doc)
	if err != nil {
		var y *YAMLError
		if errors.As(err, &y) {
			// The text parses but holds, for one, the same key twice.
			return nil, refuse(ReasonUnsupported, "the file cannot be read, so it cannot be edited here: %v", y.Err)
		}
		return nil, err
	}
	was, err := decodeAny(src)
	if err != nil || asMap(was) == nil {
		return nil, &EditError{Reason: ReasonInvalid, msg: "the file is not a mapping, so there is nothing to edit in it", Problems: before.Problems}
	}
	top := root.Content[0]
	for _, c := range list {
		if at := mappingValue(top, c.keys[0]); top.Anchor != "" || mappingValue(top, "<<") != nil || at != nil && anchors(at) {
			return nil, refuse(ReasonUnsupported, "%s: written with anchors, aliases or merge keys, so it cannot be edited here: open the file", c.Path)
		}
	}

	want := asMap(was)
	out, notices, err := applyChanges(src, want, list)
	if err != nil {
		return nil, err
	}
	if err := readsAs(out, want); err != nil {
		return nil, err
	}
	lost := lostComments(src, out)
	out = restore(out)
	after, err := ShowFactory(out)
	if err != nil {
		return nil, err
	}
	if bad := newProblems(before.Problems, after.Problems, list, false); len(bad) > 0 {
		return nil, refuseProblems(bad)
	}
	notices = append(notices, lostNotices(lost, list)...)
	if notices == nil {
		notices = []Problem{}
	}
	return &EditedFactory{Doc: out, Changed: !bytes.Equal(out, doc), Shown: after, Notices: notices}, nil
}

// NewFactory is the text of a new factory.yaml. title and description are left out when empty. It
// is refused when the schema would not take it.
func NewFactory(repos []string, title, description string) (*EditedFactory, error) {
	str := func(s string) string {
		return scalarText(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}, nil, false)
	}
	var b strings.Builder
	b.WriteString("version: 1\n")
	if title != "" {
		b.WriteString("title: " + str(title) + "\n")
	}
	if description != "" {
		b.WriteString("description: " + str(description) + "\n")
	}
	b.WriteString("repos:\n")
	for _, r := range repos {
		b.WriteString("  - " + str(r) + "\n")
	}
	doc := []byte(b.String())
	shown, err := ShowFactory(doc)
	if err != nil {
		return nil, refuse(ReasonBadChange, "the values given cannot be written as YAML: %v", err)
	}
	if len(shown.Problems) > 0 {
		return nil, refuseProblems(shown.Problems)
	}
	return &EditedFactory{Doc: doc, Changed: true, Shown: shown, Notices: []Problem{}}, nil
}
