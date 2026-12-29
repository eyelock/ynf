package policy

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseCronSchedules(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct{ expr, after, want string }{
		{"0 9 * * *", "2026-07-01T08:00:00Z", "2026-07-01T09:00:00Z"},
		// The machine's zone, or the time's, does not move a schedule.
		{"0 9 * * *", "2026-07-01T10:30:00+02:00", "2026-07-01T09:00:00Z"},
		{"CRON_TZ=Europe/London 0 9 * * *", "2026-07-01T00:00:00Z", "2026-07-01T08:00:00Z"},
		{"CRON_TZ=Europe/London 0 9 * * *", "2026-12-01T00:00:00Z", "2026-12-01T09:00:00Z"},
		{"30 6 * * MON-FRI", "2026-07-03T07:00:00Z", "2026-07-06T06:30:00Z"},
		// Both day fields restricted: either matches.
		{"0 0 13 * 5", "2026-07-01T00:00:00Z", "2026-07-03T00:00:00Z"},
		// A time the clocks skip is not run that day.
		{"CRON_TZ=Europe/London 30 1 * * *", "2026-03-28T02:00:00Z", "2026-03-30T00:30:00Z"},
	} {
		s, err := ParseCron(c.expr)
		if err != nil {
			t.Errorf("%q: %v", c.expr, err)
			continue
		}
		if got := s.Next(at(c.after)).UTC(); !got.Equal(at(c.want)) {
			t.Errorf("%q after %s: %s, want %s", c.expr, c.after, got.Format(time.RFC3339), c.want)
		}
	}
}

func TestParseCronRefuses(t *testing.T) {
	for expr, want := range map[string]string{
		"0 9 * *":                         "expected exactly 5 fields",
		"0 0 9 * * *":                     "expected exactly 5 fields",
		"@daily":                          "does not accept descriptors",
		"61 * * * *":                      "above maximum",
		"0 9 * * 7":                       "above maximum",
		"0 0 30 2 *":                      "no date ever matches",
		"CRON_TZ=Mars/Olympus 0 9 * * *":  "unknown time zone",
		"CRON_TZ= 0 9 * * *":              "needs the name of a time zone",
		"CRON_TZ=Local 0 9 * * *":         "needs the name of a time zone",
		"TZ=Europe/London 0 9 * * *":      "one CRON_TZ=<zone>",
		"CRON_TZ=UTC TZ=UTC 0 9 * * *":    "one CRON_TZ=<zone>",
		"CRON_TZ=UTC CRON_TZ=UTC * * * *": "one CRON_TZ=<zone>",
	} {
		if _, err := ParseCron(expr); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", expr, err, want)
		}
	}
}

func TestAnIntakeTakesOneOfEveryAndCron(t *testing.T) {
	lanes := func(source, when string) string {
		return "version: 1\nlanes: {x: {kind: originate, run: {runner: command, command: {argv: [a]}}, intake: [{" + source + when + "}], when: {converged: open_pr}}}\n"
	}
	for _, source := range []string{"github.search: q", "tracker: t", "jira.search: q"} {
		for _, when := range []string{", every: 1m", ", cron: '0 9 * * *'"} {
			if _, err := Load([]byte(lanes(source, when))); err != nil {
				t.Errorf("%s%s: %v", source, when, err)
			}
		}
		for when, want := range map[string]string{
			"":                               CodeNeedsOneOf,
			", every: 1m, cron: '0 9 * * *'": CodeNotAllowed,
			", cron: every day":              CodeBadFormat,
		} {
			_, err := Load([]byte(lanes(source, when)))
			if err == nil {
				t.Errorf("%s%s: accepted", source, when)
				continue
			}
			s := mustShow(t, lanes(source, when), "")
			t.Log(source+when, s.Problems)
			if got := codes(s.Problems); !slices.Contains(got, want) {
				t.Errorf("%s%s: %v, want %s", source, when, got, want)
			}
		}
	}
}
