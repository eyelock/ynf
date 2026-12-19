package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/runner"
)

const trustJSON = `{"version":1,"harnesses":{
 "include:github.com/org/inc@0123456789abcdef0123456789abcdef01234567":{"digest":"sha256:aa","commands":2,"via":"run --trust","accepted_at":"2026-12-18T00:00:00Z"},
 "local/chain":{"digest":"sha256:bb","commands":1,"via":"install --trust","sha":"fedcba","accepted_at":"2026-12-18T00:00:00Z"}}}`

// TestFolderRunRecordsWhatTrustAcceptedAndTheCommit (ynf #284): a folder run records the commit of
// the repository the folder is in, and what ynh accepted for it under --trust.
func TestFolderRunRecordsWhatTrustAcceptedAndTheCommit(t *testing.T) {
	t.Setenv("YNH_HOME", t.TempDir())
	h := newHarness(t)
	dir := t.TempDir()
	script := "#!/bin/sh\nmkdir -p \"$YNH_HOME\"\ncat > \"$YNH_HOME/trust.json\" <<'EOF'\n" + trustJSON + "\nEOF\n" + "gofmt -w ./internal/format\n" +
		`echo '{"exit_code":0,"reason":"converged","session_id":"S-1","backend":"claude","model":"opus"}'` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ynh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	h.e.InstallHarness = (&installs{}).install
	h.e.DetectYnh = trustedYnh
	h.e.Getenv = func(k string) string { return map[string]string{"ANTHROPIC_API_KEY": "sk-test"}[k] }
	h.f.labels[1] = []string{"ynf:agentic"}
	if err := h.e.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if it := h.item(t, 1); it.State != item.Proposed {
		t.Fatalf("%s %s", it.State, it.Reason)
	}
	rec := runOf(t, h, "1")
	if len(rec.HarnessSHA) != 40 {
		t.Errorf("a folder run should record the commit the folder is at: %q", rec.HarnessSHA)
	}
	if len(rec.Accepted) != 2 {
		t.Fatalf("want two acceptances: %+v", rec.Accepted)
	}
	inc := rec.Accepted[0]
	if !strings.HasPrefix(inc.ID, "include:") || inc.Commit != "0123456789abcdef0123456789abcdef01234567" || inc.Digest != "sha256:aa" || inc.Commands != 2 || inc.Via != "run --trust" {
		t.Errorf("the include's acceptance should name its commit, digest and command count: %+v", inc)
	}
}

// TestPinnedRunRecordsWhatTrustAccepted (ynf #284): a pinned run keeps its harness_sha and also
// what `ynh install --trust` accepted.
func TestPinnedRunRecordsWhatTrustAccepted(t *testing.T) {
	t.Setenv("YNH_HOME", t.TempDir())
	h := newHarness(t)
	fakeYnh(t)
	in := &installs{result: pinnedHarness(t, testManifest)}
	in.result.Pin = "file:///srv/chain.git@v1.2.0"
	h.e.InstallHarness = func(ctx context.Context, src runner.HarnessSource, home string) (runner.Installed, error) {
		if err := os.MkdirAll(home, 0o755); err != nil {
			return runner.Installed{}, err
		}
		if err := os.WriteFile(filepath.Join(home, "trust.json"), []byte(trustJSON), 0o644); err != nil {
			return runner.Installed{}, err
		}
		return in.install(ctx, src, home)
	}
	h.e.DetectYnh = trustedYnh
	h.f.lanes = strings.Replace(lanesYAML, agenticLane, `      ynh: {harness: "file:///srv/chain.git@v1.2.0", focus: tidy}`, 1)
	h.e.Getenv = func(k string) string { return map[string]string{"ANTHROPIC_API_KEY": "sk-test"}[k] }
	h.f.labels[1] = []string{"ynf:agentic"}
	if err := h.e.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec := runOf(t, h, "1")
	if rec.HarnessSHA == "" || len(rec.Accepted) != 2 || rec.Accepted[0].ID != "include:github.com/org/inc@0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("a pinned run should record its commit and what was accepted: %q %+v", rec.HarnessSHA, rec.Accepted)
	}
	if a := rec.Accepted[1]; a.ID != "local/chain" || a.Commit != "fedcba" || a.Digest != "sha256:bb" || a.Commands != 1 {
		t.Errorf("the harness's own acceptance: %+v", a)
	}
}
