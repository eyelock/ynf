package policy

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Problem is one thing wrong with a file, one thing not checked, or one note about a lane: a
// stable code, a JSON Pointer path and a message for a person. An empty path is the file as a
// whole. A client matches Code, never Message, which may change or be translated.
type Problem struct {
	// Code is stable and documented: match on it, never on Message.
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

// The codes of problems. They are part of what ynf prints: only ever added to, and documented in
// docs/reference/cli.md.
const (
	CodeMissing           = "missing"
	CodeUnknownKey        = "unknown_key"
	CodeWrongType         = "wrong_type"
	CodeWrongValue        = "wrong_value"
	CodeBadFormat         = "bad_format"
	CodeOutOfRange        = "out_of_range"
	CodeTooFew            = "too_few"
	CodeDuplicate         = "duplicate"
	CodeNotAllowed        = "not_allowed"
	CodeBadName           = "bad_name"
	CodeNeedsOneOf        = "needs_one_of"
	CodeBadPin            = "bad_pin"
	CodeUnresolvableFocus = "unresolvable_focus"
	// CodeVendorUnnamed is a lane with run.ynh.vendors and no vendor of its own, neither on the
	// lane nor in defaults.ynh.
	CodeVendorUnnamed = "vendor_unnamed"
	// CodeVendorUnlisted is a lane whose own vendor is not in its run.ynh.vendors.
	CodeVendorUnlisted = "vendor_unlisted"
	// CodeBadGuard is a guards.eligible that does not compile to a boolean.
	CodeBadGuard          = "bad_guard"
	CodeNotAMapping       = "not_a_mapping"
	CodeBaseNotAMapping   = "base_not_a_mapping"
	CodeMultiDocument     = "multiple_documents"
	CodeBaseMultiDocument = "base_multiple_documents"
	CodeNotYAML           = "not_yaml"
	CodeInvalid           = "invalid"
)

// The codes of what was not checked.
const (
	CodeBaseNotGiven         = "base_not_given"
	CodePinnedRefNotRead     = "pinned_ref_not_read"
	CodeHarnessNotRead       = "harness_not_read"
	CodeServicesNotContacted = "services_not_contacted"
)

// CodeNameNotChecked is not checked: whether the base file, not given, has a lane of the name a
// new lane takes.
const CodeNameNotChecked = "name_not_checked"

// The codes of notes on a lane.
const (
	CodeVendorNotSet = "vendor_not_set"
	CodeRunnerNotSet = "runner_not_set"
	CodeUsesAnchors  = "uses_anchors"
	// CodeIntakeSkipped is an intake ynf accepts and does not look at.
	CodeIntakeSkipped = "intake_skipped"
	// CodeEscalationUnreached is a lane whose escalations would reach nobody.
	CodeEscalationUnreached = "escalation_unreached"
)

// CodeIncompleteLane is not checked: a lane that lacks settings, without the base file.
const CodeIncompleteLane = "incomplete_lane"

// The codes of an edit's notices.
const (
	NoticeCommentLost        = "comment_lost"
	NoticeInheritanceLost    = "inheritance_lost"
	NoticeInheritanceGained  = "inheritance_gained"
	NoticeInheritanceChanged = "inheritance_changed"
	NoticeBaseLaneReturns    = "base_lane_returns"
	NoticeBaseUnknown        = "base_unknown"
	NoticeNothingToUnset     = "nothing_to_unset"
)

// Codes is every code ynf prints in problems, not_checked, notes and notices.
var Codes = []string{
	CodeMissing, CodeUnknownKey, CodeWrongType, CodeWrongValue, CodeBadFormat, CodeOutOfRange, CodeTooFew,
	CodeDuplicate, CodeNotAllowed, CodeBadName, CodeNeedsOneOf, CodeBadPin, CodeUnresolvableFocus,
	CodeVendorUnnamed, CodeVendorUnlisted, CodeBadGuard,
	CodeNotAMapping, CodeBaseNotAMapping, CodeMultiDocument, CodeBaseMultiDocument, CodeNotYAML, CodeInvalid,
	CodeBaseNotGiven, CodePinnedRefNotRead, CodeHarnessNotRead, CodeServicesNotContacted, CodeNameNotChecked,
	CodeVendorNotSet, CodeRunnerNotSet, CodeUsesAnchors, CodeIncompleteLane,
	NoticeCommentLost, NoticeInheritanceLost, NoticeInheritanceGained, NoticeInheritanceChanged,
	NoticeBaseLaneReturns, NoticeBaseUnknown, NoticeNothingToUnset,
}

// codeFor is the code of a validator's complaint about one value.
func codeFor(k jsonschema.ErrorKind) string {
	switch k.(type) {
	case *kind.Type:
		return CodeWrongType
	case *kind.Enum, *kind.Const:
		return CodeWrongValue
	case *kind.Pattern, *kind.Format:
		return CodeBadFormat
	case *kind.Minimum, *kind.Maximum, *kind.ExclusiveMinimum, *kind.ExclusiveMaximum:
		return CodeOutOfRange
	case *kind.MinLength, *kind.MinItems, *kind.MinProperties:
		return CodeTooFew
	case *kind.UniqueItems:
		return CodeDuplicate
	case *kind.Not:
		return CodeNotAllowed
	}
	return CodeInvalid
}

// InvalidError is a file that breaks its schema or ynf's own rules for it: the message as a person
// reads it, and the same problems one by one.
type InvalidError struct {
	msg      string
	Problems []Problem
}

func (e *InvalidError) Error() string { return e.msg }

// Pointer is the JSON Pointer (RFC 6901) for the keys from the document's root.
func Pointer(keys ...string) string {
	var b strings.Builder
	for _, k := range keys {
		b.WriteByte('/')
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1"))
	}
	return b.String()
}

// schemaProblems turns a validator's tree of errors into one problem per setting at fault.
func schemaProblems(err error) []Problem {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return []Problem{{Code: CodeInvalid, Message: err.Error()}}
	}
	out := walkProblems(ve, message.NewPrinter(language.English))
	slices.SortStableFunc(out, func(a, b Problem) int { return strings.Compare(a.Path, b.Path) })
	return slices.Compact(out)
}

