package engine

import (
	"regexp"
	"strings"
	"unicode"
)

// A run says what its change is (runner.Result's Title and Description) and ynf puts that in the
// commit subject and the pull request. It is an agent's text, so untrusted: everything here either
// bounds it or takes away what GitHub would act on (ynf #359).

const (
	maxSubject     = 72   // runes of a commit subject and pull request title
	maxDescription = 4000 // runes of the description
	recentSubjects = 20   // commits read to learn the repository's convention
)

// sep is what may stand between a closing word and what it closes.
const sep = `(?:[\s\pZ]|[:*_~\[\]()<>|"'\\\x60-])`

var (
	// conventionalRe is a Conventional Commits subject.
	conventionalRe = regexp.MustCompile(`^(?i:feat|fix|chore|docs|style|refactor|perf|test|build|ci|revert)(\([^)]*\))?!?: `)
	// htmlRe and entityRe are the starts of an HTML tag or comment (which covers ynf's own
	// markers) and of a character reference, which could spell what the other rules look for.
	htmlRe   = regexp.MustCompile(`<([A-Za-z!/?])`)
	entityRe = regexp.MustCompile(`&([#A-Za-z])`)
	// closingRe is a word GitHub closes an issue on, then only punctuation and space, then what
	// may name an issue: a reference or a URL (groups 3 and 4), or a link that opens after the
	// word and whose target may be an issue (groups 5 and 6). A link's target can be an issue
	// however its text reads; a word inside a link's text closes nothing through that link.
	closingRe = regexp.MustCompile(`(?i)(^|[^\pL\pN])(close[sd]?|fix(?:es|ed)?|resolve[sd]?)(?:` +
		`(` + sep + `*)((?:[\w.-]+/[\w.-]+)?#\d|GH-\d|https?://|www\.)|` +
		`(` + sep + `*\[` + sep + `*)((?:[^\[\]]|\[[^\[\]]*\])*\]` +
		`(?:\[|\(\s*<?[^\s)>]*(?:issues|pull|#\d|GH-\d|[%\\]))))`)
	mentionRe = regexp.MustCompile(`@([\pL\pN_])`)
	// itemRe is the start of a list item, up to its content; group 1 is a numbered item's number.
	itemRe = regexp.MustCompile(`^ {0,3}(?:[-+*]|(\d{1,9})[.)]) {1,4}`)
)

// subjects are the recent commit subjects of the commit the run started from. A repository ynf
// cannot read them from is taken to follow no convention.
func (s *step) subjects() []string {
	out, err := s.g.Subjects(s.ctx, s.mirror, s.base, recentSubjects)
	if err != nil {
		s.e.log().Warn("commit subjects", "err", err)
	}
	return out
}

// conventional reports whether most of the subjects are Conventional Commits.
func conventional(subjects []string) bool {
	n := 0
	for _, s := range subjects {
		if conventionalRe.MatchString(s) {
			n++
		}
	}
	return 2*n > len(subjects)
}

// askForText is the part of a task that asks the agent what its change is.
func askForText(subjects []string) string {
	var b strings.Builder
	b.WriteString("\n## Your final message\n\nYour change is proposed as a pull request. End your final message with its title and description, in exactly this form:\n\n")
	b.WriteString("<pr-title>…</pr-title>\n<pr-description>\n…\n</pr-description>\n\n")
	b.WriteString("The title says what the change is, on one line of at most 72 characters, written as this repository writes its commit subjects. ")
	b.WriteString("The description is short: what was wrong, what you changed, and what you did not verify. ")
	b.WriteString("Mention no user or team, and write no \"closes\", \"fixes\" or \"resolves\" before an issue.\n")
	if len(subjects) > 0 {
		b.WriteString("\nRecent commit subjects in this repository, quoted:\n\n")
		for _, s := range subjects {
			b.WriteString("> " + s + "\n")
		}
	}
	return b.String()
}

// clean drops what cannot be seen: control and format characters, the latter including the ones
// that reorder or hide text.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\u2028' || r == '\u2029':
			return '\n'
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// neutralize takes away what GitHub would act on: HTML (so no marker can be written), closing
// keywords and mentions.
func neutralize(s string) string {
	s = htmlRe.ReplaceAllString(s, "< $1")
	s = entityRe.ReplaceAllString(s, "& $1")
	s = closingRe.ReplaceAllStringFunc(s, func(found string) string {
		m := closingRe.FindStringSubmatch(found)
		space, target := m[3]+m[5], m[4]+m[6] // one pair of the two is empty
		if space == "" || strings.HasSuffix(space, ":") {
			space += " "
		}
		return m[1] + m[2] + space + "see " + target
	})
	return mentionRe.ReplaceAllString(s, "@\u200b$1") // a zero-width space: it reads the same
}

