package runner_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/runner"
)

func TestCommandRunner(t *testing.T) {
	r := runner.CommandRunner{Cmd: policy.Command{Argv: []string{"gofmt", "-w", "./{label.pkg}", "{task_file}"}}}
	argv, err := r.Command(runner.Spec{Labels: []string{"pkg:internal/format"}, TaskFile: "/run/task.md"})
	if err != nil || !slices.Equal(argv, []string{"gofmt", "-w", "./internal/format", "/run/task.md"}) {
		t.Fatalf("%v %v", argv, err)
	}
	if got := r.Interpret(0, nil, ""); got.Outcome != runner.Converged {
		t.Fatalf("exit 0: %+v", got)
	}
	if got := r.Interpret(2, []byte("boom"), ""); got.Outcome != runner.Error || !strings.Contains(got.Detail, "boom") {
		t.Fatalf("exit 2: %+v", got)
	}
}

func TestCommandRunnerResultFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "result.json"), []byte(`{"outcome":"stuck","detail":"no progress"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := runner.CommandRunner{Cmd: policy.Command{Argv: []string{"x"}, ResultFile: "{run_dir}/result.json"}}
	if got := r.Interpret(1, nil, dir); got.Outcome != runner.Stuck {
		t.Fatalf("%+v", got)
	}
}

func TestYnhRunner(t *testing.T) {
	y := runner.YnhRunner{Cfg: policy.Ynh{
		Harness: ".", Focus: "tidy", Budgets: &policy.Budgets{MaxTurns: 20},
		SensorScope: map[string]string{"lint": "golangci-lint run ./{label.pkg}/..."},
	}}
	if _, err := y.Command(runner.Spec{Labels: []string{"pkg:internal/store"}}); err == nil {
		t.Fatal("a focus that was not resolved from the harness should be an error")
	}
	argv, err := y.Command(runner.Spec{Labels: []string{"pkg:internal/store"}, TaskFile: "/r/task.md", RunDir: "/r", Focus: &runner.Focus{Prompt: "Tidy.", Profile: "careful"}})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(argv, " ")
	if strings.Contains(joined, "--focus") {
		t.Errorf("ynh agent run takes a focus or a task, never both: %s", joined)
	}
	for _, want := range []string{"agent run", "--profile careful", "--max-turns 20", "--task @/r/task.md", "--emit-jsonl /r/trajectory.jsonl", `golangci-lint run ./internal/store/...`} {
		if !strings.Contains(joined, want) {
			t.Errorf("argv lacks %q: %s", want, joined)
		}
	}
	for exit, want := range map[int]string{0: "converged", 1: "operator_error", 11: "budget", 13: "stuck", 14: "tamper", 22: "operator_error", 31: "aborted", 99: "error"} {
		if got := y.Interpret(exit, []byte(`{"reason":"r","session_id":"s","backend":"claude","model":"m"}`), ""); got.Outcome != want {
			t.Errorf("exit %d: %s, want %s", exit, got.Outcome, want)
		}
	}
	if got := y.Interpret(0, []byte(`{"session_id":"s1","backend":"claude","model":"opus"}`), ""); got.Session != "s1" || got.Model != "claude/opus" {
		t.Fatalf("%+v", got)
	}
}

func TestFor(t *testing.T) {
	cmd := policy.Lane{Name: "a", Run: policy.Run{Runner: "command", Command: &policy.Command{Argv: []string{"x"}}}}
	if r, err := runner.For(cmd); err != nil || r.Name() != "command" {
		t.Fatalf("%v %v", r, err)
	}
	ynh := policy.Lane{Name: "b", Run: policy.Run{Runner: "ynh", Ynh: &policy.Ynh{Harness: "."}}}
	if r, err := runner.For(ynh); err != nil || r.Name() != "ynh" {
		t.Fatalf("%v %v", r, err)
	}
	for _, l := range []policy.Lane{
		{Name: "no command block", Run: policy.Run{Runner: "command"}},
		{Name: "no ynh block", Run: policy.Run{Runner: "ynh"}},
		{Name: "detection", Run: policy.Run{}},
		{Name: "unknown", Run: policy.Run{Runner: "make"}},
	} {
		if _, err := runner.For(l); err == nil {
			t.Errorf("%s: no error", l.Name)
		}
	}
}

func TestCommandRunnerEdges(t *testing.T) {
	r := runner.CommandRunner{Cmd: policy.Command{Argv: []string{"x", "{label.pkg}"}}}
	if _, err := r.Command(runner.Spec{}); err == nil {
		t.Fatal("missing label accepted")
	}
	long := strings.Repeat("x", 1000)
	if got := r.Interpret(1, []byte(long), ""); len(got.Detail) > 420 || !strings.HasPrefix(got.Detail, "exit 1: …") {
		t.Fatalf("detail not truncated: %d", len(got.Detail))
	}
	if got := r.Interpret(1, nil, ""); got.Detail != "exit 1" {
		t.Fatalf("%q", got.Detail)
	}
	y := runner.YnhRunner{Cfg: policy.Ynh{Harness: ".", SensorScope: map[string]string{"lint": "x {label.pkg}"}}}
	if _, err := y.Command(runner.Spec{}); err == nil {
		t.Fatal("ynh sensor scope with a missing label accepted")
	}
	full := runner.YnhRunner{Cfg: policy.Ynh{Harness: "h", Profile: "p", Sandbox: "srt", Budgets: &policy.Budgets{MaxTokens: 5, MaxWall: "10m"}}}
	argv, _ := full.Command(runner.Spec{TaskFile: "t", RunDir: "r"})
	if s := strings.Join(argv, " "); !strings.Contains(s, "--profile p") || !strings.Contains(s, "--sandbox srt") || !strings.Contains(s, "--max-tokens 5") || !strings.Contains(s, "--max-wall 10m") {
		t.Fatal(s)
	}
}

// TestYnhModel: a lane's model is passed as --model, and a lane without one leaves ynh on the
// vendor's default.
func TestYnhModel(t *testing.T) {
	pinned := runner.YnhRunner{Cfg: policy.Ynh{Harness: ".", Model: "claude-sonnet-5-5"}}
	argv, err := pinned.Command(runner.Spec{TaskFile: "t", RunDir: "r"})
	if err != nil || !strings.Contains(strings.Join(argv, " "), "--model claude-sonnet-5-5") {
		t.Fatalf("%v %v", argv, err)
	}
	argv, _ = runner.YnhRunner{Cfg: policy.Ynh{Harness: "."}}.Command(runner.Spec{TaskFile: "t", RunDir: "r"})
	if slices.Contains(argv, "--model") {
		t.Fatalf("no model was pinned: %v", argv)
	}
}

func TestYnhAutoApproveOnlyInAnImage(t *testing.T) {
	y := runner.YnhRunner{Cfg: policy.Ynh{Harness: ".", AutoApprove: "all"}}
	in, _ := y.Command(runner.Spec{InImage: true, TaskFile: "t", RunDir: "r"})
	out, _ := y.Command(runner.Spec{TaskFile: "t", RunDir: "r"})
	if !strings.Contains(strings.Join(in, " "), "--auto-approve all") || slices.Contains(out, "--auto-approve") {
		t.Fatalf("in an image %v; on the host %v", in, out)
	}
}

// TestYnhHostAutoApprove: the level the person asked for (start, shadow run) is passed on the
// host and ignored inside containment, where the lane's own auto_approve applies instead.
func TestYnhHostAutoApprove(t *testing.T) {
	y := runner.YnhRunner{Cfg: policy.Ynh{Harness: ".", AutoApprove: "all"}}
	host, _ := y.Command(runner.Spec{TaskFile: "t", RunDir: "r", HostAutoApprove: "edits"})
	if !strings.Contains(strings.Join(host, " "), "--auto-approve edits") || strings.Contains(strings.Join(host, " "), "--auto-approve all") {
		t.Errorf("on the host %v", host)
	}
	for _, s := range []runner.Spec{{InImage: true}, {Contained: true}} {
		s.TaskFile, s.RunDir, s.HostAutoApprove = "t", "r", "edits"
		argv, _ := y.Command(s)
		if !strings.Contains(strings.Join(argv, " "), "--auto-approve all") || strings.Contains(strings.Join(argv, " "), "--auto-approve edits") {
			t.Errorf("%+v: %v", s, argv)
		}
	}
}

func TestYnhInImage(t *testing.T) {
	y := runner.YnhRunner{Cfg: policy.Ynh{Harness: ".", Focus: "tidy"}}
	argv, err := y.Command(runner.Spec{InImage: true, TaskFile: "/run/ynf/task.md", RunDir: "/run/ynf", Focus: &runner.Focus{Prompt: "Tidy."}})
	if err != nil || argv[0] != "--task" || slices.Contains(argv, "agent") || slices.Contains(argv, "--harness") {
		t.Fatalf("in an agent image only flags are passed: %v %v", argv, err)
	}
	if y.Vendor() != "claude" || (runner.YnhRunner{Cfg: policy.Ynh{Vendor: "codex"}}).Vendor() != "codex" {
		t.Fatal("vendor default")
	}
	if !slices.Contains(runner.ModelHosts["claude"], "api.anthropic.com") {
		t.Fatal("claude's model host")
	}
}

func TestResolveFocus(t *testing.T) {
	dir := t.TempDir()
	if _, err := runner.ResolveFocus(dir, "tidy"); err == nil {
		t.Fatal("no manifest")
	}
	_ = os.MkdirAll(filepath.Join(dir, ".agents/harness"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".agents/harness/plugin.json"), []byte(`{"name":"h","focuses":{"tidy":{"prompt":"Fix lint.","profile":"p"},"empty":{"prompt":""}}}`), 0o644)
	f, err := runner.ResolveFocus(dir, "tidy")
	if err != nil || f.Prompt != "Fix lint." || f.Profile != "p" {
		t.Fatalf("%+v %v", f, err)
	}
	for _, name := range []string{"nope", "empty"} {
		if _, err := runner.ResolveFocus(dir, name); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	legacy := t.TempDir()
	_ = os.MkdirAll(filepath.Join(legacy, ".ynh-plugin"), 0o755)
	_ = os.WriteFile(filepath.Join(legacy, ".ynh-plugin/plugin.json"), []byte(`{"focuses":{"t":{"prompt":"x"}}}`), 0o644)
	if f, err := runner.ResolveFocus(legacy, "t"); err != nil || f.Prompt != "x" {
		t.Fatalf("a harness not yet on .agents/harness is still read: %+v %v", f, err)
	}
	bad := t.TempDir()
	_ = os.MkdirAll(filepath.Join(bad, ".agents/harness"), 0o755)
	_ = os.WriteFile(filepath.Join(bad, ".agents/harness/plugin.json"), []byte(`not json`), 0o644)
	if _, err := runner.ResolveFocus(bad, "t"); err == nil {
		t.Fatal("bad json")
	}
}

func TestReadHarnessPassthrough(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, ".agents/harness"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".agents/harness/plugin.json"), []byte(`{"env_passthrough":["ANTHROPIC_API_KEY","HTTPS_PROXY"]}`), 0o644)
	h, err := runner.ReadHarness(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.NotPassed([]string{"ANTHROPIC_API_KEY", "HTTPS_PROXY", "NO_PROXY", "NO_PROXY"}); len(got) != 1 || got[0] != "NO_PROXY" {
		t.Fatalf("%v", got)
	}
}

// TestALaneOnlyTightensItsHarness: budgets may only tighten the harness's own, and a sensor scope
// may only name a sensor the harness declares (ADR-006).
func TestALaneOnlyTightensItsHarness(t *testing.T) {
	h, err := runner.ParseManifest([]byte(`{"agent":{"max_turns":12,"max_tokens":1000,"max_wall":"30m"},"sensors":{"lint":{"source":{"command":"x"}},"test":{"source":{"command":"go test ./..."}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	ok := policy.Ynh{Budgets: &policy.Budgets{MaxTurns: 6, MaxTokens: 1000, MaxWall: "10m"}, SensorScope: map[string]string{"lint": "x"}}
	if err := h.CheckLane(ok); err != nil {
		t.Fatalf("a tighter lane refused: %v", err)
	}
	loose := policy.Ynh{Budgets: &policy.Budgets{MaxTurns: 20, MaxTokens: 2000, MaxWall: "1h"}, SensorScope: map[string]string{"docs": "x", "lint": "y"}}
	err = h.CheckLane(loose)
	for _, want := range []string{"max_turns 20 loosens the harness's 12", "max_tokens 2000 loosens the harness's 1000", "max_wall 1h loosens the harness's 30m", `sensor_scope names "docs"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v lacks %q", err, want)
		}
	}
	if err := h.CheckLane(policy.Ynh{Budgets: &policy.Budgets{MaxWall: "soon"}}); err == nil || !strings.Contains(err.Error(), "not a duration") {
		t.Errorf("a bad duration: %v", err)
	}
	var open runner.Harness // a harness without caps: any lane cap tightens it
	if err := open.CheckLane(policy.Ynh{Budgets: &policy.Budgets{MaxTurns: 99, MaxWall: "2h"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.ParseManifest([]byte(`{`)); err == nil {
		t.Fatal("a broken manifest parsed")
	}
}

// TestYnhUsage: what a ynh run spent and on what is read from its result, for comparing models
// and effort (ADR-011).
func TestYnhUsage(t *testing.T) {
	out := []byte(`{"exit_code":10,"reason":"turn cap reached (12/12)","backend":"claude","model":"opus","effort":"high","ynh_version":"0.9.0",
		"auto_approve":"edits","bound_by":"turns","harness":{"name":"lint","version":"1.4.0","sha":"abc"},
		"consumed":{"turns":12,"tokens":13261,"input_tokens":61,"output_tokens":13200,"cache_read_tokens":119551,"wall_ms":300000,"cost_usd":0.42}}`)
	r := runner.YnhRunner{}.Interpret(10, out, "")
	u := r.Usage
	if r.Outcome != runner.Budget || r.Model != "claude/opus" || u.Effort != "high" || u.Turns != 12 || u.Tokens != 13261 ||
		u.CostUSD != 0.42 || u.BoundBy != "turns" || u.Harness != "lint@1.4.0" || u.HarnessSHA != "abc" || u.RunnerVersion != "0.9.0" || u.AutoApprove != "edits" ||
		u.InputTokens != 61 || u.OutputTokens != 13200 || u.CacheReadTokens != 119551 || u.Backend != "claude" {
		t.Fatalf("%+v", r)
	}
}

// TestYnhFailedSensors: only sensors ynh reports as failed are kept, in its order; the other
// statuses (pass, reported, deferred, skipped, known) are not failures.
func TestYnhFailedSensors(t *testing.T) {
	out := []byte(`{"exit_code":1,"sensors":[
		{"name":"lint","kind":"command","status":"pass","exit_code":0},
		{"name":"unit-tests","kind":"command","status":"fail","exit_code":13},
		{"name":"docs","status":"known"},{"name":"review","status":"deferred"},
		{"name":"vet","status":"fail","exit_code":2}]}`)
	if got := (runner.YnhRunner{}).Interpret(1, out, "").FailedSensors; !slices.Equal(got, []string{"unit-tests", "vet"}) {
		t.Fatalf("%v", got)
	}
	if got := (runner.YnhRunner{}).Interpret(1, []byte(`{"exit_code":1}`), "").FailedSensors; got != nil {
		t.Fatalf("%v", got)
	}
}

// TestYnhWithNoModel: a run on the vendor's default model reports its backend but no model, so
// ynf records no model rather than guessing one.
func TestYnhWithNoModel(t *testing.T) {
	r := runner.YnhRunner{}.Interpret(0, []byte(`{"exit_code":0,"backend":"claude","effort":"medium","consumed":{"turns":1,"tokens":2060}}`), "")
	if r.Model != "" || r.Backend != "claude" {
		t.Fatalf("%+v", r)
	}
}

// TestYnhEffort: a lane's effort reaches ynh as --effort, and the effort the run was asked for is
// read back beside the one the backend reported.
func TestYnhEffort(t *testing.T) {
	argv, err := runner.YnhRunner{Cfg: policy.Ynh{Harness: ".", Effort: "low"}}.Command(runner.Spec{TaskFile: "t", RunDir: "r"})
	if err != nil || !strings.Contains(strings.Join(argv, " "), "--effort low") {
		t.Fatalf("%v %v", argv, err)
	}
	argv, _ = runner.YnhRunner{Cfg: policy.Ynh{Harness: "."}}.Command(runner.Spec{TaskFile: "t", RunDir: "r"})
	if slices.Contains(argv, "--effort") {
		t.Fatalf("no effort was asked for: %v", argv)
	}
	r := runner.YnhRunner{}.Interpret(0, []byte(`{"exit_code":0,"backend":"claude","effort":"medium","effort_requested":"low"}`), "")
	if r.Effort != "medium" || r.EffortRequested != "low" {
		t.Fatalf("%+v", r.Usage)
	}
}

// TestYnhMaxWall: ynh takes Go durations only, so a day count is converted before the call, a Go
// duration passes as written, and one ynf cannot read is refused before ynh is called.
func TestYnhMaxWall(t *testing.T) {
	for in, want := range map[string]string{"2d": "48h0m0s", "10m": "10m", "1h30m": "1h30m", "90s": "90s"} {
		y := runner.YnhRunner{Cfg: policy.Ynh{Harness: "h", Budgets: &policy.Budgets{MaxWall: in}}}
		argv, err := y.Command(runner.Spec{TaskFile: "t", RunDir: "r"})
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		i := slices.Index(argv, "--max-wall")
		if i < 0 || argv[i+1] != want {
			t.Errorf("max_wall %s: got %v, want --max-wall %s", in, argv, want)
		}
	}
	y := runner.YnhRunner{Cfg: policy.Ynh{Harness: "h", Budgets: &policy.Budgets{MaxWall: "soon"}}}
	if _, err := y.Command(runner.Spec{}); err == nil || !strings.Contains(err.Error(), `"soon"`) {
		t.Fatalf("invalid max_wall: %v", err)
	}
}

// TestYnhTrustFlag: --trust goes to `ynh agent run` for a folder run when asked, never inside an
// image, whose harness ynh accepted when it built it (ynf #241).
func TestYnhTrustFlag(t *testing.T) {
	y := runner.YnhRunner{Cfg: policy.Ynh{Harness: "/work/h"}}
	argv, err := y.Command(runner.Spec{TaskFile: "t", RunDir: "r", Trust: true})
	if err != nil || !slices.Contains(argv, "--trust") {
		t.Errorf("a folder run on a ynh with the gate should pass --trust: %v %v", argv, err)
	}
	argv, _ = y.Command(runner.Spec{TaskFile: "t", RunDir: "r"})
	if slices.Contains(argv, "--trust") {
		t.Errorf("--trust was not asked for: %v", argv)
	}
	argv, _ = y.Command(runner.Spec{TaskFile: "t", RunDir: "r", Trust: true, InImage: true})
	if slices.Contains(argv, "--trust") {
		t.Errorf("an image's harness is accepted at build; no --trust: %v", argv)
	}
}

// TestYnhUntrustedIsAnOperatorError: ynh's trust-gate refusal (exit 1, error_code untrusted) ends
// as operator_error, never retried, and its detail says why.
func TestYnhUntrustedIsAnOperatorError(t *testing.T) {
	out := []byte(`{"exit_code":1,"error_code":"untrusted","reason":"refusing to run chain: ynh trust accept local/chain"}`)
	for _, exit := range []int{1, 20} {
		r := runner.YnhRunner{}.Interpret(exit, out, "")
		if r.Outcome != runner.OperatorError || !strings.HasPrefix(r.Detail, "untrusted: refusing to run chain") {
			t.Errorf("exit %d: %+v", exit, r)
		}
	}
}

// TestFloatingIncludes: a remote include is held to a full SHA; an include of the harness's own
// repository, and one pinned at a full SHA, are not listed.
func TestFloatingIncludes(t *testing.T) {
	sha := strings.Repeat("a", 40)
	h, err := runner.ParseManifest([]byte(`{"includes":[
		{"git":"github.com/o/floats"},
		{"git":"github.com/o/tagged","ref":"v1"},
		{"git":"github.com/o/short","ref":"3f9c2e1"},
		{"git":"github.com/o/pinned","ref":"` + sha + `"},
		{"git":"."},{"local":"./x"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got := h.FloatingIncludes()
	if len(got) != 3 || !strings.HasPrefix(got[0], "github.com/o/floats: no ref") || !strings.HasPrefix(got[1], "github.com/o/tagged@v1") || !strings.HasPrefix(got[2], "github.com/o/short@3f9c2e1") {
		t.Errorf("%q", got)
	}
	if h.CheckIncludes() == nil {
		t.Error("floating includes should be refused")
	}
	ok, _ := runner.ParseManifest([]byte(`{"includes":[{"git":"github.com/o/pinned","ref":"` + sha + `"}]}`))
	if err := ok.CheckIncludes(); err != nil {
		t.Error(err)
	}
}

func TestDetectionTrusts(t *testing.T) {
	for _, c := range []struct {
		d    runner.Detection
		want bool
	}{
		{runner.Detection{Found: true, Capabilities: "0.11.0"}, true},
		{runner.Detection{Found: true, Capabilities: "0.12.0"}, true},
		{runner.Detection{Found: true, Capabilities: "0.10.0"}, false},
		{runner.Detection{Capabilities: "0.11.0"}, false},
	} {
		if got := c.d.Trusts(); got != c.want {
			t.Errorf("%+v: %v", c.d, got)
		}
	}
}

// TestYnhBackend: a lane's vendor is passed as --backend, on the host and in an agent image, and a
// lane without one passes claude, the vendor whose host its network lets through.
func TestYnhBackend(t *testing.T) {
	for _, inImage := range []bool{false, true} {
		for _, vendor := range []string{"", "claude", "codex", "cursor", "opencode"} {
			y := runner.YnhRunner{Cfg: policy.Ynh{Harness: ".", Vendor: vendor}}
			argv, err := y.Command(runner.Spec{InImage: inImage, TaskFile: "t", RunDir: "r"})
			if err != nil {
				t.Fatal(err)
			}
			i := slices.Index(argv, "--backend")
			want := vendor
			if want == "" {
				want = "claude"
			}
			if i < 0 || argv[i+1] != want || y.Vendor() != want {
				t.Errorf("in image %v, vendor %q: %v", inImage, vendor, argv)
			}
		}
	}
	if _, ok := runner.ModelHosts["copilot"]; ok {
		t.Error("ynh agent run has no copilot backend")
	}
}

// Only ynh's worker error saying authentication failed is a rejected key; the same words from a
// run that got further, or another worker error, are not.
func TestYnhRejectedKey(t *testing.T) {
	const auth = `{"reason":"worker error: codex: 401 Unauthorized (authentication failed: does the harness env_passthrough pass the vendor's credentials?)"}`
	for _, c := range []struct {
		exit    int
		stdout  string
		outcome string
		blocked string
	}{
		{20, auth, runner.OperatorError, runner.BlockedKeyRejected},
		{13, auth, runner.Stuck, ""},
		{20, `{"reason":"worker error: claude: exited 1"}`, runner.Error, ""},
	} {
		r := runner.YnhRunner{}.Interpret(c.exit, []byte(c.stdout), t.TempDir())
		if r.Outcome != c.outcome || r.Blocked != c.blocked {
			t.Errorf("exit %d %s: %s %q", c.exit, c.stdout, r.Outcome, r.Blocked)
		}
	}
}
