package policy

// Editing the text of a YAML file. yaml.v3 says where each node starts; this finds where it ends
// and splices new text in, so that every byte outside the settings changed stays as it was. The
// Node encoder never writes the file: it drops blank lines, reindents and rejoins folded text.
// Whatever this gets wrong is caught by Edit, which reads the new text back and refuses it unless
// it holds exactly what was meant.

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// yamlText is a file with LF line endings.
type yamlText struct {
	b      []byte
	starts []int // the offset each line starts at
	step   int   // the file's indentation
}

func newText(b []byte) *yamlText {
	t := &yamlText{b: b, starts: []int{0}, step: 2}
	for i, c := range b {
		if c == '\n' && i+1 < len(b) {
			t.starts = append(t.starts, i+1)
		}
	}
	return t
}

func (t *yamlText) lineStart(line int) int {
	if line >= len(t.starts) {
		return len(t.b)
	}
	return t.starts[line]
}

// lineEnd is the offset of the newline that ends a line, or the end of the file.
func (t *yamlText) lineEnd(line int) int {
	if i := bytes.IndexByte(t.b[t.lineStart(line):], '\n'); i >= 0 {
		return t.lineStart(line) + i
	}
	return len(t.b)
}

func (t *yamlText) lineOf(off int) int {
	i, found := slices.BinarySearch(t.starts, off)
	if found {
		return i
	}
	return i - 1
}

func (t *yamlText) line(i int) string { return string(t.b[t.lineStart(i):t.lineEnd(i)]) }

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// offset is where a node starts. yaml.v3 counts columns in characters, from 1.
func (t *yamlText) offset(n *yaml.Node) int {
	off := t.lineStart(n.Line - 1)
	for i := 1; i < n.Column && off < len(t.b); i++ {
		_, size := utf8.DecodeRune(t.b[off:])
		off += size
	}
	return off
}

// start is where a node's value starts, after any anchor or tag.
func (t *yamlText) start(n *yaml.Node) int {
	off := t.offset(n)
	for off < len(t.b) && (t.b[off] == '&' || t.b[off] == '!') {
		for off < len(t.b) && !isSpace(t.b[off]) {
			off++
		}
		for off < len(t.b) && isSpace(t.b[off]) {
			off++
		}
	}
	return off
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

func flowStyle(n *yaml.Node) bool {
	return (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode) && n.Style&yaml.FlowStyle != 0
}

func blockCollection(n *yaml.Node) bool {
	return (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode) && n.Style&yaml.FlowStyle == 0
}

// emptyNull is a key with nothing written after it.
func emptyNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Value == "" && n.Style == 0 && n.ShortTag() == "!!null"
}

