package mcptracker_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/tracker"
	"github.com/eyelock/ynf/internal/tracker/mcptracker"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type searchArgs struct {
	Query string `json:"query"`
	Page  string `json:"page,omitempty"`
}

// pager is an MCP server whose search returns two hits a page, for as many pages as it has.
func pager(t *testing.T, pages int, asked *[]searchArgs, result func(int) map[string]any, c mcptracker.Config) *mcptracker.Tracker {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: "pager", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "jira_search"}, func(_ context.Context, _ *mcp.CallToolRequest, a searchArgs) (*mcp.CallToolResult, map[string]any, error) {
		*asked = append(*asked, a)
		n := len(*asked)
		if result != nil {
			return nil, result(n), nil
		}
		out := map[string]any{"issues": []any{map[string]any{"key": fmt.Sprintf("P-%d", n)}, map[string]any{"key": "P-1"}}}
		if n < pages {
			out["next"] = fmt.Sprintf("p%d", n+1)
		}
		return nil, out, nil
	})
	tr, err := mcptracker.New(c)
	if err != nil {
		t.Fatal(err)
	}
	tr.WithTransport(func() mcp.Transport {
		ct, st := mcp.NewInMemoryTransports()
		go func() { _, _ = s.Connect(context.Background(), st, nil) }()
		return ct
	})
	t.Cleanup(func() { _ = tr.Close() })
	return tr
}

func searchConfig(t *testing.T) mcptracker.Config {
	t.Helper()
	c := config(t, map[string]any{})
	c.Search = mcptracker.Call{Tool: "jira_search", Args: map[string]any{"query": "repo = {repo}", "page": "{page}"}}
	c.Hits.List, c.Hits.Key, c.Hits.Next = "result.issues", "hit.key", `has(result.next) ? result.next : ""`
	return c
}

// TestSearchOverMCP: the search tool is called for a repository, page by page, and each key is
// one job.
func TestSearchOverMCP(t *testing.T) {
	ctx := context.Background()
	var asked []searchArgs
	tr := pager(t, 3, &asked, nil, searchConfig(t))
	if how := tr.Searching(); !how.Can || !how.Scoped || !how.NamesRepo {
		t.Fatalf("%+v", how)
	}
	jobs, err := tr.Search(ctx, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(jobs); got != "[{P-1 []} {P-2 []} {P-3 []}]" {
		t.Fatal(got)
	}
	if got := fmt.Sprint(asked); got != "[{repo = o/r } {repo = o/r p2} {repo = o/r p3}]" {
		t.Fatal(got)
	}

	asked = nil
	jobs, err = pager(t, 99, &asked, nil, searchConfig(t)).Search(ctx, "o/r")
	if !errors.Is(err, tracker.ErrMorePages) || len(asked) != 10 || len(jobs) != 10 {
		t.Fatalf("%d pages, %d jobs, %v", len(asked), len(jobs), err)
	}
}

// TestSearchResultsYnfCannotRead are refused, and nothing is no jobs.
func TestSearchResultsYnfCannotRead(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		result map[string]any
		want   string
	}{
		"no list":    {map[string]any{}, "hits.list"},
		"not a list": {map[string]any{"issues": "x"}, "want a list"},
		"no key":     {map[string]any{"issues": []any{map[string]any{}}}, "hits.key"},
		"empty key":  {map[string]any{"issues": []any{map[string]any{"key": ""}}}, "not empty"},
		"null":       {map[string]any{"issues": nil}, ""},
	} {
		var asked []searchArgs
		jobs, err := pager(t, 1, &asked, func(int) map[string]any { return c.result }, searchConfig(t)).Search(ctx, "o/r")
		if c.want == "" && (err != nil || len(jobs) != 0) || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v %v", name, jobs, err)
		}
	}
}

// TestSearchConfiguration: search and hits go together, and so do next and {page}.
func TestSearchConfiguration(t *testing.T) {
	plain, err := mcptracker.New(config(t, map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if plain.Searching().Can {
		t.Fatal("no search is configured")
	}
	if _, err := plain.Search(context.Background(), "o/r"); err == nil {
		t.Fatal("searched without a search")
	}
	for name, change := range map[string]func(*mcptracker.Config){
		"no hits":           func(c *mcptracker.Config) { c.Hits.List, c.Hits.Key, c.Hits.Next = "", "", "" },
		"no tool":           func(c *mcptracker.Config) { c.Search.Tool = "" },
		"next without page": func(c *mcptracker.Config) { c.Search.Args = nil },
		"page without next": func(c *mcptracker.Config) { c.Hits.Next = "" },
		"bad list":          func(c *mcptracker.Config) { c.Hits.List = "(" },
		"bad key":           func(c *mcptracker.Config) { c.Hits.Key = "result" },
		"bad next":          func(c *mcptracker.Config) { c.Hits.Next = "(" },
	} {
		c := searchConfig(t)
		change(&c)
		if _, err := mcptracker.New(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