func walkProblems(e *jsonschema.ValidationError, p *message.Printer) []Problem {
	at := Pointer(e.InstanceLocation...)
	child := func(name string) string { return at + Pointer(name) }
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		var out []Problem
		for _, m := range k.Missing {
			out = append(out, Problem{CodeMissing, child(m), "required, and missing"})
		}
		return out
	case *kind.AdditionalProperties:
		var out []Problem
		for _, name := range k.Properties {
			out = append(out, Problem{CodeUnknownKey, child(name), "not a known setting"})
		}
		return out
	case *kind.FalseSchema:
		return []Problem{{CodeNotAllowed, at, "not allowed here"}}
	case *kind.PropertyNames:
		return []Problem{{CodeBadName, child(k.Property), "not a usable name"}}
	case *kind.OneOf, *kind.AnyOf:
		if len(e.Causes) > 0 {
			return closest(e, p)
		}
	}
	if len(e.Causes) == 0 {
		return []Problem{{codeFor(e.ErrorKind), at, e.ErrorKind.LocalizedString(p)}}
	}
	var out []Problem
	for _, c := range e.Causes {
		out = append(out, walkProblems(c, p)...)
	}
	return out
}

// closest reports a value that matches none of the schema's alternatives. When every alternative
// only asks for settings that are missing, it names them all; otherwise it reports the
// alternative the value comes nearest to, rather than every complaint of every one.
func closest(e *jsonschema.ValidationError, p *message.Printer) []Problem {
	var needs []string
	var best []Problem
	bestScore := -1
	for _, c := range e.Causes {
		if names, ok := onlyMissing(c, len(e.InstanceLocation)); ok {
			needs = append(needs, strings.Join(names, " and "))
		}
		got := walkProblems(c, p)
		score := len(got)
		if wrongType(c, len(e.InstanceLocation)) {
			score += 1000
		}
		if bestScore < 0 || score < bestScore {
			best, bestScore = got, score
		}
	}
	if len(needs) == len(e.Causes) && len(needs) > 1 {
		return []Problem{{CodeNeedsOneOf, Pointer(e.InstanceLocation...), "needs one of: " + strings.Join(needs, "; ")}}
	}
	return best
}

// onlyMissing is the names an alternative asks for when its only complaint is that the value at
// depth lacks them. Settings any one of which would do are named together, in brackets.
func onlyMissing(e *jsonschema.ValidationError, depth int) ([]string, bool) {
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		if len(e.InstanceLocation) == depth {
			names := make([]string, len(k.Missing))
			for i, m := range k.Missing {
				names[i] = strconv.Quote(m)
			}
			return names, true
		}
	case *kind.AnyOf:
		var either []string
		for _, c := range e.Causes {
			names, ok := onlyMissing(c, depth)
			if !ok {
				return nil, false
			}
			either = append(either, strings.Join(names, " and "))
		}
		if len(either) > 1 {
			return []string{"(" + strings.Join(either, " or ") + ")"}, true
		}
	}
	var all []string
	for _, c := range e.Causes {
		names, ok := onlyMissing(c, depth)
		if !ok {
			return nil, false
		}
		all = append(all, names...)
	}
	return all, len(all) > 0
}

// wrongType reports an alternative that the value at depth is not even the kind of: another type,
// or none of a list of words.
func wrongType(e *jsonschema.ValidationError, depth int) bool {
	switch e.ErrorKind.(type) {
	case *kind.Type, *kind.Enum:
		if len(e.InstanceLocation) == depth {
			return true
		}
	}
	return len(e.Causes) == 1 && wrongType(e.Causes[0], depth)
}
