package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLanesAddCreatesAndCopies(t *testing.T) {
	file := filepath.Join(t.TempDir(), "lanes.yaml")
	code, v := editJSON(t, "", "lanes", "add", "a", "--starter", "command", "--file", file, "--dry-run")
	if _, err := os.Stat(file); code != 0 || v.Saved || !os.IsNotExist(err) {
		t.Fatalf("dry run: %d %+v %v", code, v, err)
	}
	code, v = editJSON(t, "", "lanes", "add", "a", "--starter", "command", "--file", file)
	if code != 0 || !v.Saved || !v.Complete || v.Fingerprint != shownFingerprint(t, file) || len(v.Lanes) != 1 {
		t.Fatalf("%d %+v", code, v)
	}
	if code, out, errs := runLocal(t, "lanes", "validate", "--file", file); code != 0 {
		t.Fatalf("validate: %d %s %s", code, out, errs)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("mode: %v %v", info, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}

	before := v.Fingerprint
	code, v = editJSON(t, "", "lanes", "add", "b", "--copy", "a", "--file", file, "--expect", before)
	if code != 0 || !v.Saved {
		t.Fatalf("%d %+v", code, v)
	}
	now := contents(t, file)
	code, v = editJSON(t, "", "lanes", "add", "c", "--copy", "a", "--file", file, "--expect", before)
	if code != ExitStale || v.Error.Reason != "stale_file" || contents(t, file) != now {
		t.Errorf("%d %+v", code, v)
	}
	code, v = editJSON(t, "", "lanes", "add", "a", "--copy", "b", "--file", file)
	if code != ExitPolicy || v.Error.Reason != "lane_exists" || contents(t, file) != now {
		t.Errorf("%d %+v", code, v)
	}
	// A file that already has a mistake can be added to.
	other := writeFile(t, "other.yaml", strings.Replace(now, "kind: originate", "kind: nope", 1))
	code, v = editJSON(t, "", "lanes", "add", "c", "--from", file, "a", "--file", other)
	if code != 0 || !v.Saved || v.Complete {
		t.Errorf("%d %+v", code, v)
	}
	// Text output says what was added.
	if code, out, errs := runLocal(t, "lanes", "add", "d", "--copy", "a", "--file", file); code != 0 || !strings.Contains(out, "lane d") {
		t.Errorf("%d %s %s", code, out, errs)
	}
	code, v = editJSON(t, "", "lanes", "add", "a", "--starter", "command", "--file", file+".new", "--expect", before)
	if code != ExitStale {
		t.Errorf("%d %+v", code, v)
	}
	code, v = editJSON(t, "", "lanes", "add", "a", "--starter", "agent", "--file", filepath.Join(filepath.Dir(file), "no", "lanes.yaml"))
	if code != ExitPolicy || v.Error.Reason != "unwritable" {
		t.Errorf("%d %+v", code, v)
	}
}

func TestLanesAddErrors(t *testing.T) {
	file := writeFile(t, "lanes.yaml", editFile)
	bad := writeFile(t, "bad.yaml", ":\n :[")
	for _, c := range []struct {
		args          []string
		reason, input string
	}{
		{[]string{"n", "--from", bad, "a", "--file", file}, "not_yaml", "from"},
		{[]string{"n", "--from", file + ".none", "a", "--file", file}, "unreadable", "from"},
		{[]string{"n", "--copy", "a", "--file", bad}, "not_yaml", "file"},
		{[]string{"n", "--copy", "a", "--file", file, "--base", bad}, "not_yaml", "base"},
		{[]string{"n", "--copy", "a", "--file", file, "--base", file + ".none"}, "unreadable", "base"},
		{[]string{"n", "--copy", "a", "--file", filepath.Dir(file)}, "unreadable", "file"},
	} {
		code, v := editJSON(t, "", append([]string{"lanes", "add"}, c.args...)...)
		if code != ExitPolicy || v.Error.Reason != c.reason || v.Error.Input != c.input {
			t.Errorf("%v: %d %+v", c.args, code, v.Error)
		}
	}
	for _, args := range [][]string{
		{"n", "--copy", "a"},
		{"--copy", "a", "--file", file},
		{"n", "--file", file},
		{"n", "--copy", "a", "--starter", "agent", "--file", file},
		{"n", "--from", file, "--file", file},
		{"n", "--copy", "", "--file", file},
		{"n", "--copy", "a", "--file", file, "--expect", ""},
		{"n", "--nope", "--file", file},
	} {
		if code, _, _ := runLocal(t, append([]string{"lanes", "add"}, args...)...); code != ExitUsage {
			t.Errorf("%v: %d", args, code)
		}
	}
	if contents(t, file) != editFile {
		t.Error("changed")
	}
}

func TestLanesStarters(t *testing.T) {
	code, out, errs := runLocal(t, "--format", "json", "lanes", "starters")
	if code != 0 || !strings.Contains(out, `"name": "command"`) && !strings.Contains(out, `"name":"command"`) || !strings.Contains(out, "description") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if code, out, _ = runLocal(t, "lanes", "starters"); code != 0 || !strings.Contains(out, "agent") {
		t.Errorf("%d %s", code, out)
	}
	if code, _, _ = runLocal(t, "lanes", "starters", "x"); code != ExitUsage {
		t.Errorf("%d", code)
	}
}
