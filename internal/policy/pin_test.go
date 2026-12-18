package policy_test

import (
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/policy"
)

func TestParsePin(t *testing.T) {
	for _, c := range []struct {
		in        string
		repo, ref string
		clone     string // the repository as the clone tools are given it; repo when empty
		ok        bool
		err       string
	}{
		{in: "github.com/org/harness@v1.2.0", repo: "github.com/org/harness", ref: "v1.2.0", clone: "https://github.com/org/harness", ok: true},
		{in: "https://github.com/org/harness.git@3f9c2e1", repo: "https://github.com/org/harness.git", ref: "3f9c2e1", ok: true},
		{in: "file:///srv/harness.git@v1", repo: "file:///srv/harness.git", ref: "v1", ok: true},
		{in: "git@github.com:org/harness@release/1.0", repo: "git@github.com:org/harness", ref: "release/1.0", ok: true},
		// Not pins: a folder, an installed id with or without a version, an address with no ref.
		{in: "."},
		{in: "tools/harness"},
		{in: "local/named"},
		{in: "local/named@1.0"},
		{in: "david@my-registry"},
		{in: "git@github.com:org/harness"},
		{in: "github.com/org/harness"},
		// Shaped like pins, and wrong.
		{in: "github.com/org/harness@", err: "pin it to a tag or commit"},
		{in: "github.com/org/harness@--force", err: "pin it to a tag or commit"},
		{in: "github.com/org/harness@v 1", err: "pin it to a tag or commit"},
		{in: "-x://y@v1", err: "looks like a flag"},
	} {
		p, ok, err := policy.ParsePin(c.in)
		switch {
		case c.err != "":
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: %v, want %q", c.in, err, c.err)
			}
		case err != nil || ok != c.ok || p.Repo != c.repo || p.Ref != c.ref:
			t.Errorf("%q: %+v %v %v, want %q %q %v", c.in, p, ok, err, c.repo, c.ref, c.ok)
		case ok && (c.clone == "" && (p.CloneURL() != c.repo || p.URL != "") || c.clone != "" && (p.CloneURL() != c.clone || p.URL != c.clone)):
			t.Errorf("%q: clone %q url %q, want %q", c.in, p.CloneURL(), p.URL, c.clone)
		}
	}
}

func TestPinCloneURL(t *testing.T) {
	for in, want := range map[string]string{
		"github.com/org/harness":         "https://github.com/org/harness",
		"https://github.com/org/h.git":   "https://github.com/org/h.git",
		"file:///srv/harness.git":        "file:///srv/harness.git",
		"git@github.com:org/harness":     "git@github.com:org/harness",
		"ssh://git@github.com/org/h.git": "ssh://git@github.com/org/h.git",
	} {
		p := policy.Pin{Repo: in, Ref: "v1"}
		if p.CloneURL() != want || p.Resolved() != want+"@v1" || p.String() != in+"@v1" {
			t.Errorf("%q: %q %q %q", in, p.CloneURL(), p.Resolved(), p.String())
		}
	}
}

func TestLoadRefusesAnUnusablePin(t *testing.T) {
	doc := `version: 1
lanes:
  a:
    kind: originate
    intake: [{github.search: "label:x", every: 5m}]
    run:
      runner: ynh
      executor: process
      ynh: {harness: "github.com/org/harness@"}
    when: {converged: open_pr}
`
	if _, err := policy.Load([]byte(doc)); err == nil || !strings.Contains(err.Error(), "lane a: run.ynh.harness") {
		t.Fatalf("%v", err)
	}
	good := strings.Replace(doc, `harness@"`, `harness@v1"`, 1)
	f, err := policy.Load([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if p := f.Pins()["a"]; p.Repo != "github.com/org/harness" || p.Ref != "v1" || p.String() != "github.com/org/harness@v1" {
		t.Errorf("%+v", p)
	}
}

func TestLoadRefusesAFocusOnAnInstalledHarness(t *testing.T) {
	doc := `version: 1
lanes:
  a:
    kind: originate
    intake: [{github.search: "label:x", every: 5m}]
    run:
      runner: ynh
      executor: process
      ynh: {harness: "local/chain@1.0", focus: tidy}
    when: {converged: open_pr}
`
	_, err := policy.Load([]byte(doc))
	if err == nil || !strings.Contains(err.Error(), `lane a: focus "tidy": the harness local/chain@1.0 cannot be read`) {
		t.Fatalf("%v", err)
	}
	if _, err := policy.Load([]byte(strings.Replace(doc, ", focus: tidy", "", 1))); err != nil {
		t.Fatalf("an installed id without a focus: %v", err)
	}
	pinned := strings.Replace(doc, "local/chain@1.0", "github.com/org/harness@v1", 1)
	if _, err := policy.Load([]byte(pinned)); err != nil {
		t.Fatalf("a pinned harness with a focus: %v", err)
	}
}

func TestLoadAllowsAFocusOnAnInstalledHarnessInAnImage(t *testing.T) {
	const image = "ghcr.io/eyelock/ynh-lint@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for name, run := range map[string]string{
		"docker with an image": "executor: docker\n      image: " + image,
		"ci-inline":            "executor: ci-inline",
	} {
		doc := "version: 1\nlanes:\n  a:\n    kind: originate\n    intake: [{github.search: \"label:x\", every: 5m}]\n" +
			"    run:\n      runner: ynh\n      " + run + "\n      ynh: {harness: \"eyelock/ynh-lint@1.4\", focus: tidy}\n" +
			"    when: {converged: open_pr}\n"
		if _, err := policy.Load([]byte(doc)); err != nil {
			t.Errorf("%s: an installed id with a focus: %v", name, err)
		}
	}
}

func TestLoadLeavesAnInstalledIdWithNoVersionToTheRun(t *testing.T) {
	doc := `version: 1
lanes:
  a:
    kind: originate
    intake: [{github.search: "label:x", every: 5m}]
    run:
      runner: ynh
      executor: process
      ynh: {harness: "local/chain", focus: tidy}
    when: {converged: open_pr}
`
	if _, err := policy.Load([]byte(doc)); err != nil {
		t.Fatalf("an id with no version looks like a folder path and is the run's to judge: %v", err)
	}
}
