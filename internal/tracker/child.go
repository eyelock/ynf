package tracker

import (
	"fmt"
	"os"

	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/telemetry"
)

// ChildEnv is the environment of a process ynf starts to reach a tracker: PATH, HOME, the run's
// session when ynf has one, and the named variables that are set. Nothing else of ynf's
// environment, so the process cannot read ynf's forge token.
func ChildEnv(names []string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	env = append(env, telemetry.ChildSessionResource()...)
	for _, name := range names {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// ParseCompletion reads a configured tracker's done and recheck_after. checks is whether its
// tickets say when the signal was last checked, which only done: cleared uses.
func ParseCompletion(done, recheckAfter string, checks bool) (Completion, error) {
	switch done {
	case "", "merged":
		if recheckAfter != "" || checks {
			return Completion{}, fmt.Errorf("recheck_after and checked_at go with done: cleared")
		}
		return Completion{}, nil
	case "cleared":
	default:
		return Completion{}, fmt.Errorf("done is %q, want merged or cleared", done)
	}
	out := Completion{Cleared: true, RecheckAfter: DefaultRecheckAfter, ReportsCheckedAt: checks}
	if recheckAfter != "" {
		d, err := policy.ParseDuration(recheckAfter)
		if err != nil || d < 0 {
			return out, fmt.Errorf("recheck_after %q is not a duration", recheckAfter)
		}
		out.RecheckAfter = d
	}
	return out, nil
}