func (t *yamlText) quotedEnd(start int) int {
	q := t.b[start]
	for i := start + 1; i < len(t.b); i++ {
		switch {
		case q == '"' && t.b[i] == '\\':
			i++
		case t.b[i] == q:
			if q == '\'' && i+1 < len(t.b) && t.b[i+1] == q {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(t.b)
}

func (t *yamlText) bracketEnd(start int) int {
	depth := 0
	prev := byte('[')
	for i := start; i < len(t.b); i++ {
		switch c := t.b[i]; {
		case (c == '"' || c == '\'') && strings.IndexByte("[{,:", prev) >= 0:
			i = t.quotedEnd(i) - 1
		case c == '#' && i > 0 && isSpace(t.b[i-1]):
			i = t.lineEnd(t.lineOf(i))
			continue
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		if !isSpace(t.b[i]) {
			prev = t.b[i]
		}
	}
	return len(t.b)
}

// plainOnLine is where a plain scalar ends on the line it is on.
func (t *yamlText) plainOnLine(start int, flow bool) int {
	i := start
	for ; i < len(t.b); i++ {
		c := t.b[i]
		next := byte('\n')
		if i+1 < len(t.b) {
			next = t.b[i+1]
		}
		if c == '\n' || flow && strings.IndexByte(",[]{}", c) >= 0 ||
			c == '#' && i > start && isSpace(t.b[i-1]) ||
			c == ':' && (isSpace(next) || flow && strings.IndexByte(",]}", next) >= 0) {
			break
		}
	}
	for i > start && isSpace(t.b[i-1]) {
		i--
	}
	return i
}

// blockScalarEnd is where a | or > scalar whose header is at start ends.
func (t *yamlText) blockScalarEnd(start int) int {
	header := t.lineOf(start)
	outer, inner, end := indentOf(t.line(header)), 0, t.lineEnd(header)
	for i := header + 1; i < len(t.starts); i++ {
		l := t.line(i)
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := indentOf(l)
		if inner == 0 {
			if n <= outer {
				break
			}
			inner = n
		}
		if n < inner {
			break
		}
		end = t.lineEnd(i)
	}
	return end
}

// valueEnd is where the text of a value that is not a block collection ends. indent is the
// indentation of its key, and flow says it is inside [] or {}.
func (t *yamlText) valueEnd(n *yaml.Node, indent int, flow bool) int {
	start := t.start(n)
	switch {
	case emptyNull(n):
		return start
	case n.Kind == yaml.AliasNode:
		return start + 1 + len(n.Value)
	case flowStyle(n):
		return t.bracketEnd(start)
	case n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return t.blockScalarEnd(start)
	case n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0:
		return t.quotedEnd(start)
	}
	end := t.plainOnLine(start, flow)
	if flow || t.lineEnd(t.lineOf(start)) != end {
		return end
	}
	// A plain scalar goes on over the deeper lines below it.
	for i := t.lineOf(start) + 1; i < len(t.starts); i++ {
		l := t.line(i)
		trimmed := strings.TrimSpace(l)
		if trimmed == "" {
			continue
		}
		if indentOf(l) <= indent || strings.HasPrefix(trimmed, "#") {
			break
		}
		end = t.plainOnLine(t.lineStart(i)+indentOf(l), false)
	}
	return end
}

// lastLine is the last line of the entry whose key is k: its value, and the deeper comments that
// follow it directly.
func (t *yamlText) lastLine(k, v *yaml.Node) int {
	key := t.lineOf(t.offset(k))
	indent := k.Column - 1
	end, blank := key, false
	for i := key + 1; i < len(t.starts); i++ {
		l := t.line(i)
		trimmed := strings.TrimSpace(l)
		if trimmed == "" {
			blank = true
			continue
		}
		n := indentOf(l)
		if n < indent || n == indent && (v.Kind != yaml.SequenceNode || !strings.HasPrefix(trimmed, "-")) {
			break
		}
		if strings.HasPrefix(trimmed, "#") {
			if !blank {
				end = i
			}
			continue
		}
		end, blank = i, false
	}
	// A block scalar may hold blank lines and lines that look like comments.
	var scalars func(n *yaml.Node)
	scalars = func(n *yaml.Node) {
		if n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			end = max(end, t.lineOf(t.blockScalarEnd(t.start(n))))
		}
		for _, c := range n.Content {
			scalars(c)
		}
	}
	scalars(v)
	if !blockCollection(v) && !emptyNull(v) {
		end = max(end, t.lineOf(t.valueEnd(v, indent, false)-1))
	}
	return end
}

// colon is the offset after the ':' of a key.
func (t *yamlText) colon(k *yaml.Node) int {
	i := t.start(k)
	if k.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
		i = t.quotedEnd(i)
	}
	for ; i < len(t.b); i++ {
		if t.b[i] == ':' && (k.Style != 0 || i+1 >= len(t.b) || isSpace(t.b[i+1])) {
			return i + 1
		}
	}
	return len(t.b)
}

// keyComment is the comment after a key on its line, with a space before it, or nothing.
func (t *yamlText) keyComment(colon int) string {
	rest := strings.TrimSpace(string(t.b[colon:t.lineEnd(t.lineOf(colon))]))
	if strings.HasPrefix(rest, "#") {
		return " " + rest
	}
	return ""
}

func (t *yamlText) splice(start, end int, with string) []byte {
	return slices.Concat(t.b[:start], []byte(with), t.b[end:])
}

// comments is every comment of a file. yaml.v3 does not keep all of those inside [] and {}, so
// the text is read: a # after a space, outside quotes and block scalars.
func comments(doc []byte) []string {
	t := newText(doc)
	// The lines of block scalars, where # is text.
	inBlock := map[int]bool{}
	var root yaml.Node
	_ = yaml.Unmarshal(doc, &root)
	var scalars func(n *yaml.Node)
	scalars = func(n *yaml.Node) {
		if n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			start := t.start(n)
			for i, last := t.lineOf(start)+1, t.lineOf(t.blockScalarEnd(start)); i <= last; i++ {
				inBlock[i] = true
			}
		}
		for _, c := range n.Content {
			scalars(c)
		}
	}
	scalars(&root)

	var out []string
	prev := byte('\n') // the last character that is not a space
	for i := 0; i < len(t.b); i++ {
		c := t.b[i]
		if line := t.lineOf(i); inBlock[line] {
			i = t.lineEnd(line)
			prev = '\n'
			continue
		}
		switch {
		case (c == '"' || c == '\'') && strings.IndexByte("\n[{,:-?", prev) >= 0:
			i = t.quotedEnd(i) - 1
		case c == '#' && (i == 0 || isSpace(t.b[i-1])):
			end := t.lineEnd(t.lineOf(i))
			out = append(out, strings.TrimSpace(string(t.b[i:end])))
			i = end
			c = '\n'
		}
		if c == '\n' || !isSpace(c) {
			prev = c
		}
	}
	return out
}

// ---- writing values ----

// plainSafe reports a string that reads back as itself when written without quotes.
func plainSafe(s string, flow bool) bool {
	if s == "" || s != strings.TrimSpace(s) || strings.ContainsAny(s, "\n\t\r") || strings.Contains(s, " #") ||
		flow && strings.ContainsAny(s, ",[]{}:") {
		return false
	}
	var v map[string]any
	if yaml.Unmarshal([]byte("v: "+s), &v) != nil {
		return false
	}
	got, ok := v["v"].(string)
	return ok && got == s
}

func doubleQuoted(s string) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s) // a string always encodes, and JSON's escapes are YAML's
	return strings.TrimSuffix(b.String(), "\n")
}

