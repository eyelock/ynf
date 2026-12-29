package forge

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCodeScanning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/repos/o/r/code-scanning/alerts" && q.Get("state") == "open" && q.Get("page") == "":
			w.Header().Set("Link", `<`+"http://"+r.Host+r.URL.Path+`?page=2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"number":1,"html_url":"u1","rule":{"id":"go/x","security_severity_level":"high"},"tool":{"name":"CodeQL"},"most_recent_instance":{"location":{"path":"a.go","start_line":3},"message":{"text":"m"}}}]`))
		case r.URL.Path == "/repos/o/r/code-scanning/alerts":
			_, _ = w.Write([]byte(`[{"number":2,"rule":{"id":"go/y"},"tool":{"name":"CodeQL"}}]`))
		case r.URL.Path == "/repos/o/r/code-scanning/analyses" && q.Get("ref") == "refs/heads/main":
			_, _ = w.Write([]byte(`[{"created_at":"2026-01-04T00:00:00Z","tool":{"name":"Other"}},{"created_at":"2026-01-03T00:00:00Z","error":"failed","tool":{"name":"CodeQL"}},{"created_at":"2026-01-02T00:00:00Z","tool":{"name":"CodeQL"}}]`))
		case strings.HasPrefix(r.URL.Path, "/repos/o/off/"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Advanced Security must be enabled"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"no analysis found"}`))
		}
	}))
	defer srv.Close()
	g, err := NewGitHub("t", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	as, err := g.CodeAlerts(ctx, "o/r", "")
	if err != nil || len(as) != 2 || as[0] != (Alert{Number: 1, Rule: "go/x", Tool: "CodeQL", Severity: "high", Path: "a.go", Line: 3, Message: "m", URL: "u1"}) {
		t.Fatalf("%+v %v", as, err)
	}
	at, err := g.CodeAnalysed(ctx, "o/r", "main", "CodeQL")
	if err != nil || at.Day() != 2 {
		t.Fatalf("%v %v", at, err)
	}
	for repo, status := range map[string]string{"o/off": "403", "o/none": "404"} {
		as, err := g.CodeAlerts(ctx, repo, "")
		if err == nil || as != nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), status) {
			t.Fatalf("%s: %+v %v", repo, as, err)
		}
	}
}
