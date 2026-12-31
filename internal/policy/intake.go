package policy

import (
	"fmt"
	"strconv"
)

// intakeProblems is every lane with an intake its kind cannot have, and the same as errors.
func (f *File) intakeProblems() (problems []Problem, errs []error) {
	for _, name := range f.Names() {
		l := f.Lanes[name]
		for i, in := range l.Intake {
			if in.Cron != "" {
				if _, err := ParseCron(in.Cron); err != nil {
					err = fmt.Errorf("lane %s: %w", name, err)
					errs = append(errs, err)
					problems = append(problems, Problem{CodeBadFormat, Pointer("lanes", name, "intake", strconv.Itoa(i), "cron"), err.Error()})
				}
			}
			// The built-in name is known here; a declared secret scanning tracker is refused where the
			// factory is read.
			if l.Kind != KindNotify && in.Tracker == "ghsecrets" {
				err := fmt.Errorf("lane %s: tracker ghsecrets: secret scanning alerts are only for a lane of kind %s", name, KindNotify)
				errs = append(errs, err)
				problems = append(problems, Problem{CodeNotAllowed, Pointer("lanes", name, "intake", strconv.Itoa(i), "tracker"), err.Error()})
			}
			if l.Kind == "adopt" && in.Tracker != "" {
				err := fmt.Errorf("lane %s: a tracker intake finds tickets, and an adopt lane takes pull requests: use github.search", name)
				errs = append(errs, err)
				problems = append(problems, Problem{CodeNotAllowed, Pointer("lanes", name, "intake", strconv.Itoa(i), "tracker"), err.Error()})
			}
		}
	}
	return problems, errs
}

// jiraSearchNote says what a jira.search intake, which is accepted and skipped, gives way to.
const jiraSearchNote = "jira.search is accepted and skipped: declare the tracker in factory.yaml with search and hits, and use {tracker: <name>, every: <duration>} (or cron in place of every)"

// Notes is what a person should know about the file's lanes, though it is valid: VendorNotes and
// each jira.search intake.
func (f *File) Notes() []Problem {
	out := f.VendorNotes()
	for _, name := range f.Names() {
		for i, in := range f.Lanes[name].Intake {
			if in.JiraSearch != "" {
				out = append(out, Problem{CodeIntakeSkipped, Pointer("lanes", name, "intake", strconv.Itoa(i), "jira.search"), jiraSearchNote})
			}
		}
	}
	return out
}
