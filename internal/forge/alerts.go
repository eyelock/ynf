package forge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/go-github/v84/github"
)

// DependencyAlert is one open Dependabot alert.
type DependencyAlert struct {
	Number    int
	Ecosystem string
	Package   string
	// Patched is the first version without the vulnerability; empty when there is none.
	Patched  string
	Affected string // the vulnerable version range
	Severity string // low, medium, high or critical
	Manifest string
	Summary  string
	URL      string
}

// DependencyScanner is a forge that can report Dependabot alerts. It is optional.
type DependencyScanner interface {
	// DependencyAlerts is the open alerts. Alerts that are off, or that ynf may not read, are an
	// error, never no alerts.
	DependencyAlerts(ctx context.Context, repo string) ([]DependencyAlert, error)
}

// SecretAlert is one secret scanning alert. It has no field for the secret, and ynf asks GitHub
// to leave the value out, so ynf never holds it.
type SecretAlert struct {
	Number int
	Open   bool
	Type   string // such as github_personal_access_token
	Name   string // the type's name for a person
	URL    string
}

// SecretScanner is a forge that can report secret scanning alerts. It is optional.
type SecretScanner interface {
	// SecretAlerts is the open alerts. Scanning that is off, or that ynf may not read, is an error,
	// never no alerts.
	SecretAlerts(ctx context.Context, repo string) ([]SecretAlert, error)
	// SecretAlert is one alert, open or resolved.
	SecretAlert(ctx context.Context, repo string, number int) (SecretAlert, error)
}

// alertsError explains the answers GitHub gives when alerts cannot be read. Like codeScanError it
// never wraps ErrNotFound: that would read as the work being gone.
func alertsError(repo, what string, resp *github.Response, err error) error {
	var e *github.ErrorResponse
	if errors.As(err, &e) && resp != nil && (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound) {
		return fmt.Errorf("%s: %s alerts cannot be read (%d %s): they are not enabled, or ynf's token may not read them", repo, what, resp.StatusCode, e.Message)
	}
	return fmt.Errorf("%s: %s alerts: %w", repo, what, err)
}

// DependencyAlerts implements DependencyScanner. The endpoint pages by cursor, not by number.
func (g *GitHub) DependencyAlerts(ctx context.Context, repo string) ([]DependencyAlert, error) {
	o, r := split(repo)
	state := "open"
	opt := &github.ListAlertsOptions{State: &state, ListCursorOptions: github.ListCursorOptions{PerPage: 100}}
	var out []DependencyAlert
	for {
		res, resp, err := g.c.Dependabot.ListRepoAlerts(ctx, o, r, opt)
		if err != nil {
			return nil, alertsError(repo, "Dependabot", resp, err)
		}
		for _, a := range res {
			v, p := a.GetSecurityVulnerability(), a.GetDependency().GetPackage()
			out = append(out, DependencyAlert{
				Number: a.GetNumber(), Ecosystem: p.GetEcosystem(), Package: p.GetName(),
				Patched: v.GetFirstPatchedVersion().GetIdentifier(), Affected: v.GetVulnerableVersionRange(),
				Severity: v.GetSeverity(), Manifest: a.GetDependency().GetManifestPath(),
				Summary: a.GetSecurityAdvisory().GetSummary(), URL: a.GetHTMLURL(),
			})
		}
		if resp.After == "" {
			return out, nil
		}
		opt.After = resp.After
	}
}

// secretAlert is what ynf reads of a secret scanning alert. The secret's own field is left out on
// purpose.
type secretAlert struct {
	Number  int    `json:"number"`
	State   string `json:"state"`
	Type    string `json:"secret_type"`
	Name    string `json:"secret_type_display_name"`
	HTMLURL string `json:"html_url"`
}

func (a secretAlert) alert() SecretAlert {
	return SecretAlert{Number: a.Number, Open: a.State == "open", Type: a.Type, Name: a.Name, URL: a.HTMLURL}
}

// getSecrets reads a secret scanning path, always with hide_secret=true, which go-github's own
// calls cannot ask for.
func (g *GitHub) getSecrets(ctx context.Context, repo, path string, q url.Values, out any) (*github.Response, error) {
	o, r := split(repo)
	q.Set("hide_secret", "true")
	req, err := g.c.NewRequest(http.MethodGet, fmt.Sprintf("repos/%s/%s/secret-scanning/alerts%s?%s", o, r, path, q.Encode()), nil)
	if err != nil {
		return nil, err
	}
	resp, err := g.c.Do(ctx, req, out)
	if err != nil {
		return resp, alertsError(repo, "secret scanning", resp, err)
	}
	return resp, nil
}

// SecretAlerts implements SecretScanner.
func (g *GitHub) SecretAlerts(ctx context.Context, repo string) ([]SecretAlert, error) {
	q := url.Values{"state": {"open"}, "per_page": {"100"}}
	var out []SecretAlert
	for {
		var res []secretAlert
		resp, err := g.getSecrets(ctx, repo, "", q, &res)
		if err != nil {
			return nil, err
		}
		for _, a := range res {
			out = append(out, a.alert())
		}
		if resp.NextPage == 0 {
			return out, nil
		}
		q.Set("page", strconv.Itoa(resp.NextPage))
	}
}

// SecretAlert implements SecretScanner.
func (g *GitHub) SecretAlert(ctx context.Context, repo string, number int) (SecretAlert, error) {
	var a secretAlert
	if _, err := g.getSecrets(ctx, repo, "/"+strconv.Itoa(number), url.Values{}, &a); err != nil {
		return SecretAlert{}, err
	}
	return a.alert(), nil
}
