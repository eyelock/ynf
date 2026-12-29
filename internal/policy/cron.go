package policy

import (
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // a cron zone reads the same on a machine with no zone database

	"github.com/robfig/cron/v3"
)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// ParseCron reads an intake's cron: the standard five fields, in UTC unless a CRON_TZ=<zone>
// prefix names another zone. The schedule's Next is the first scheduled time after the one given.
func ParseCron(expr string) (cron.Schedule, error) {
	fields := strings.Fields(expr)
	loc := time.UTC
	if len(fields) > 0 {
		if zone, ok := strings.CutPrefix(fields[0], "CRON_TZ="); ok {
			// "" and "Local" load too, as UTC and as whatever this machine is set to.
			if zone == "" || zone == "Local" {
				return nil, fmt.Errorf("cron %q: CRON_TZ= needs the name of a time zone, such as Europe/London", expr)
			}
			l, err := time.LoadLocation(zone)
			if err != nil {
				return nil, fmt.Errorf("cron %q: unknown time zone %q", expr, zone)
			}
			loc, fields = l, fields[1:]
		}
	}
	// The parser reads a zone prefix of its own, which would override ours.
	if len(fields) > 0 && strings.Contains(fields[0], "TZ=") {
		return nil, fmt.Errorf("cron %q: a time zone is one CRON_TZ=<zone> before the five fields", expr)
	}
	parsed, err := cronParser.Parse(strings.Join(fields, " "))
	if err != nil {
		return nil, fmt.Errorf("cron %q: %w", expr, err)
	}
	s, ok := parsed.(*cron.SpecSchedule)
	if !ok {
		return nil, errors.New("cron: unexpected schedule")
	}
	s.Location = loc
	if s.Next(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)).IsZero() {
		return nil, fmt.Errorf("cron %q: no date ever matches it", expr)
	}
	return s, nil
}
