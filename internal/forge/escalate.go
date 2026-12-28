package forge

import (
	"context"
	"strings"

	"github.com/google/go-github/v84/github"
)

// OpenIssueOnce implements Escalator. It looks for the marker in the repository's newest hundred
// issues, open or closed, which a search index could miss for a while.
func (g *GitHub) OpenIssueOnce(ctx context.Context, repo, marker, title, body string) (int, error) {
	o, r := split(repo)
	recent, _, err := g.c.Issues.ListByRepo(ctx, o, r, &github.IssueListByRepoOptions{
		State: "all", Sort: "created", Direction: "desc", ListOptions: github.ListOptions{PerPage: 100},
	})
	if err != nil {
		return 0, notFound(err)
	}
	for _, is := range recent {
		if strings.Contains(is.GetBody(), marker) {
			return is.GetNumber(), nil
		}
	}
	is, _, err := g.c.Issues.Create(ctx, o, r, &github.IssueRequest{Title: &title, Body: &body})
	if err != nil {
		return 0, notFound(err)
	}
	return is.GetNumber(), nil
}

// IssueAccess implements Escalator. GitHub does not say whether a token may write issues, so what
// is refused here is what the repository itself refuses.
func (g *GitHub) IssueAccess(ctx context.Context, repo string) (IssueAccess, error) {
	o, r := split(repo)
	rp, _, err := g.c.Repositories.Get(ctx, o, r)
	if err != nil {
		return IssueAccess{}, notFound(err)
	}
	a := IssueAccess{Public: !rp.GetPrivate()}
	switch {
	case rp.GetArchived():
		a.Refused = "the repository is archived"
	case !rp.GetHasIssues():
		a.Refused = "its issues are switched off"
	}
	return a, nil
}
