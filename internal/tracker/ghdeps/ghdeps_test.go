package ghdeps_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/forge"
	"github.com/eyelock/ynf/internal/tracker/ghdeps"
)

type scanner struct {
	alerts []forge.DependencyAlert
	err    error
}

func (s scanner) DependencyAlerts(context.Context, string) ([]forge.DependencyAlert, error) {
	return append([]forge.DependencyAlert(nil), s.alerts...), s.err
}

func TestConfig(t *testing.T) {
	c, err := ghdeps.Parse(map[string]any{"provider": "github", "source": "dependabot", "recheck_after": "2d"})
	if err != nil || ghdeps.New(c, "github.com", scanner{}).Completion().RecheckAfter != 48*time.Hour {
		t.Fatal(c, err)
	}
	for _, bad := range []map[string]any{{"recheck_after": "soon"}, {"min_severity": "low"}} {
		if _, err := ghdeps.Parse(bad); err == nil {
			t.Error(bad)
		}
	}
}

func TestJobsAndTickets(t *testing.T) {
	ctx := context.Background()
	tr := ghdeps.New(ghdeps.Default(), "github.com", scanner{alerts: []forge.DependencyAlert{
		{Number: 2, Ecosystem: "go", Package: "example.com/a", Patched: "1.1", Severity: "critical"},
		{Number: 1, Ecosystem: "go", Package: "example.com/a", Patched: "1.0", Severity: "low"},
	}})
	jobs, err := tr.Search(ctx, "github.com/o/r")
	if err != nil || len(jobs) != 1 || jobs[0].Key != "dependabot:o:r:go:example.com~a" || jobs[0].Signals[0] != "1" {
		t.Fatalf("%+v %v", jobs, err)
	}
	if repo, ok := ghdeps.Repo(jobs[0].Key); !ok || repo != "o/r" || !ghdeps.IsKey(jobs[0].Key) {
		t.Fatal(repo, ok)
	}
	ft, _, err := tr.Get(ctx, jobs[0].Key)
	if err != nil || ft.State != "open" || len(ft.Signals) != 2 {
		t.Fatalf("%+v %v", ft, err)
	}
	ft, _, err = tr.Get(ctx, "dependabot:o:r:go:gone")
	if err != nil || ft.State != "closed" {
		t.Fatalf("%+v %v", ft, err)
	}
	for _, bad := range []string{"dependabot:o:r", "x", "dependabot:o:r:%zz:a"} {
		if _, _, err := tr.Get(ctx, bad); err == nil {
			t.Error(bad)
		}
	}
	if tr.Comment(ctx, "", "", "") == nil || tr.Label(ctx, "", nil, nil) == nil || tr.Takes().Comments || !tr.Searching().Can {
		t.Fatal("an alert takes no write")
	}
}

func TestAlertsThatCannotBeReadAreAnError(t *testing.T) {
	ctx := context.Background()
	tr := ghdeps.New(ghdeps.Default(), "github.com", scanner{err: errors.New("403")})
	if _, err := tr.Search(ctx, "o/r"); err == nil {
		t.Fatal("search")
	}
	if _, _, err := tr.Get(ctx, "dependabot:o:r:go:a"); err == nil {
		t.Fatal("get")
	}
	if tr.Check(ctx, "o/r") == nil {
		t.Fatal("check")
	}
}