// titleLine is the first line of s that says anything, safe to publish; empty if none does.
func titleLine(s string) string {
	for l := range strings.SplitSeq(clean(s), "\n") {
		l = strings.Join(strings.Fields(strings.TrimLeft(strings.TrimSpace(l), "#")), " ")
		if says(l) {
			return neutralize(l)
		}
	}
	return ""
}

// says reports whether s has a letter or a digit: a placeholder such as "…" has neither.
func says(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
}

// cutWords cuts s to at most max runes, ending on a whole word. Only a first word longer than max
// is cut inside.
func cutWords(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	end := max
	for end > 0 && !unicode.IsSpace(r[end]) {
		end--
	}
	if end == 0 {
		return string(r[:max])
	}
	return strings.TrimRight(string(r[:end]), " \t\n,;:-–—([{")
}

// commitSubject is the subject of ynf's commit and the title of its pull request: the run's own
// title, else the task's, in the repository's convention as its recent subjects show it.
func commitSubject(lane, title, taskTitle string, subjects []string) string {
	text, prefix := titleLine(title), "chore: "
	if text == "" {
		text, prefix = titleLine(taskTitle), "chore("+lane+"): "
		if text == "" {
			text = "changes from lane " + lane
		}
	}
	if !conventional(subjects) || conventionalRe.MatchString(text) {
		prefix = ""
	}
	if len([]rune(prefix)) > maxSubject/2 {
		prefix = "chore: " // a lane name too long to be a scope
	}
	return prefix + cutWords(text, maxSubject-len([]rune(prefix)))
}

// cleanDescription is the run's description made safe to publish: empty when it says nothing.
func cleanDescription(s string) string {
	s = strings.TrimSpace(clean(s))
	if !says(s) {
		return ""
	}
	s = neutralize(s)
	if cut := cutWords(s, maxDescription); cut != s {
		s = cut + " …"
	}
	return closeFence(s)
}

// closeFence ends a code block the text leaves open, which would otherwise take in all that ynf
// writes below it. A well-formed block opened on a list item's line stays as written. Every other
// fence first loses its indentation, so that none is inside a list item: such a block ends with
// the item, and a closer written after it would open a new one.
func closeFence(s string) string {
	open, inList, blank := "", false, true
	lines := strings.Split(s, "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		t := strings.TrimLeft(l, " ")
		if open == "" {
			// A numbered item other than 1 cannot interrupt a paragraph: there it is only text,
			// and the indented fence below it is a real one. So one is taken for an item only
			// at the start, after a blank line or straight after another item or its block.
			m := itemRe.FindStringSubmatch(l)
			item := m != nil && (inList || blank || m[1] == "" || m[1] == "1")
			if item {
				if end := itemFenceEnd(lines, i, len(m[0])); end > i {
					i, inList, blank = end, true, false
					continue
				}
			}
			inList = item || inList && strings.TrimSpace(l) == ""
			blank = strings.TrimSpace(l) == ""
		}
		mark, info := fence(t)
		if len(l)-len(t) > 3 || mark == "" {
			continue
		}
		lines[i] = t
		switch {
		case open == "":
			if opens(mark, info) {
				open = mark
			}
		case closes(open, mark, info):
			open, blank = "", false
		}
	}
	s = strings.Join(lines, "\n")
	if open != "" {
		s += "\n" + open
	}
	return s
}

// itemFenceEnd is the line closing a code block opened on the list item line i, whose content
// starts at column indent; 0 if line i opens none, or the item ends before the block is closed.
func itemFenceEnd(lines []string, i, indent int) int {
	open, info := fence(lines[i][indent:])
	if open == "" || !opens(open, info) {
		return 0
	}
	for j := i + 1; j < len(lines); j++ {
		t := strings.TrimLeft(lines[j], " ")
		n := len(lines[j]) - len(t)
		if strings.TrimSpace(t) != "" && n < indent {
			return 0
		}
		if mark, info := fence(t); n <= indent+3 && mark != "" && closes(open, mark, info) {
			return j
		}
	}
	return 0
}

// fence splits a line that starts with a code fence into the fence and what follows it.
func fence(t string) (mark, info string) {
	if !strings.HasPrefix(t, "```") && !strings.HasPrefix(t, "~~~") {
		return "", ""
	}
	info = strings.TrimLeft(t, t[:1])
	return t[:len(t)-len(info)], info
}

// opens reports whether a fence opens a block: backticks after backticks are inline code.
func opens(mark, info string) bool { return mark[0] != '`' || !strings.Contains(info, "`") }

// closes reports whether a fence closes the block opened by open.
func closes(open, mark, info string) bool {
	return strings.HasPrefix(mark, open) && strings.Trim(info, " \t") == ""
}
