package forge_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/facts"
	"github.com/eyelock/ynf/internal/forge"
)

// jobLogText is a job's log: an earlier step, the failed one, and the clean-up after it.
var jobLogText = "\ufeff2026-10-03T12:00:01.0000000Z checking out\n" +
	"2026-10-03T12:00:05.1000000Z ##[group]Run changeset check\n" +
	"2026-10-03T12:00:05.2000000Z \x1b[31mno changeset in this pull request\x1b[0m\r\n" +
	strings.Repeat("x", 20<<10) + "\n" +
	"2026-10-03T12:00:06.0000000Z missing: .changeset/*.md\n" +
	"2026-10-03T12:00:06.9000000Z ##[error]Process completed with exit code 1.\n" +
	"2026-10-03T12:00:06.9500000Z Post job cleanup.\n" +
	"2026-10-03T12:00:09.0000000Z Cleaning up orphan processes\n"

func failuresServer(t *testing.T, readable bool) *forge.GitHub {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/repos/o/r/commits/abc/check-runs":
			reply(map[string]any{"total_count": 2, "check_runs": []any{
				map[string]any{"id": 11, "name": "Check", "conclusion": "failure", "html_url": "https://github.com/o/r/runs/11",
					"details_url": "https://github.com/o/r/actions/runs/5/job/22", "app": map[string]any{"id": 1, "slug": "github-actions"}},
				map[string]any{"id": 12, "name": "scan", "conclusion": "failure", "details_url": "https://scan.example/12",
					"app": map[string]any{"id": 2, "slug": "scanner"}, "output": map[string]any{"title": "2 findings", "summary": "see the report"}},
			}})
		case "/repos/o/r/commits/abc/status":
			reply(map[string]any{"total_count": 1, "statuses": []any{
				map[string]any{"context": "ci/other", "state": "failure", "description": "build broke", "target_url": "https://ci.example/1"},
			}})
		case "/repos/o/r/actions/jobs/22":
			if !readable {
				w.WriteHeader(http.StatusForbidden)
				reply(map[string]any{"message": "Resource not accessible"})
				return
			}
			reply(map[string]any{"id": 22, "steps": []any{
				map[string]any{"name": "Set up", "conclusion": "success"},
				map[string]any{"name": "Changeset", "conclusion": "failure", "started_at": "2026-10-03T12:00:05Z", "completed_at": "2026-10-03T12:00:06Z"},
			}})
		case "/repos/o/r/actions/jobs/22/logs":
			if !readable {
				w.WriteHeader(http.StatusForbidden)
				reply(map[string]any{"message": "Resource not accessible"})
				return
			}
			w.Header().Set("Location", srv.URL+"/signed")
			w.WriteHeader(http.StatusFound)
		case "/signed":
			if r.Header.Get("Authorization") != "" {
				t.Error("the token was sent to the log's download URL")
			}
			_, _ = io.WriteString(w, jobLogText)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	g, err := forge.NewGitHub("token", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	g.Log = slog.New(slog.DiscardHandler)
	return g
}

var failedChecks = []facts.Check{
	{Name: "Check", Conclusion: "failure", AppID: 1},
	{Name: "scan", Conclusion: "failure", AppID: 2},
	{Name: "ci/other", Conclusion: "failure"},
}

func TestCheckFailuresSaysWhatEachCheckReported(t *testing.T) {
	got, err := failuresServer(t, true).CheckFailures(context.Background(), "o/r", "abc", failedChecks)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	job := got[0]
	if job.Link != "https://github.com/o/r/runs/11" || job.Step != "Changeset" || job.LogUnreadable {
		t.Fatalf("job: %+v", job)
	}
	if !strings.HasSuffix(job.Log, "missing: .changeset/*.md\n##[error]Process completed with exit code 1.") {
		t.Fatalf("the log should end at the failure:\n%.200s ... %q", job.Log, job.Log[max(0, len(job.Log)-200):])
	}
	if len(job.Log) > 16<<10 || strings.Contains(job.Log, "checking out") || strings.Contains(job.Log, "\x1b") {
		t.Fatalf("log of %d bytes, or with another step or colour codes", len(job.Log))
	}
	if s := got[1]; s.Summary != "2 findings\nsee the report" || s.Link != "https://scan.example/12" || s.Log != "" || s.LogUnreadable {
		t.Fatalf("another App's run: %+v", s)
	}
	if s := got[2]; s.Summary != "build broke" || s.Link != "https://ci.example/1" {
		t.Fatalf("commit status: %+v", s)
	}
}

func TestCheckFailuresMarksALogItCannotRead(t *testing.T) {
	got, err := failuresServer(t, false).CheckFailures(context.Background(), "o/r", "abc", failedChecks[:1])
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if j := got[0]; !j.LogUnreadable || j.Log != "" || j.Name != "Check" || j.Link == "" {
		t.Fatalf("%+v", j)
	}
}
