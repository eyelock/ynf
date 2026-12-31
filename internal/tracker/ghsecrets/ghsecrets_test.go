package ghsecrets_test

import (
	"context"
	"errors"
	"testing"

	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/tracker/ghsecrets"
)

type scanner struct {
	alert forge.SecretAlert
	err   error
}

func (s scanner) SecretAlerts(context.Context, string) ([]forge.SecretAlert, error) {
	return []forge.SecretAlert{s.alert}, s.err
}

func (s scanner) SecretAlert(context.Context, string, int) (forge.SecretAlert, error) {
	return s.alert, s.err
}

func TestJobsAndTickets(t *testing.T) {
	ctx := context.Background()
	tr := ghsecrets.New("github.com", scanner{alert: forge.SecretAlert{Number: 3, Open: true, Type: "a_token", Name: "A token", URL: "u"}})
	jobs, err := tr.Search(ctx, "o/r")
	if err != nil || len(jobs) != 1 || jobs[0].Key != "secret-scanning:o:r:3" {
		t.Fatalf("%+v %v", jobs, err)
	}
	if repo, ok := ghsecrets.Repo(jobs[0].Key); !ok || repo != "o/r" || !ghsecrets.IsKey(jobs[0].Key) {
		t.Fatal(repo, ok)
	}
	ft, text, err := tr.Get(ctx, jobs[0].Key)
	if err != nil || ft.State != "open" || text.Title != "Revoke a leaked secret (A token)" || ft.Labels[0] != "secret:a_token" {
		t.Fatalf("%+v %+v %v", ft, text, err)
	}
	for _, bad := range []string{"secret-scanning:o:r", "secret-scanning:o:r:x", "x"} {
		if _, _, err := tr.Get(ctx, bad); err == nil {
			t.Error(bad)
		}
	}
	if tr.Comment(ctx, "", "", "") == nil || tr.Label(ctx, "", nil, nil) == nil || tr.Takes().Comments ||
		!tr.Searching().Can || !tr.Completion().Cleared || tr.Check(ctx, "o/r") != nil {
		t.Fatal("an alert takes no write and is done when resolved")
	}
}

func TestAlertsThatCannotBeReadAreAnError(t *testing.T) {
	ctx := context.Background()
	tr := ghsecrets.New("github.com", scanner{err: errors.New("403")})
	if _, err := tr.Search(ctx, "o/r"); err == nil {
		t.Fatal("search")
	}
	if _, _, err := tr.Get(ctx, "secret-scanning:o:r:1"); err == nil {
		t.Fatal("get")
	}
}
