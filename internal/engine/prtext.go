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

var (
	// conventionalRe is a Conventional Commits subject.
	conventionalRe = regexp.MustCompile(`^(?i:feat|fix|chore|docs|style|refactor|perf|test|build|ci|revert)(\([^)]*\))?!?: `)
	// htmlRe and entityRe are the starts of an HTML tag or comment (which covers ynf's own
	// markers) and of a character reference, which could spell what the other rules look for.
	htmlRe   = regexp.MustCompile(`<([A-Za-z!/?])`)
	entityRe = regexp.MustCompile(`&([#A-Za-z])`)
	// closingRe is a word GitHub closes an issue on, then only punctuation and space, then what
	// may name an issue: a reference, a URL, or a link, whose target can be one however it reads.
	closingRe = regexp.MustCompile(`(?i)(^|[^\pL\pN])(close[sd]?|fix(?:es|ed)?|resolve[sd]?)((?:[\s\pZ]|[:*_~\[\]()<>|"'\\\x60-])*)((?:[\w.-]+/[\w.-]+)?#\d|GH-\d|https?://|www\.|(?:[^\[\]]|\[[^\[\]]*\])*\][(\[])`)
	mentionRe = regexp.MustCompile(`@([\pL\pN_])`)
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
		space := m[3]
		if space == "" || strings.HasSuffix(space, ":") {
			space += " "
		}
		return m[1] + m[2] + space + "see " + m[4]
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
// writes below it. It first takes the indentation off every fence, so that none is inside a list
// item: such a block ends with the item, and a closer written after it would open a new one.
func closeFence(s string) string {
	open := ""
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		t := strings.TrimLeft(l, " ")
		if len(l)-len(t) > 3 || !strings.HasPrefix(t, "```") && !strings.HasPrefix(t, "~~~") {
			continue
		}
		lines[i] = t
		mark := t[:len(t)-len(strings.TrimLeft(t, t[:1]))]
		info := t[len(mark):]
		switch {
		case open == "":
			// Backticks after backticks are inline code, not a fence.
			if mark[0] != '`' || !strings.Contains(info, "`") {
				open = mark
			}
		case strings.HasPrefix(mark, open) && strings.Trim(info, " \t") == "":
			open = ""
		}
	}
	s = strings.Join(lines, "\n")
	if open != "" {
		s += "\n" + open
	}
	return s
}
