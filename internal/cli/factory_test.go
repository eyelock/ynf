package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFactoryInitThenLanesAddValidates(t *testing.T) {
	root := filepath.Join(t.TempDir(), "config")
	file := filepath.Join(root, ".agents", "factory", "factory.yaml")

	code, v := editJSON(t, "", "factory", "init", root, "--repo", "o/a", "--dry-run")
	if code != ExitOK || v.Saved || !v.Complete {
		t.Fatal(code, v)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("a dry run wrote")
	}
	code, v = editJSON(t, "", "factory", "init", root, "--repo", "o/a", "--repo=o/b", "--title", "Payments", "--description", "Money")
	if code != ExitOK || !v.Saved || !v.Complete {
		t.Fatal(code, v)
	}
	if got := contents(t, file); got != "version: 1\ntitle: Payments\ndescription: Money\nrepos:\n  - o/a\n  - o/b\n" {
		t.Errorf("%q", got)
	}
	if entries, _ := os.ReadDir(filepath.Dir(file)); len(entries) != 1 {
		t.Error(entries)
	}

	lanes := filepath.Join(filepath.Dir(file), "lanes.yaml")
	if code, v = editJSON(t, "", "lanes", "add", "tidy", "--starter", "command", "--file", lanes); code != ExitOK {
		t.Fatal(code, v)
	}
	if code, out, errs := runLocal(t, "lanes", "validate", "--file", lanes); code != ExitOK {
		t.Fatal(code, out, errs)
	}
	_, out, _ := runLocal(t, "--format", "json", "factory", "show", "--file", file)
	var shown struct {
		Complete  bool
		Effective struct{ Title, Description string }
	}
	if err := json.Unmarshal([]byte(out), &shown); err != nil || !shown.Complete || shown.Effective.Title != "Payments" || shown.Effective.Description != "Money" {
		t.Error(err, out)
	}
}

func TestFactoryInitRefuses(t *testing.T) {
	for _, dir := range []string{".agents/factory", ".ynh/ynf", ".ynm/ynf", ".ynf"} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		code, v := editJSON(t, "", "factory", "init", root, "--repo", "o/a")
		if code != ExitPolicy || v.Error.Reason != "factory_exists" || !strings.Contains(v.Error.Message, dir) {
			t.Error(dir, code, v)
		}
		if _, err := os.Stat(filepath.Join(root, ".agents", "factory", "factory.yaml")); !os.IsNotExist(err) {
			t.Error(dir, "written")
		}
	}
	root := t.TempDir()
	for _, args := range [][]string{
		{"factory", "init", root},
		{"factory", "init", root, "--repo", "o/a", "--title="},
		{"factory", "init", root, root, "--repo", "o/a"},
		{"factory", "init", root, "--repo", "o/a", "--file", "x"},
	} {
		if code, _, errs := runLocal(t, args...); code != ExitUsage {
			t.Error(args, code, errs)
		}
	}
	code, v := editJSON(t, "", "factory", "init", root, "--repo", "nope")
	if code != ExitPolicy || v.Error.Reason != "invalid" || len(v.Error.Problems) != 1 || v.Error.Problems[0]["path"] != "/repos/0" {
		t.Error(code, v)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Error(entries)
	}
}

func TestFactoryEdit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "factory.yaml")
	const before = "version: 1\nrepos:\n  - o/a\n"
	if err := os.WriteFile(file, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	const changes = `[{"op":"set","path":"/repos","value":["o/a","o/b"]},{"op":"set","path":"/title","value":"T"},{"op":"set","path":"/description","value":"D"}]`

	code, v := editJSON(t, changes, "factory", "edit", "--file", file, "--expect", "sha256:00")
	if code != ExitStale || v.Error.Reason != "stale_file" || contents(t, file) != before {
		t.Fatal(code, v)
	}
	code, dry := editJSON(t, changes, "factory", "edit", "--file", file, "--dry-run")
	if code != ExitOK || dry.Saved || contents(t, file) != before {
		t.Fatal(code, dry)
	}
	_, out, _ := runLocal(t, "--format", "json", "factory", "show", "--file", file)
	var shown editOut
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatal(err)
	}
	code, v = editJSON(t, changes, "factory", "edit", "--file", file, "--expect", shown.Fingerprint)
	if code != ExitOK || !v.Saved || v.Fingerprint != dry.Fingerprint {
		t.Fatal(code, v)
	}
	if got := contents(t, file); got != "version: 1\nrepos:\n  - o/a\n  - o/b\ntitle: T\ndescription: D\n" {
		t.Errorf("%q", got)
	}

	after := contents(t, file)
	code, v = editJSON(t, `[{"op":"set","path":"/repos","value":[]}]`, "factory", "edit", "--file", file)
	if code != ExitPolicy || v.Error.Reason != "invalid" || len(v.Error.Problems) == 0 || contents(t, file) != after {
		t.Error(code, v)
	}
	if code, out, errs := runStdin(t, `[{"op":"unset","path":"/title"}]`, "factory", "edit", "--file", file); code != ExitOK || !strings.Contains(out, "saved") {
		t.Error(code, out, errs)
	}
	for _, args := range [][]string{{"factory", "edit"}, {"factory", "edit", "--file", file, "--base", file}, {"factory", "edit", "--file", file, "--expect="}, {"factory", "nope"}} {
		if code, _, errs := runLocal(t, args...); code != ExitUsage {
			t.Error(args, code, errs)
		}
	}
}

func TestVersionListsFactoryEditAndInit(t *testing.T) {
	if _, out, _ := runLocal(t, "--format", "json", "version"); !strings.Contains(out, `"factory-edit"`) || !strings.Contains(out, `"factory-init"`) {
		t.Error(out)
	}
}