// scalarText writes a scalar, in the quotes like had when it can.
func scalarText(n, like *yaml.Node, flow bool) string {
	if n.ShortTag() != "!!str" {
		if n.ShortTag() == "!!null" {
			return "null"
		}
		return n.Value
	}
	s := n.Value
	if like != nil && like.Kind == yaml.ScalarNode {
		switch {
		case like.Style&yaml.SingleQuotedStyle != 0 && !strings.ContainsAny(s, "\n\t\r"):
			return "'" + strings.ReplaceAll(s, "'", "''") + "'"
		case like.Style&yaml.DoubleQuotedStyle != 0:
			return doubleQuoted(s)
		}
	}
	if plainSafe(s, flow) {
		return s
	}
	return doubleQuoted(s)
}

// flowText writes a value on one line.
func flowText(n, like *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		var parts []string
		for i := 0; i+1 < len(n.Content); i += 2 {
			parts = append(parts, scalarText(n.Content[i], nil, true)+": "+flowText(n.Content[i+1], nil))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case yaml.SequenceNode:
		var parts []string
		for i, c := range n.Content {
			var l *yaml.Node
			if like != nil && like.Kind == yaml.SequenceNode && len(like.Content) > 0 {
				l = like.Content[min(i, len(like.Content)-1)]
			}
			parts = append(parts, flowText(c, l))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return scalarText(n, like, true)
}

func filled(n *yaml.Node) bool {
	return (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode) && len(n.Content) > 0
}

// entryLines writes "key: value" at an indentation, as block mappings and, for lists of simple
// values, lists on one line.
func (t *yamlText) entryLines(key string, v *yaml.Node, indent int) []string {
	head := strings.Repeat(" ", indent) + scalarText(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, nil, false) + ":"
	if filled(v) && (v.Kind == yaml.MappingNode || slices.ContainsFunc(v.Content, filled)) {
		return append([]string{head}, t.blockLines(v, indent+t.step, nil)...)
	}
	if v.Kind == yaml.ScalarNode {
		return []string{head + " " + scalarText(v, nil, false)}
	}
	return []string{head + " " + flowText(v, nil)}
}

// blockLines writes a filled mapping or list in block style, following old's quoting and the style
// of its list items.
func (t *yamlText) blockLines(n *yaml.Node, indent int, old *yaml.Node) []string {
	pad := strings.Repeat(" ", indent)
	var out []string
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			out = append(out, t.entryLines(n.Content[i].Value, n.Content[i+1], indent)...)
		}
		return out
	}
	for i, c := range n.Content {
		var like *yaml.Node
		if old != nil && old.Kind == yaml.SequenceNode && len(old.Content) > 0 {
			like = old.Content[min(i, len(old.Content)-1)]
		}
		switch {
		case c.Kind == yaml.MappingNode && len(c.Content) > 0 && (like == nil || !flowStyle(like)):
			for j := 0; j+1 < len(c.Content); j += 2 {
				lines := t.entryLines(c.Content[j].Value, c.Content[j+1], indent+2)
				if like != nil && like.Kind == yaml.MappingNode && c.Content[j+1].Kind == yaml.ScalarNode {
					if was := mappingValue(like, c.Content[j].Value); was != nil {
						lines = []string{pad + "  " + c.Content[j].Value + ": " + scalarText(c.Content[j+1], was, false)}
					}
				}
				if j == 0 {
					lines[0] = pad + "- " + lines[0][indent+2:]
				}
				out = append(out, lines...)
			}
		default:
			if c.Kind == yaml.ScalarNode {
				out = append(out, pad+"- "+scalarText(c, like, false))
				continue
			}
			out = append(out, pad+"- "+flowText(c, like))
		}
	}
	return out
}

