package engine

import (
	"context"
	"fmt"

	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/tracker"
	"github.com/eyelock/ynf/internal/tracker/codescan"
	"github.com/eyelock/ynf/internal/tracker/ghdeps"
	"github.com/eyelock/ynf/internal/tracker/ghissues"
	"github.com/eyelock/ynf/internal/tracker/ghsecrets"
)

// ghSource is a tracker with provider: github: a source of work on a repository's own forge. It
// has no host of its own, and a tracker is made for whichever forge a repository is on.
type ghSource struct {
	source string
	what   string // what it reads, for a person
	takes  tracker.Takes
	// make is the tracker on the forge at host, or false when the forge cannot serve it.
	make func(host string, fg forge.Forge) (checkedSource, bool)
}

// checkedSource is a GitHub source's tracker: it can say whether a repository can be read.
type checkedSource interface {
	tracker.Tracker
	Check(ctx context.Context, repo string) error
}

func codeScanSource(c codescan.Config) *ghSource {
	return &ghSource{source: codescan.Source, what: "code scanning alerts", make: func(host string, fg forge.Forge) (checkedSource, bool) {
		f, ok := fg.(codescan.Forge)
		if !ok {
			return nil, false
		}
		return codescan.New(c, host, f), true
	}}
}

func depsSource(c ghdeps.Config) *ghSource {
	return &ghSource{source: ghdeps.Source, what: "Dependabot alerts", make: func(host string, fg forge.Forge) (checkedSource, bool) {
		f, ok := fg.(forge.DependencyScanner)
		if !ok {
			return nil, false
		}
		return ghdeps.New(c, host, f), true
	}}
}

func secretsSource() *ghSource {
	return &ghSource{source: ghsecrets.Source, what: "secret scanning alerts", make: func(host string, fg forge.Forge) (checkedSource, bool) {
		f, ok := fg.(forge.SecretScanner)
		if !ok {
			return nil, false
		}
		return ghsecrets.New(host, f), true
	}}
}

func issuesSource(c ghissues.Config) *ghSource {
	return &ghSource{source: ghissues.Source, what: "issues", takes: tracker.Takes{Comments: true, Labels: true},
		make: func(_ string, fg forge.Forge) (checkedSource, bool) {
			f, ok := fg.(ghissues.Forge)
			if !ok {
				return nil, false
			}
			return ghissues.New(c, f), true
		}}
}

// parseSource reads a factory.yaml tracker with provider: github.
func parseSource(m map[string]any) (*ghSource, error) {
	switch s, _ := m["source"].(string); s {
	case codescan.Source:
		c, err := codescan.Parse(m)
		return codeScanSource(c), err
	case ghdeps.Source:
		c, err := ghdeps.Parse(m)
		return depsSource(c), err
	case ghsecrets.Source:
		if len(m) > 2 {
			return nil, fmt.Errorf("a github %s tracker has no settings", s)
		}
		return secretsSource(), nil
	case ghissues.Source:
		c, err := ghissues.Parse(m)
		return issuesSource(c), err
	default:
		return nil, fmt.Errorf("source %q: a github tracker's source is %s, %s, %s or %s", s, codescan.Source, ghdeps.Source, ghsecrets.Source, ghissues.Source)
	}
}

// builtinSource is the tracker a lane can use without declaring it, or nil.
func builtinSource(name string) *ghSource {
	switch name {
	case codescan.Name:
		return codeScanSource(codescan.Default())
	case ghdeps.Name:
		return depsSource(ghdeps.Default())
	case ghsecrets.Name:
		return secretsSource()
	}
	return nil
}

// alertKey is what an alert job's key says by itself: the source it is from, that source's
// built-in tracker, and the owner/name of its repository. ok is false for any other key.
func alertKey(key string) (source, builtin, repo string, ok bool) {
	switch {
	case codescan.IsKey(key):
		repo, _ = codescan.Repo(key)
		return codescan.Source, codescan.Name, repo, true
	case ghdeps.IsKey(key):
		repo, _ = ghdeps.Repo(key)
		return ghdeps.Source, ghdeps.Name, repo, true
	case ghsecrets.IsKey(key):
		repo, _ = ghsecrets.Repo(key)
		return ghsecrets.Source, ghsecrets.Name, repo, true
	}
	return "", "", "", false
}

// isSecretJob reports whether key is a leaked secret's, which only a notify lane may take.
func isSecretJob(key string) bool { return ghsecrets.IsKey(key) }
