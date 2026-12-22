package policy

import (
	"bytes"
	"errors"
	"io"

	"gopkg.in/yaml.v3"
)

const multiDocumentMessage = "the file holds more than one YAML document: ynf reads only the first, and cannot edit it"

// manyDocuments reports a file with anything after its first document, even a document that does
// not parse.
func manyDocuments(doc []byte) bool {
	d := yaml.NewDecoder(bytes.NewReader(doc))
	var n yaml.Node
	if d.Decode(&n) != nil {
		return false
	}
	return !errors.Is(d.Decode(&n), io.EOF)
}

// anchoredLanes is the lanes of the file that are written with anchors, aliases or merge keys: a
// lane that only a merge key brings in included. names is the lanes the file declares.
func anchoredLanes(doc []byte, names map[string]any) map[string]bool {
	out := map[string]bool{}
	var root yaml.Node
	if yaml.Unmarshal(doc, &root) != nil || len(root.Content) == 0 {
		return out
	}
	lanes := mappingValue(root.Content[0], "lanes")
	written := map[string]bool{}
	if lanes != nil && lanes.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(lanes.Content); i += 2 {
			name := lanes.Content[i].Value
			written[name] = true
			out[name] = lanes.Content[i].Anchor != "" || anchors(lanes.Content[i+1])
		}
	}
	for name := range names {
		if !written[name] {
			out[name] = true
		}
	}
	return out
}

// mappingValue is the value of key in a mapping node, or nil.
func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// anchors reports an anchor, an alias or a merge key at or under n.
func anchors(n *yaml.Node) bool {
	if n.Kind == yaml.AliasNode || n.Anchor != "" || n.Tag == "!!merge" {
		return true
	}
	for _, c := range n.Content {
		if anchors(c) {
			return true
		}
	}
	return false
}
