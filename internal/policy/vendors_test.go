package policy

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// vendorLane is a file with one ynh lane, x, built from defaults.ynh and the lane's run.ynh and runner.
func vendorLane(defaults, ynh, runner string) string {
	doc := "version: 1\ndefaults:\n  ynh: " + defaults + "\nlanes:\n  x:\n    kind: originate\n" +
		"    intake: [{github.search: q, every: 1m}]\n    when: {converged: open_pr}\n    run:\n      env: [GH_READ_TOKEN]\n" +
		"      ynh: " + ynh + "\n"
	if runner != "" {
		doc += "      runner: " + runner + "\n      command: {argv: [\"true\"]}\n"
	}
	return doc
}

func TestDefaultsYnhApplyToYnhLanesAndTheLaneWins(t *testing.T) {
	const defaults = "{vendor: claude, model: balanced, effort: medium}"
	for _, c := range []struct{ ynh, runner, vendor, model, effort string }{
		{"{harness: .}", "", "claude", "balanced", "medium"},
		{"{harness: ., vendor: codex, model: deep, effort: high}", "ynh", "codex", "deep", "high"},
		{"{harness: ., model: claude-sonnet-5-5}", "", "claude", "claude-sonnet-5-5", "medium"},
		{"{harness: .}", "command", "", "", ""},
	} {
		f, err := Load([]byte(vendorLane(defaults, c.ynh, c.runner)))
		if err != nil {
			t.Fatal(err)
		}
		y := f.Lanes["x"].Run.Ynh
		if y.Vendor != c.vendor || y.Model != c.model || y.Effort != c.effort {
			t.Errorf("%s runner %q: got %s %s %s", c.ynh, c.runner, y.Vendor, y.Model, y.Effort)
		}
	}
	for _, bad := range []string{"{vendor: copilot}", "{effort: max}", "{model: -x}", "{harness: .}"} {
		if _, err := Load([]byte(vendorLane(bad, "{harness: .}", ""))); err == nil {
			t.Errorf("defaults.ynh %s was taken", bad)
		}
	}
}

func TestAVendorsListNeedsTheLanesOwnVendorInIt(t *testing.T) {
	const list = "vendors: {claude: {env: [ANTHROPIC_API_KEY]}, codex: {env: [OPENAI_API_KEY]}}"
	for _, c := range []struct{ defaults, ynh, runner, code string }{
		{"{}", "{harness: ., " + list + "}", "", CodeVendorUnnamed},
		{"{}", "{harness: ., vendor: cursor, " + list + "}", "", CodeVendorUnlisted},
		{"{vendor: cursor}", "{harness: ., " + list + "}", "ynh", CodeVendorUnlisted},
		{"{vendor: claude}", "{harness: ., " + list + "}", "", ""},
		{"{}", "{harness: ., vendor: codex, " + list + "}", "", ""},
		{"{}", "{harness: ., " + list + "}", "command", ""},
	} {
		doc := []byte(vendorLane(c.defaults, c.ynh, c.runner))
		_, err := Load(doc)
		s := mustShow(t, string(doc), "")
		if c.code == "" {
			if err != nil || !s.Complete {
				t.Errorf("%s %s: %v %+v", c.defaults, c.ynh, err, s.Problems)
			}
			continue
		}
		var bad *InvalidError
		if !errors.As(err, &bad) || !strings.Contains(err.Error(), "lane x: ") || len(bad.Problems) != 1 {
			t.Fatalf("%s %s: %v", c.defaults, c.ynh, err)
		}
		for _, p := range [][]Problem{bad.Problems, s.Problems} {
			if len(p) != 1 || p[0].Code != c.code || p[0].Path != "/lanes/x/run/ynh/vendor" || p[0].Message == "" {
				t.Errorf("%s %s: %+v", c.defaults, c.ynh, p)
			}
		}
	}
	for _, bad := range []string{"{}", "{copilot: {}}", "{claude: {env: [lower]}}", "{claude: {key: X}}"} {
		if _, err := Load([]byte(vendorLane("{vendor: claude}", "{harness: ., vendors: "+bad+"}", ""))); err == nil {
			t.Errorf("vendors %s was taken", bad)
		}
	}
}

func TestRunEnvIsRunEnvAndTheLanesVendorsKeys(t *testing.T) {
	f, err := Load([]byte(vendorLane("{vendor: codex}",
		"{harness: ., vendors: {claude: {env: [ANTHROPIC_API_KEY]}, codex: {env: [OPENAI_API_KEY, GH_READ_TOKEN]}}}", "")))
	if err != nil {
		t.Fatal(err)
	}
	r := f.Lanes["x"].Run
	if got := r.RunEnv(true); !slices.Equal(got, []string{"GH_READ_TOKEN", "OPENAI_API_KEY"}) {
		t.Errorf("on ynh: %v", got)
	}
	if got := r.RunEnv(false); !slices.Equal(got, []string{"GH_READ_TOKEN"}) {
		t.Errorf("on the command runner: %v", got)
	}
}

func TestShowSaysDefaultsYnhIsFromDefaults(t *testing.T) {
	s := mustShow(t, vendorLane("{vendor: claude, model: fast, effort: low}", "{harness: ., effort: high}", ""), "")
	l := s.Lanes["x"]
	everyLeafHasASource(t, l)
	for p, want := range map[string]string{
		"/run/ynh/vendor": SourceDefaults, "/run/ynh/model": SourceDefaults, "/run/ynh/effort": SourceLane,
	} {
		if l.Sources[p] != want {
			t.Errorf("%s: source %q, want %q", p, l.Sources[p], want)
		}
	}
	if slices.Contains(noteCodes(l), CodeVendorNotSet) {
		t.Errorf("a vendor from defaults still says none is set: %v", l.Notes)
	}
	over := mustShow(t, "version: 1\nlanes: {x: {kind: originate}}\n", vendorLane("{model: deep}", "{harness: .}", ""))
	if got := over.Lanes["x"].Sources["/run/ynh/model"]; got != SourceConfigDefaults {
		t.Errorf("model from the base file's defaults: source %q", got)
	}
}
