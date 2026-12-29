package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/telemetry"
	"github.com/eyelock/ynf/internal/tracker"
)

// tellAPerson is how an escalation reaches a person when the ticket takes no comments: a comment
// on the pull request once there is one, else one issue per item in the repository the factory
// names. The issue holds the item, the lane and a link; an alert job's item and link name
// the repository and what it is grouped by, and no alert's file, line, message or value is written. With no such
// repository it reports errNoComments, so the escalation is recorded as not told.
func (s *step) tellAPerson(it item.Item, lane policy.Lane, commentMarker, comment string) error {
	e := s.e
	if it.PR > 0 {
		fg, name, err := e.forgeFor(e.repoOf(it))
		if err != nil {
			return err
		}
		return fg.Comment(s.ctx, name, it.PR, commentMarker, comment)
	}
	repo, err := e.escalationRepo(s.ctx)
	if err != nil {
		return err
	}
	if repo == "" {
		return errNoComments
	}
	esc, name, err := e.escalator(repo)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("**ynf** needs a person.\n\nItem: `%s`\nLane: `%s`\n", it.Key, lane.Name)
	if s.text.URL != "" {
		body += s.text.URL + "\n"
	}
	if lane.Kind == policy.KindNotify {
		body += "This lane only tells a person: nothing is run. Deal with it where it is; a leaked secret is revoked first, then its alert resolved.\n"
	}
	m := marker(it.Key, "escalation")
	_, err = telemetry.Call(s.ctx, e.Telemetry, telemetry.CallSystemForge, "open_issue", func(ctx context.Context) (int, error) {
		return esc.OpenIssueOnce(ctx, name, m, "ynf needs a person: "+it.Key, body+"\n"+m)
	})
	return err
}

// escalationRepo is the repository the factory names for escalations, or "".
func (e *Engine) escalationRepo(ctx context.Context) (string, error) {
	fp, err := e.Factory(ctx)
	if err != nil || fp == nil || fp.File.Escalations == nil {
		return "", err
	}
	host, name := e.splitRepo(fp.File.Escalations.Repo)
	return e.qualify(host, name), nil
}

// escalator is the forge a repository is on, when it can take escalation issues, and the
// repository's owner/name there.
func (e *Engine) escalator(repo string) (forge.Escalator, string, error) {
	host, name := e.splitRepo(repo)
	fg := e.Forge
	if host != e.forgeHost() {
		e.mu.Lock()
		fg = e.Forges[host].Forge
		e.mu.Unlock()
	}
	esc, ok := fg.(forge.Escalator)
	if !ok {
		return nil, "", fmt.Errorf("%s: ynf cannot open issues on its forge", repo)
	}
	return esc, name, nil
}

// EscalationCheck says whether the factory's escalations repository will serve, for ynf doctor:
// repo is "" when the factory names none, and problem is empty when it serves.
func (e *Engine) EscalationCheck(ctx context.Context) (repo, problem string, err error) {
	repo, err = e.escalationRepo(ctx)
	if err != nil || repo == "" {
		return "", "", err
	}
	esc, name, err := e.escalator(repo)
	if err != nil {
		return repo, err.Error(), nil
	}
	access, err := esc.IssueAccess(ctx, name)
	switch {
	case errors.Is(err, forge.ErrNotFound):
		return repo, "ynf cannot open issues there: the repository is not found", nil
	case err != nil:
		return repo, "ynf cannot open issues there: " + err.Error(), nil
	case access.Refused != "":
		return repo, "ynf cannot open issues there: " + access.Refused, nil
	case access.Public:
		return repo, "the repository is public: make it private", nil
	}
	return repo, "", nil
}

// EscalationNotes is each lane whose escalations would reach nobody: its tracker takes no comments
// and the factory names no repository for escalations.
func (e *Engine) EscalationNotes(ctx context.Context, f *policy.File) ([]policy.Problem, error) {
	repo, err := e.escalationRepo(ctx)
	if err != nil || repo != "" {
		return nil, err
	}
	var out []policy.Problem
	for _, lane := range f.Names() {
		for _, in := range f.Lanes[lane].Intake {
			n, ok := e.namedFor(in.Tracker)
			// Alerts take no comments; another tracker says.
			if !ok || n.gh == nil && tracker.TakesOf(n.tr).Comments || n.gh != nil && n.gh.takes.Comments {
				continue
			}
			out = append(out, policy.Problem{
				Code: policy.CodeEscalationUnreached, Path: policy.Pointer("lanes", lane),
				Message: fmt.Sprintf("lane %s: tracker %s takes no comments and factory.yaml names no escalations repository, so an escalation before there is a pull request reaches nobody", lane, in.Tracker),
			})
		}
	}
	return out, nil
}
