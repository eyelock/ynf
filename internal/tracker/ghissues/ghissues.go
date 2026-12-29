// Package ghissues is a tracker that finds GitHub issues by a query (ADR-003). The jobs are the
// repository's own issues, so reading, commenting and labelling are its forge's.
package ghissues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/tracker"
	"github.com/eyelock/ynf/internal/tracker/ghkey"
)

// Source is the source a factory.yaml github tracker names.
const Source = "issues"

// Config is an issues tracker as factory.yaml declares it.
type Config struct {
	Provider string `json:"provider"`
	Source   string `json:"source"`
	// Query is a GitHub issue search. ynf adds repo:, is:issue and is:open.
	Query string `json:"query"`
}

// Parse reads a factory.yaml tracker entry.
func Parse(m map[string]any) (Config, error) {
	var c Config
	b, err := json.Marshal(m)
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("tracker: %w", err)
	}
	if strings.TrimSpace(c.Query) == "" {
		return c, errors.New("a github issues tracker needs a query")
	}
	return c, nil
}

// Forge is what the tracker needs of a repository's forge.
type Forge interface {
	forge.Issues
	Search(ctx context.Context, query string) ([]forge.Hit, error)
}

// Tracker is the issues of the repositories on one forge that match the query.
type Tracker struct {
	tracker.Tracker // the forge's issues
	cfg             Config
	fg              Forge
}

// New is the tracker for a forge.
func New(c Config, fg Forge) *Tracker {
	return &Tracker{Tracker: forge.IssueTracker(fg), cfg: c, fg: fg}
}

// Searching implements tracker.Searcher.
func (t *Tracker) Searching() tracker.Search {
	return tracker.Search{Can: true, Scoped: true, NamesRepo: true}
}

// Search implements tracker.Searcher. Only the repository's own issues are its jobs, whatever
// else the query reaches.
func (t *Tracker) Search(ctx context.Context, repo string) ([]tracker.Job, error) {
	repo = ghkey.Name(repo)
	hits, err := t.fg.Search(ctx, "repo:"+repo+" is:issue is:open "+t.cfg.Query)
	if err != nil {
		return nil, err
	}
	var jobs []tracker.Job
	for _, h := range hits {
		if !h.IsPR && strings.EqualFold(h.Repo, repo) {
			jobs = append(jobs, tracker.Job{Key: forge.IssueKey(repo, h.Number)})
		}
	}
	return jobs, nil
}

// Check reports whether the query can be run for repo, for ynf trackers and doctor.
func (t *Tracker) Check(ctx context.Context, repo string) error {
	_, err := t.Search(ctx, repo)
	return err
}
