package ghissues_test

import (
	"context"
	"errors"
	"testing"

	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/tracker/ghissues"
)

type issues struct {
	forge.Issues
	asked string
	err   error
}

func (i *issues) Search(_ context.Context, q string) ([]forge.Hit, error) {
	i.asked = q
	return []forge.Hit{{Repo: "o/r", Number: 1}, {Repo: "other/r", Number: 2}, {Repo: "O/R", Number: 3, IsPR: true}}, i.err
}

func TestConfig(t *testing.T) {
	c, err := ghissues.Parse(map[string]any{"provider": "github", "source": "issues", "query": "label:x"})
	if err != nil || c.Query != "label:x" {
		t.Fatal(c, err)
	}
	for _, bad := range []map[string]any{{"query": " "}, {}, {"query": "a", "site": "b"}} {
		if _, err := ghissues.Parse(bad); err == nil {
			t.Error(bad)
		}
	}
}

// TestSearchTakesOnlyTheRepositorysOpenIssues, whatever else the query reaches.
func TestSearchTakesOnlyTheRepositorysOpenIssues(t *testing.T) {
	ctx := context.Background()
	f := &issues{}
	tr := ghissues.New(ghissues.Config{Query: "label:x"}, f)
	jobs, err := tr.Search(ctx, "github.com/o/r")
	if err != nil || len(jobs) != 1 || jobs[0].Key != "o/r#1" || f.asked != "repo:o/r is:issue is:open label:x" || !tr.Searching().Can {
		t.Fatalf("%+v %q %v", jobs, f.asked, err)
	}
	f.err = errors.New("no")
	if tr.Check(ctx, "o/r") == nil {
		t.Fatal("check")
	}
}
