package forge_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/forge"
)

func TestEscalationIssues(t *testing.T) {
	ctx := context.Background()
	var opened []string
	repo := `{"private":true,"has_issues":true}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/o/gone"):
			http.NotFound(w, r)
		case r.URL.Path == "/repos/o/p":
			_, _ = io.WriteString(w, repo)
		case r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			opened = append(opened, string(b))
			_, _ = io.WriteString(w, `{"number":7}`)
		case len(opened) > 0:
			_, _ = io.WriteString(w, `[{"number":7,"body":"x MARK"}]`)
		default:
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	defer srv.Close()
	g, err := forge.NewGitHub("tok", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if n, err := g.OpenIssueOnce(ctx, "o/p", "MARK", "title", "body MARK"); err != nil || n != 7 {
			t.Fatal(n, err)
		}
	}
	if len(opened) != 1 || !strings.Contains(opened[0], "body MARK") {
		t.Fatal(opened)
	}
	if _, err := g.OpenIssueOnce(ctx, "o/gone", "MARK", "t", "b"); !errors.Is(err, forge.ErrNotFound) {
		t.Fatal(err)
	}
	for body, want := range map[string]forge.IssueAccess{
		`{"private":true,"has_issues":true}`:                 {},
		`{"private":false,"has_issues":true}`:                {Public: true},
		`{"private":true,"has_issues":false}`:                {Refused: "its issues are switched off"},
		`{"private":true,"has_issues":true,"archived":true}`: {Refused: "the repository is archived"},
	} {
		repo = body
		if got, err := g.IssueAccess(ctx, "o/p"); err != nil || got != want {
			t.Errorf("%s: %+v %v", body, got, err)
		}
	}
	if _, err := g.IssueAccess(ctx, "o/gone"); !errors.Is(err, forge.ErrNotFound) {
		t.Fatal(err)
	}
}
