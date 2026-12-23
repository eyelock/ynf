package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runLocal runs ynf with a home that holds no config.yaml, and no token.
func runLocal(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YNF_CONFIG", "")
	t.Setenv("YNF_FORMAT", "")
	t.Setenv("GITHUB_TOKEN", "")
	var out, errs bytes.Buffer
	code := Run(context.Background(), args, &out, &errs)
	return code, out.String(), errs.String()
}

func writeFile(t *testing.T, name, doc string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLanesShowFile(t *testing.T) {
	file := writeFile(t, "lanes.yaml", "version: 1\nlanes:\n  shared: {enabled: false}\n")
	base := writeFile(t, "base.yaml", "version: 1\nlanes:\n  shared: {kind: originate, intake: [{github.search: q, every: 1m}], run: {ynh: {harness: 'github.com/o/h@0123456789abcdef0123456789abcdef01234567'}}, when: {converged: open_pr}}\n  other: {kind: adopt}\n")

	type shown struct {
		File, Base, Fingerprint string
		Complete                bool
		Lanes                   map[string]struct {
			Set, Effective map[string]any
			Sources        map[string]string
			Notes          []map[string]string
		}
		Problems   []map[string]string
		NotChecked []map[string]string `json:"not_checked"`
	}
	read := func(args ...string) shown {
		t.Helper()
		code, out, errs := runLocal(t, args...)
		var s shown
		if code != 0 || json.Unmarshal([]byte(out), &s) != nil {
			t.Fatalf("%v: %d %s %s", args, code, out, errs)
		}
		return s
	}
	alone := read("--format", "json", "lanes", "show", "--file", file)
	if alone.Complete || len(alone.Problems) == 0 || alone.File != file || alone.Base != "" || alone.Lanes["shared"].Sources["/enabled"] != "lane" {
		t.Fatalf("%+v", alone)
	}
	// --format and the lane may come after the flags.
	over := read("lanes", "show", "--file="+file, "shared", "--base", base, "--format", "json")
	if len(over.Lanes) != 1 || over.Lanes["shared"].Sources["/kind"] != "config-lane" || over.Base != base || len(over.Lanes["shared"].Notes) != 2 {
		t.Fatalf("%+v", over)
	}
	if over.Fingerprint != alone.Fingerprint {
		t.Error("the fingerprint is of --file only")
	}
	if len(over.NotChecked) != 1 || over.NotChecked[0]["path"] != "/lanes/shared/run/ynh/harness" || over.NotChecked[0]["code"] != "pinned_ref_not_read" {
		t.Errorf("%+v", over.NotChecked)
	}

	code, out, errs := runLocal(t, "lanes", "show", "--file", file, "--base", base)
	for _, want := range []string{"lane other", "(only in the base file)", "lane shared", "/kind", "config-lane", "note: run.ynh.vendor", "problems:", "not checked:"} {
		if !strings.Contains(out, want) {
			t.Errorf("%d %s: no %q in\n%s", code, errs, want, out)
		}
	}
}

func TestLocalShowErrors(t *testing.T) {
	ok := writeFile(t, "lanes.yaml", "version: 1\nlanes: {a: {}}\n")
	bad := writeFile(t, "bad.yaml", "a: [")
	for _, c := range []struct {
		args   []string
		code   int
		reason string
		input  string
	}{
		{[]string{"lanes", "show", "--file", "nope"}, ExitPolicy, "unreadable", "file"},
		{[]string{"lanes", "show", "--file", ok, "--base", "nope"}, ExitPolicy, "unreadable", "base"},
		{[]string{"lanes", "show", "--file", bad}, ExitPolicy, "not_yaml", "file"},
		{[]string{"lanes", "show", "--file", ok, "--base", bad}, ExitPolicy, "not_yaml", "base"},
		{[]string{"lanes", "show", "--file", ok, "b"}, ExitPolicy, "no_such_lane", ""},
		{[]string{"lanes", "validate", "--file", ok}, ExitPolicy, "invalid", ""},
		{[]string{"factory", "show", "--file", "nope"}, ExitPolicy, "unreadable", "file"},
		{[]string{"factory", "show", "--file", bad}, ExitPolicy, "not_yaml", "file"},
		{[]string{"lanes", "show", "--file", ok, "a", "b"}, ExitUsage, "", ""},
		{[]string{"lanes", "show", "--file", ok, "--repo", "o/r"}, ExitUsage, "", ""},
		{[]string{"lanes", "show", "--file", ""}, ExitUsage, "", ""},
		{[]string{"lanes", "show", "--base", ok}, ExitUsage, "", ""},
		{[]string{"lanes", "show", "--file", ok, "--base", ""}, ExitUsage, "", ""},
		{[]string{"lanes", "show", "--nope"}, ExitUsage, "", ""},
		{[]string{"factory"}, ExitUsage, "", ""},
		{[]string{"factory", "show"}, ExitUsage, "", ""},
		{[]string{"factory", "show", "--nope"}, ExitUsage, "", ""},
		{[]string{"schema"}, ExitUsage, "", ""},
		{[]string{"schema", "config"}, ExitUsage, "", ""},
		{[]string{"schema", "--nope"}, ExitUsage, "", ""},
		{[]string{"version", "--nope"}, ExitUsage, "", ""},
	} {
		code, out, errs := runLocal(t, append([]string{"--format", "json"}, c.args...)...)
		var got struct {
			Error struct {
				Code     int
				Message  string
				Reason   string
				Input    string
				Problems []map[string]string
			}
		}
		if code != c.code || json.Unmarshal([]byte(out), &got) != nil || got.Error.Code != c.code || got.Error.Reason != c.reason || got.Error.Message == "" {
			t.Errorf("%v: %d %s %s", c.args, code, out, errs)
		}
		if got.Error.Input != c.input {
			t.Errorf("%v: input %q, want %q", c.args, got.Error.Input, c.input)
		}
		if c.reason == "not_yaml" && (len(got.Error.Problems) != 1 || got.Error.Problems[0]["code"] != "not_yaml") {
			t.Errorf("%v: %s", c.args, out)
		}
		if c.reason == "invalid" && (len(got.Error.Problems) == 0 || got.Error.Problems[0]["path"] == "") {
			t.Errorf("%v: no problems: %s", c.args, out)
		}
	}
}

func TestFactoryShowFileTitleAndDescription(t *testing.T) {
	file := writeFile(t, "factory.yaml", "version: 1\ntitle: Docs\ndescription: Writes the docs\nrepos: [o/r]\n")
	code, out, errs := runLocal(t, "factory", "show", "--file", file)
	if code != 0 || !strings.Contains(out, `"Docs"`) || !strings.Contains(out, `"Writes the docs"`) {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	code, out, errs = runLocal(t, "factory", "show", "--file", file, "--format", "json")
	if code != 0 || !strings.Contains(out, `"title": "Docs"`) || !strings.Contains(out, `"/description": "file"`) {
		t.Fatalf("%d %s %s", code, out, errs)
	}
}

func TestFactoryShowFileSchemaAndFeatures(t *testing.T) {
	file := writeFile(t, "factory.yaml", "version: 1\nrepos: [o/r]\n")
	code, out, errs := runLocal(t, "factory", "show", "--file", file, "--format", "json")
	if code != 0 || !strings.Contains(out, `"complete": true`) || !strings.Contains(out, `"/repos": "file"`) || !strings.Contains(out, `"fingerprint": "sha256:`) {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	code, out, _ = runLocal(t, "factory", "show", "--file", writeFile(t, "factory.yaml", "version: 1\n"))
	if code != 0 || !strings.Contains(out, "/repos: required, and missing") {
		t.Fatalf("%d %s", code, out)
	}
	for _, name := range []string{"lanes", "factory"} {
		code, out, _ := runLocal(t, "schema", name, "--format", "json")
		var s map[string]any
		if code != 0 || json.Unmarshal([]byte(out), &s) != nil || s["title"] != "ynf "+name {
			t.Errorf("%s: %d %.200s", name, code, out)
		}
	}
	for _, args := range [][]string{{"version", "--format", "json"}, {"--format", "json", "version"}} {
		_, out, _ := runLocal(t, args...)
		for _, want := range []string{`"version"`, `"features"`, `"lanes-show-file"`, `"factory-show-file"`, `"schema"`, `"lanes-add"`,
			`"lanes-vendor-defaults"`, `"lanes-vendors"`, `"factory-title"`} {
			if !strings.Contains(out, want) {
				t.Errorf("%v: no %s in %s", args, want, out)
			}
		}
	}
}
