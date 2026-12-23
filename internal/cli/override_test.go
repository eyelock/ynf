package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/cli"
)

// TestStartWithAnOverride: the flags, their refusals with a stable reason, and items show.
func TestStartWithAnOverride(t *testing.T) {
	e := setup(t)
	old := lanes
	lanes = `version: 1
lanes:
  agent:
    kind: originate
    intake: [{github.search: "label:ynf:agent", every: 5m}]
    run:
      runner: ynh
      executor: process
      ynh:
        harness: "."
        vendor: claude
        vendors:
          claude: {env: [ANTHROPIC_API_KEY]}
          codex: {env: [OPENAI_API_KEY]}
    when: {converged: open_pr}
`
	t.Cleanup(func() { lanes = old })
	t.Setenv("OPENAI_API_KEY", "o-key")
	t.Setenv("ANTHROPIC_API_KEY", "")

	show := func() map[string]any {
		t.Helper()
		code, out, stderr := e.run("items", "show", "o/r#5")
		var it struct {
			Override map[string]any `json:"override"`
		}
		if code != 0 || json.Unmarshal([]byte(out), &it) != nil {
			t.Fatalf("%d %s %s", code, out, stderr)
		}
		return it.Override
	}
	code, out, stderr := e.run("start", "o/r#5", "--detach", "-v", "codex", "--model", "deep", "--effort", "high")
	if code != 0 || !strings.Contains(out, "override: vendor codex model deep effort high") {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	if o := show(); o["vendor"] != "codex" || o["model"] != "deep" || o["effort"] != "high" {
		t.Errorf("items show: %v", o)
	}
	code, out, _ = e.run("--format", "json", "start", "o/r#5", "--detach", "--vendor", "codex")
	if code != 0 || !strings.Contains(out, `"vendor": "codex"`) || strings.Contains(out, "deep") {
		t.Errorf("a new vendor replaces the whole override: %d %s", code, out)
	}
	for _, c := range []struct {
		args   []string
		reason string
	}{
		{[]string{"--vendor", "claude"}, "key_unset"},
		{[]string{"--vendor", "cursor"}, "vendor_unlisted"},
		{[]string{"--effort", "max"}, "bad_effort"},
		{[]string{"--model", "-x"}, "bad_model"},
		{[]string{"--no-override", "--model", "opus"}, "override_conflict"},
	} {
		code, out, _ := e.run(append([]string{"--format", "json", "start", "o/r#5", "--detach"}, c.args...)...)
		if code != cli.ExitStartRefused || !strings.Contains(out, `"reason":"`+c.reason+`"`) {
			t.Errorf("%v: %d %s", c.args, code, out)
		}
	}
	if o := show(); o["vendor"] != "codex" {
		t.Errorf("a refusal changed the override: %v", o)
	}
	if code, out, stderr := e.run("start", "o/r#5", "--detach", "--no-override"); code != 0 || strings.Contains(out, "override:") {
		t.Errorf("%d %s %s", code, out, stderr)
	}
	if o := show(); o != nil {
		t.Errorf("cleared: %v", o)
	}
}