// ---- the three edits ----

// replace gives the key k, whose value is v, the value new. inFlow says k is inside {}.
func (t *yamlText) replace(k, v, new *yaml.Node, inFlow bool) []byte {
	indent := k.Column - 1
	colon := t.colon(k)
	switch {
	case emptyNull(v):
		if !inFlow && new.Kind == yaml.MappingNode && len(new.Content) > 0 {
			end := t.lineEnd(t.lineOf(colon))
			return t.splice(end, end, "\n"+strings.Join(t.blockLines(new, indent+t.step, nil), "\n"))
		}
		return t.splice(colon, colon, " "+flowText(new, nil))
	case blockCollection(v):
		end := t.lineEnd(t.lastLine(k, v))
		if new.Kind == v.Kind && len(new.Content) > 0 {
			start := t.lineStart(t.lineOf(colon) + 1)
			return t.splice(start, end, strings.Join(t.blockLines(new, v.Column-1, v), "\n"))
		}
		return t.splice(colon, end, " "+flowText(new, nil)+t.keyComment(colon))
	}
	text := flowText(new, v)
	if new.Kind == yaml.ScalarNode {
		text = scalarText(new, v, inFlow)
	}
	start := t.start(v)
	end := t.valueEnd(v, indent, inFlow)
	if v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		header := strings.TrimSpace(string(t.b[start:t.lineEnd(t.lineOf(start))]))
		if _, c, ok := strings.Cut(header, "#"); ok {
			text += " #" + c
		}
	}
	if v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null" && !inFlow && new.Kind == yaml.MappingNode && len(new.Content) > 0 {
		line := t.lineEnd(t.lineOf(start))
		rest := strings.TrimRight(string(t.b[end:line]), " ")
		return t.splice(colon, line, rest+"\n"+strings.Join(t.blockLines(new, indent+t.step, nil), "\n"))
	}
	return t.splice(start, end, text)
}

// insert adds key to the mapping m, which is the value of parent (nil for the whole file).
func (t *yamlText) insert(parent, m *yaml.Node, key string, v *yaml.Node) []byte {
	lanes := parent != nil && parent.Value == "lanes" && parent.Column == 1
	if flowStyle(m) {
		entry := scalarText(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, nil, true) + ": " + flowText(v, nil)
		start := t.start(m)
		if len(m.Content) == 0 {
			if lanes {
				colon := t.colon(parent)
				end := t.lineEnd(t.lineOf(t.bracketEnd(start) - 1))
				rest := strings.TrimRight(string(t.b[t.bracketEnd(start):end]), " ")
				return t.splice(colon, end, rest+"\n"+strings.Join(t.entryLines(key, v, t.step), "\n"))
			}
			return t.splice(start, t.bracketEnd(start), "{"+entry+"}")
		}
		last := m.Content[len(m.Content)-1]
		end := t.valueEnd(last, m.Content[len(m.Content)-2].Column-1, true)
		return t.splice(end, end, ", "+entry)
	}
	k, last := m.Content[len(m.Content)-2], m.Content[len(m.Content)-1]
	lines := t.entryLines(key, v, k.Column-1)
	if v.Kind == yaml.MappingNode && flowSiblings(m) {
		lines = []string{strings.Repeat(" ", k.Column-1) + scalarText(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, nil, false) + ": " + flowText(v, nil)}
	}
	if len(lines) == 1 {
		lines[0] = align(t, m, lines[0])
	}
	if parent == nil && key == "defaults" {
		// Above the lanes, and above the comments that head them.
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == "lanes" {
				line := t.headStart(t.lineOf(t.offset(m.Content[i])), m.Content[i].Column-1)
				at := t.lineStart(line)
				return t.splice(at, at, strings.Join(lines, "\n")+"\n\n")
			}
		}
	}
	text := "\n" + strings.Join(lines, "\n")
	if lanes && len(m.Content) >= 4 {
		if first := t.headStart(t.lineOf(t.offset(k)), k.Column-1); first > 0 && strings.TrimSpace(t.line(first-1)) == "" {
			text = "\n" + text
		}
	}
	end := t.lineEnd(t.lastLine(k, last))
	return t.splice(end, end, text)
}

