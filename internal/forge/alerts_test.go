package forge_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/forge"
)

func alertsAPI(t *testing.T, h http.HandlerFunc) *forge.GitHub {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	g, err := forge.NewGitHub("t", srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestDependencyAlertsFollowTheCursor, and keep an alert with no patched version as such.
func TestDependencyAlertsFollowTheCursor(t *testing.T) {
	g := alertsAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/dependabot/alerts" || r.URL.Query().Get("state") != "open" {
			t.Errorf("asked %s", r.URL)
		}
		if r.URL.Query().Get("after") == "" {
			w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?after=next>; rel="next"`, r.Host, r.URL.Path))
			_, _ = fmt.Fprint(w, `[{"number":1,"dependency":{"package":{"ecosystem":"npm","name":"a"},"manifest_path":"package.json"},
				"security_advisory":{"summary":"s"},"security_vulnerability":{"severity":"high","vulnerable_version_range":"< 2","first_patched_version":{"identifier":"2"}}}]`)
			return
		}
		_, _ = fmt.Fprint(w, `[{"number":2,"dependency":{"package":{"ecosystem":"npm","name":"b"}},"security_vulnerability":{"severity":"low"}}]`)
	})
	got, err := g.DependencyAlerts(context.Background(), "o/r")
	if err != nil || len(got) != 2 || got[0].Patched != "2" || got[0].Package != "a" || got[0].Severity != "high" || got[1].Patched != "" {
		t.Fatalf("%+v %v", got, err)
	}
}

// TestSecretScanningAlwaysHidesTheSecret, on the list and on one alert.
func TestSecretScanningAlwaysHidesTheSecret(t *testing.T) {
	asked := 0
	g := alertsAPI(t, func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Query().Get("hide_secret") != "true" {
			t.Errorf("asked %s", r.URL)
		}
		alert := `{"number":7,"state":"open","secret_type":"github_pat","secret_type_display_name":"GitHub token","html_url":"u","secret":"ghp_value"}`
		switch {
		case r.URL.Path == "/repos/o/r/secret-scanning/alerts/7":
			_, _ = fmt.Fprint(w, strings.Replace(alert, `"open"`, `"resolved"`, 1))
		case r.URL.Query().Get("page") == "":
			w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?page=2>; rel="next"`, r.Host, r.URL.Path))
			_, _ = fmt.Fprint(w, "["+alert+"]")
		default:
			_, _ = fmt.Fprint(w, "[]")
		}
	})
	list, err := g.SecretAlerts(context.Background(), "o/r")
	if err != nil || len(list) != 1 || !list[0].Open || strings.Contains(fmt.Sprintf("%+v", list), "ghp_value") {
		t.Fatalf("%+v %v", list, err)
	}
	one, err := g.SecretAlert(context.Background(), "o/r", 7)
	if err != nil || one.Open || one.Name != "GitHub token" || asked != 3 {
		t.Fatalf("%+v %d %v", one, asked, err)
	}
}

// TestAlertsThatCannotBeReadAreAnError, not no alerts.
func TestAlertsThatCannotBeReadAreAnError(t *testing.T) {
	g := alertsAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"message":"disabled"}`)
	})
	if _, err := g.DependencyAlerts(context.Background(), "o/r"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatal(err)
	}
	if _, err := g.SecretAlerts(context.Background(), "o/r"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatal(err)
	}
}
