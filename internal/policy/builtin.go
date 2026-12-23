package policy

import (
	"fmt"
	"time"
)

// What ynf applies when neither a lane nor a defaults block says. This is the one place these
// values are written: the engine reads them through Load and the Lane methods, and Show reports
// them with the source "builtin", so the two cannot disagree.
const (
	// BuiltinExecutor is how a lane's runner is contained.
	BuiltinExecutor = "docker"
	// BuiltinAttempts is how many claims of one step there are before the item is quarantined.
	BuiltinAttempts = 3
	// BuiltinEnabled is whether a lane is switched on.
	BuiltinEnabled = true
	// BuiltinDraft is whether pull requests open as drafts.
	BuiltinDraft = true
	// BuiltinMinSample is how many decided proposals a stop condition needs before it acts.
	BuiltinMinSample = 20

	builtinRetentionDays = 90
	builtinNoCIMinutes   = 30

	// DefaultRetention is how long a lane keeps its step run folders when it does not say
	// (ADR-010).
	DefaultRetention = builtinRetentionDays * 24 * time.Hour
	// DefaultNoCIAfter is how long a proposed commit may report no check or status at all before
	// the item escalates, when a lane does not say.
	DefaultNoCIAfter = builtinNoCIMinutes * time.Minute
)

// The two durations as a lane file writes them.
var (
	builtinRetention = fmt.Sprintf("%dd", builtinRetentionDays)
	builtinNoCIAfter = fmt.Sprintf("%dm", builtinNoCIMinutes)
)