// flowSiblings reports a mapping whose mappings are all written on one line, with {}.
func flowSiblings(m *yaml.Node) bool {
	n := 0
	for i := 1; i < len(m.Content); i += 2 {
		if v := m.Content[i]; v.Kind == yaml.MappingNode {
			if !flowStyle(v) {
				return false
			}
			n++
		}
	}
	return n > 1
}

// align pads a new "key: value" line to the column the other values of m are aligned at, if they
// are.
func align(t *yamlText, m *yaml.Node, line string) string {
	col, padded := 0, false
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if v.Line != k.Line || col != 0 && v.Column != col {
			return line
		}
		col = v.Column
		colon := t.colon(k)
		padded = padded || t.start(v)-colon > 1
	}
	head, value, ok := strings.Cut(line, ": ")
	if !ok || !padded || len(m.Content) < 4 || len(head)+2 > col-1 {
		return line
	}
	return head + ":" + strings.Repeat(" ", col-2-len(head)) + value
}

// headStart is the first line of the comment block directly above a line, or the line itself.
func (t *yamlText) headStart(line, indent int) int {
	for line > 0 {
		l := t.line(line - 1)
		if !strings.HasPrefix(strings.TrimSpace(l), "#") || indentOf(l) != indent {
			break
		}
		line--
	}
	return line
}

// remove takes the i-th entry out of the mapping m, which is the value of parent. A block of the
// file, such as a lane, goes with the blank line that set it apart, and a lane (headed) with the
// comments above it.
func (t *yamlText) remove(parent, m *yaml.Node, i int, headed bool) []byte {
	k, v := m.Content[i], m.Content[i+1]
	only := len(m.Content) == 2
	if flowStyle(m) {
		open := t.start(m)
		if only {
			return t.splice(open+1, t.bracketEnd(open)-1, "")
		}
		start, end := t.offset(k), t.valueEnd(v, k.Column-1, true)
		if emptyNull(v) {
			end = t.colon(k)
		}
		j := end
		for j < len(t.b) && isSpace(t.b[j]) {
			j++
		}
		if j < len(t.b) && t.b[j] == ',' && i+2 < len(m.Content) {
			end = t.offset(m.Content[i+2])
		} else {
			prev := m.Content[i-1]
			start = t.valueEnd(prev, m.Content[i-2].Column-1, true)
		}
		return t.splice(start, end, "")
	}
	first, last := t.lineOf(t.offset(k)), t.lastLine(k, v)
	if only && parent != nil {
		colon := t.colon(parent)
		return t.splice(colon, t.lineEnd(last), " {}"+t.keyComment(colon))
	}
	if headed || parent == nil {
		if headed {
			first = t.headStart(first, k.Column-1)
		}
		blankAfter := last+1 >= len(t.starts) || strings.TrimSpace(t.line(last+1)) == ""
		switch {
		case first > 0 && strings.TrimSpace(t.line(first-1)) == "" && blankAfter:
			first--
		case first > 0 && parent != nil && t.lineOf(t.offset(parent)) == first-1 && blankAfter && last+1 < len(t.starts):
			last++
		}
	}
	return t.splice(t.lineStart(first), t.lineStart(last+1), "")
}
