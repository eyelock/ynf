package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/go-github/v84/github"
)

// Alert is one open code scanning alert.
type Alert struct {
	Number int
	Rule   string
	Tool   string
	// Severity is the security severity level: low, medium, high or critical; empty when the alert
	// has none.
	Severity string
	Path     string
	Line     int
	Message  string
	URL      string
}

// CodeScanner is a forge that can report code scanning alerts. It is optional.
type CodeScanner interface {
	// CodeAlerts is the open alerts on the default branch, of tool only when it is not empty.
	// Code scanning that is off, or that ynf may not read, is an error, never no alerts.
	CodeAlerts(ctx context.Context, repo, tool string) ([]Alert, error)
	// CodeAnalysed is when tool last analysed branch, or the zero time when none of the newest
	// analyses is its.
	CodeAnalysed(ctx context.Context, repo, branch, tool string) (time.Time, error)
}

// codeScanError explains the answers GitHub gives when alerts cannot be read. It never wraps
// ErrNotFound: that would read as the work being gone.
func codeScanError(repo string, resp *github.Response, err error) error {
	var e *github.ErrorResponse
	if errors.As(err, &e) && resp != nil && (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound) {
		return fmt.Errorf("%s: code scanning alerts cannot be read (%d %s): code scanning is not enabled, has not run, or ynf's token may not read it", repo, resp.StatusCode, e.Message)
	}
	return fmt.Errorf("%s: code scanning: %w", repo, err)
}

// CodeAlerts implements CodeScanner.
func (g *GitHub) CodeAlerts(ctx context.Context, repo, tool string) ([]Alert, error) {
	o, r := split(repo)
	opt := &github.AlertListOptions{State: "open", ToolName: tool, ListOptions: github.ListOptions{PerPage: 100}}
	var out []Alert
	for {
		res, resp, err := g.c.CodeScanning.ListAlertsForRepo(ctx, o, r, opt)
		if err != nil {
			return nil, codeScanError(repo, resp, err)
		}
		for _, a := range res {
			in := a.GetMostRecentInstance()
			out = append(out, Alert{
				Number: a.GetNumber(), Rule: a.GetRule().GetID(), Tool: a.GetTool().GetName(),
				Severity: a.GetRule().GetSecuritySeverityLevel(),
				Path:     in.GetLocation().GetPath(), Line: in.GetLocation().GetStartLine(),
				Message: in.GetMessage().GetText(), URL: a.GetHTMLURL(),
			})
		}
		if resp.NextPage == 0 {
			return out, nil
		}
		opt.ListOptions.Page = resp.NextPage
	}
}

// analysisPages is how many pages of analyses, newest first, are read looking for a tool's.
const analysisPages = 3

// CodeAnalysed implements CodeScanner. An analysis that reported an error checked nothing.
func (g *GitHub) CodeAnalysed(ctx context.Context, repo, branch, tool string) (time.Time, error) {
	o, r := split(repo)
	ref := "refs/heads/" + branch
	opt := &github.AnalysesListOptions{Ref: &ref, ListOptions: github.ListOptions{PerPage: 100}}
	for range analysisPages {
		res, resp, err := g.c.CodeScanning.ListAnalysesForRepo(ctx, o, r, opt)
		if err != nil {
			return time.Time{}, codeScanError(repo, resp, err)
		}
		for _, a := range res {
			if a.GetTool().GetName() == tool && a.GetError() == "" {
				return a.GetCreatedAt().Time, nil
			}
		}
		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return time.Time{}, nil
}
