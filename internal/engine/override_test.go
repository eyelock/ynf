package engine_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/engine"
	"github.com/eyelock/ynf/internal/executor"
	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/lease"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/store"
	"github.com/eyelock/ynf/internal/tracker"
)

const (
	claudeKey = "ANTHROPIC_API_KEY"
	codexKey  = "OPENAI_API_KEY"
)

// twoVendors makes the agentic lane a claude lane that lists claude and codex, with a key each,
// and pushes a harness that passes them all on.
func twoVendors(t *testing.T, h *harness) {
	t.Helper()
	h.f.lanes = strings.Replace(lanesYAML, `      env: [ANTHROPIC_API_KEY]
      ynh: {harness: ".", focus: tidy}`, `      env: [GH_READ_TOKEN]
      ynh:
        harness: "."
        focus: tidy
        vendor: claude
        model: opus
        vendors:
          claude: {env: [ANTHROPIC_API_KEY]}
          codex: {env: [OPENAI_API_KEY]}`, 1)
	h.f.lanes = strings.Replace(h.f.lanes, `          codex: {env: [OPENAI_API_KEY]}
    when: {converged: open_pr}`, `          codex: {env: [OPENAI_API_KEY]}
    when: {converged: open_pr, ci_failed: {resume_with: ci_output, max: 2}}`, 1)
	h.e.ResetPolicies()
	h.e.Getenv = func(k string) string {
		return map[string]string{claudeKey: "a-key", codexKey: "o-key", "GH_READ_TOKEN": "g-key"}[k]
	}
	src := filepath.Join(t.TempDir(), "src")
	git(t, "", "clone", "-q", h.remote, src)
	manifest := strings.Replace(seedManifest, `"ANTHROPIC_API_KEY"`, `"ANTHROPIC_API_KEY","OPENAI_API_KEY","GH_READ_TOKEN"`, 1)
	if err := os.WriteFile(filepath.Join(src, ".agents/harness/plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, src, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-am", "pass the keys")
	git(t, src, "push", "-q", "origin", "main")
}

func agenticStart(o item.Override) engine.StartRequest {
	return engine.StartRequest{Ref: tracker.Ref{Host: "github.com", Key: "o/r#1"}, Lane: "agentic", Override: o}
}

func startAgentic(t *testing.T, h *harness, o item.Override) item.Item {
	t.Helper()
	it, err := h.e.Start(context.Background(), agenticStart(o))
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// ran returns the arguments and environment of the stand-in ynh's calls and forgets them.
func ran(t *testing.T, calls string) string {
	t.Helper()
	b, err := os.ReadFile(calls)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	_ = os.Remove(calls)
	return string(b)
}

func wantCodexOnly(t *testing.T, got string) {
	t.Helper()
	for _, want := range []string{"--backend codex", codexKey + "=o-key", "GH_READ_TOKEN=g-key"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, claudeKey) {
		t.Errorf("claude's key reached a codex run:\n%s", got)
	}
}

// TestAnOverrideIsUsedByEveryRunOfTheTicket: codex over a claude lane starts Codex with only its
// key, and so does the repair run after CI fails.
func TestAnOverrideIsUsedByEveryRunOfTheTicket(t *testing.T) {
	h := newHarness(t)
	calls := envYnh(t)
	twoVendors(t, h)
	h.f.labels[1] = []string{"ynf:agentic"}

	it := startAgentic(t, h, item.Override{Vendor: "codex", Effort: "high"})
	if it.State != item.Proposed {
		t.Fatalf("%s %s %+v", it.State, it.Reason, it.LastRun)
	}
	got := ran(t, calls)
	wantCodexOnly(t, got)
	// The lane's model goes on unchanged after the switch: ynh answers for it.
	if !strings.Contains(got, "--model opus") || !strings.Contains(got, "--effort high") {
		t.Errorf("model and effort:\n%s", got)
	}
	if r := it.LastRun; r.Vendor != "codex" || r.Model != "m" || r.Effort != "high" {
		t.Errorf("what the run used: %+v", r)
	}

	h.f.setChecks(it.PR, "failure")
	h.advance(time.Minute)
	if _, err := h.e.RunDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantCodexOnly(t, ran(t, calls))
}

// TestStartAgainReplacesKeepsAndClears: the flags given replace the override as a whole, none
// leaves it, and NoOverride removes it; a run that holds the item is not disturbed.
func TestStartAgainReplacesKeepsAndClears(t *testing.T) {
	h := newHarness(t)
	envYnh(t)
	twoVendors(t, h)
	h.f.labels[1] = []string{"ynf:agentic"}
	ctx := context.Background()
	it := startAgentic(t, h, item.Override{Vendor: "codex", Model: "balanced"})
	is := func(want item.Override) {
		t.Helper()
		got, err := h.e.Override(ctx, it.Key)
		if err != nil || got != want {
			t.Errorf("override %+v, want %+v (%v)", got, want, err)
		}
	}
	is(item.Override{Vendor: "codex", Model: "balanced"})
	startAgentic(t, h, item.Override{})
	is(item.Override{Vendor: "codex", Model: "balanced"})
	startAgentic(t, h, item.Override{Effort: "low"})
	is(item.Override{Effort: "low"})

	// Another step holds the item: start changes the override and leaves the item as it is.
	held, err := lease.Claim(ctx, h.e.Store, it.Key, "other", "s", time.Hour, h.e.Now)
	if err != nil {
		t.Fatal(err)
	}
	startAgentic(t, h, item.Override{Vendor: "codex"})
	is(item.Override{Vendor: "codex"})
	if err := held.Renew(ctx); err != nil {
		t.Errorf("start cost the running step its lease: %v", err)
	}

	req := agenticStart(item.Override{})
	req.NoOverride = true
	if _, err := h.e.Start(ctx, req); err != nil {
		t.Fatal(err)
	}
	is(item.Override{})
	if _, _, err := h.e.Store.Get(ctx, "override/"+it.Key); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the override document should be gone: %v", err)
	}
}

// TestOverridesAreRefusedBeforeAnItemExists: each refusal has a stable reason and leaves nothing.
func TestOverridesAreRefusedBeforeAnItemExists(t *testing.T) {
	h := newHarness(t)
	calls := envYnh(t)
	twoVendors(t, h)
	h.f.labels[1] = []string{"ynf:agentic", "ynf:fmt", "pkg:internal/format"}
	all := h.e.Getenv
	for _, c := range []struct {
		lane, reason, says string
		over               item.Override
		clear              bool
		unset              bool
	}{
		{lane: "agentic", reason: engine.ReasonVendorUnlisted, says: "claude, codex", over: item.Override{Vendor: "cursor"}},
		{lane: "approved", reason: engine.ReasonVendorUnlisted, says: "lists no vendors", over: item.Override{Vendor: "claude"}},
		{lane: "agentic", reason: engine.ReasonKeyUnset, says: codexKey, over: item.Override{Vendor: "codex"}, unset: true},
		{lane: "agentic", reason: engine.ReasonBadEffort, says: "low, medium or high", over: item.Override{Effort: "max"}},
		{lane: "agentic", reason: engine.ReasonBadModel, says: "plain name", over: item.Override{Model: "--auto-approve"}},
		{lane: "fmt", reason: engine.ReasonNotYnhLane, says: "does not run ynh", over: item.Override{Model: "opus"}},
		{lane: "fmt", reason: engine.ReasonNotYnhLane, says: "does not run ynh", over: item.Override{Effort: "low"}},
		{lane: "agentic", reason: engine.ReasonOverrideConflict, says: "not both", over: item.Override{Model: "opus"}, clear: true},
	} {
		h.e.Getenv = all
		if c.unset {
			h.e.Getenv = func(k string) string { return map[string]string{claudeKey: "a"}[k] }
		}
		req := agenticStart(c.over)
		req.Lane, req.NoOverride = c.lane, c.clear
		_, err := h.e.Start(context.Background(), req)
		var refused *engine.RefusedError
		if !errors.As(err, &refused) || refused.Code != c.reason || !strings.Contains(refused.Reason, c.says) {
			t.Errorf("%s %+v: %v", c.lane, c.over, err)
		}
	}
	for _, prefix := range []string{"item/", "override/", "adhoc/"} {
		if keys, err := h.e.Store.Keys(context.Background(), prefix); err != nil || len(keys) != 0 {
			t.Errorf("a refusal left %v (%v)", keys, err)
		}
	}
	if got := ran(t, calls); got != "" {
		t.Errorf("a refusal ran ynh:\n%s", got)
	}
}

// TestTheWorkerChecksAgain: what start accepted is checked again by the process that runs it,
// whose environment and lanes may differ; there is no falling back to the lane's vendor.
func TestTheWorkerChecksAgain(t *testing.T) {
	for _, c := range []struct {
		name, says string
		change     func(h *harness)
	}{
		{"the key is not set there", codexKey + ", which is not set", func(h *harness) {
			h.e.Getenv = func(k string) string { return map[string]string{claudeKey: "a"}[k] }
		}},
		{"the lane dropped the vendor", "does not list vendor codex", func(h *harness) {
			h.f.lanes = strings.Replace(h.f.lanes, "\n          codex: {env: [OPENAI_API_KEY]}", "", 1)
			h.e.ResetPolicies()
		}},
		{"the lane lists no vendors now", "lists no vendors", func(h *harness) {
			h.f.lanes = strings.Replace(h.f.lanes, `
        vendors:
          claude: {env: [ANTHROPIC_API_KEY]}
          codex: {env: [OPENAI_API_KEY]}`, "", 1)
			h.e.ResetPolicies()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			calls := envYnh(t)
			twoVendors(t, h)
			h.f.labels[1] = []string{"ynf:agentic"}
			req := agenticStart(item.Override{Vendor: "codex"})
			req.Detach = true
			if _, err := h.e.Start(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			c.change(h)
			if _, err := h.e.RunDue(context.Background()); err != nil {
				t.Fatal(err)
			}
			it := h.item(t, 1)
			if it.State != item.Escalated || !strings.Contains(it.LastRun.Detail, c.says) {
				t.Fatalf("%s %q %+v", it.State, it.Reason, it.LastRun)
			}
			if r := it.LastRun; r.Vendor != "" || r.Model != "" {
				t.Errorf("a run that started no agent used nothing: %+v", r)
			}
			if got := ran(t, calls); got != "" {
				t.Errorf("ynh ran:\n%s", got)
			}
		})
	}
}

// TestYnhsRefusalOfAnOverrideShowsOnTheItem: ynf passes a model word on after a vendor switch and
// shows what ynh says when it has no model for it.
func TestYnhsRefusalOfAnOverrideShowsOnTheItem(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> \"" + calls + "\"\n" +
		`echo '{"reason":"codex has no model for deep"}'` + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "ynh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	twoVendors(t, h)
	h.f.labels[1] = []string{"ynf:agentic"}
	it := startAgentic(t, h, item.Override{Vendor: "codex", Model: "deep"})
	if got := ran(t, calls); !strings.Contains(got, "--backend codex --model deep") {
		t.Errorf("the word should reach ynh unchanged:\n%s", got)
	}
	if it.State != item.Escalated || !strings.Contains(it.LastRun.Detail, "codex has no model for deep") {
		t.Errorf("%s %q %+v", it.State, it.Reason, it.LastRun)
	}
}

// TestAnOverrideInAnAgentImage: in an image too, codex over a claude lane gets only its key and
// its API host.
func TestAnOverrideInAnAgentImage(t *testing.T) {
	h := newHarness(t)
	h.e.Interactive = false
	bin, calls := fakeDocker(t)
	proxy := filepath.Join(t.TempDir(), "ynf-linux")
	_ = os.WriteFile(proxy, []byte("x"), 0o755)
	h.e.Executor = func(string) (executor.Executor, error) { return executor.Docker{Bin: bin, ProxyBinary: proxy}, nil }
	h.e.BuildImage = func(context.Context, string, policy.Ynh) (string, error) { return "ynf-harness:abc", nil }
	h.e.ImageHarness = imageCarries(t, strings.Replace(testManifest, `"ANTHROPIC_API_KEY"`, `"ANTHROPIC_API_KEY","OPENAI_API_KEY","GH_READ_TOKEN"`, 1))
	twoVendors(t, h)
	h.f.labels[1] = []string{"ynf:agentic"}

	it := startAgentic(t, h, item.Override{Vendor: "codex"})
	if it.State != item.Proposed {
		t.Fatalf("%s %s %+v", it.State, it.Reason, it.LastRun)
	}
	check := func() {
		t.Helper()
		got := ran(t, calls)
		for _, want := range []string{"--backend codex", "--allow api.openai.com", "-e " + codexKey + " ", "-e YNH_VENDOR=codex"} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "-e "+claudeKey) || strings.Contains(got, "api.anthropic.com") {
			t.Errorf("claude's key or host reached a codex run:\n%s", got)
		}
	}
	check()
	h.f.setChecks(it.PR, "failure")
	h.advance(time.Minute)
	if _, err := h.e.RunDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	check()
}
