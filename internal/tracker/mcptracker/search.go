package mcptracker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/traits"
	"github.com/eyelock/ynf/internal/tracker"
)

// maxPages is how many pages of one search ynf reads.
const maxPages = 10

// pageArg is the argument that takes the next page.
const pageArg = "{page}"

// compileSearch compiles the search mapping, if the tracker has one.
func (t *Tracker) compileSearch(resultEnv *cel.Env) error {
	c := t.cfg
	if c.Search.Tool == "" && c.Hits.List == "" && c.Hits.Key == "" && c.Hits.Next == "" {
		return nil
	}
	if c.Search.Tool == "" || c.Hits.List == "" || c.Hits.Key == "" {
		return errors.New("search needs a tool, and hits needs list and key")
	}
	if (c.Hits.Next != "") != uses(c.Search.Args, func(s string) bool { return s == pageArg }) {
		return errors.New(`hits.next and a "{page}" argument of search go together`)
	}
	var err error
	if t.list, err = program(resultEnv, c.Hits.List); err != nil {
		return fmt.Errorf("hits.list: %w", err)
	}
	hitEnv, err := cel.NewEnv(cel.Variable("hit", cel.DynType))
	if err != nil {
		return err
	}
	if t.hitKey, err = program(hitEnv, c.Hits.Key); err != nil {
		return fmt.Errorf("hits.key: %w", err)
	}
	if c.Hits.Next != "" {
		if t.next, err = program(resultEnv, c.Hits.Next); err != nil {
			return fmt.Errorf("hits.next: %w", err)
		}
	}
	return nil
}

// uses reports whether any string in v satisfies f.
func uses(v any, f func(string) bool) bool {
	switch x := v.(type) {
	case map[string]any:
		for _, e := range x {
			if uses(e, f) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if uses(e, f) {
				return true
			}
		}
	case string:
		return f(x)
	}
	return false
}

// Searching implements tracker.Searcher.
func (t *Tracker) Searching() tracker.Search {
	return tracker.Search{
		Can:       t.list != nil,
		Scoped:    uses(t.cfg.Search.Args, func(s string) bool { return strings.Contains(s, "{repo}") }),
		NamesRepo: t.cfg.Fields.Repo != "",
	}
}

// Search implements tracker.Searcher, reading up to maxPages pages.
func (t *Tracker) Search(ctx context.Context, repo string) ([]tracker.Job, error) {
	if t.list == nil {
		return nil, fmt.Errorf("%s: no search is configured", t.host)
	}
	var jobs []tracker.Job
	seen := map[string]bool{}
	var page any
	for range maxPages {
		res, err := t.call(ctx, t.cfg.Search, map[string]any{"repo": repo, "page": page})
		if err != nil {
			return nil, err
		}
		out, _, err := t.list.Eval(map[string]any{"result": res})
		if err != nil {
			return nil, fmt.Errorf("hits.list: %w", err)
		}
		if out.Type() != types.NullType {
			list, ok := out.(traits.Lister)
			if !ok {
				return nil, fmt.Errorf("hits.list is %s, want a list", out.Type().TypeName())
			}
			for it := list.Iterator(); it.HasNext() == types.True; {
				k, _, err := t.hitKey.Eval(map[string]any{"hit": it.Next()})
				if err != nil {
					return nil, fmt.Errorf("hits.key: %w", err)
				}
				key, ok := k.Value().(string)
				if !ok || key == "" {
					return nil, fmt.Errorf("hits.key is %v, want a string that is not empty", k.Value())
				}
				if !seen[key] {
					seen[key] = true
					jobs = append(jobs, tracker.Job{Key: key})
				}
			}
		}
		if t.next == nil {
			return jobs, nil
		}
		n, _, err := t.next.Eval(map[string]any{"result": res})
		if err != nil {
			return nil, fmt.Errorf("hits.next: %w", err)
		}
		if n.Type() == types.NullType || n.Value() == "" {
			return jobs, nil
		}
		page = n.Value()
	}
	return jobs, tracker.ErrMorePages
}
