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

const editFile = "version: 1\nlanes:\n  a:\n    kind: originate\n    intake: [{github.search: q, every: 1m}]\n    run: {command: {argv: [x]}}\n    when: {converged: open_pr}   # keep\n  b:\n    kind: originate\n    intake: [{github.search: q, every: 1m}]\n    run: {command: {argv: [x]}}\n    when: {converged: open_pr}\n"

// runStdin runs ynf as runLocal does, with something on standard input.
func runStdin(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YNF_CONFIG", "")
	t.Setenv("YNF_FORMAT", "")
	var out, errs bytes.Buffer
	code := RunIn(context.Background(), args, strings.NewReader(stdin), &out, &errs)
	return code, out.String(), errs.String()
}

type editOut struct {
	Saved       bool
	Fingerprint string
	Complete    bool
	Lanes       map[string]json.RawMessage
	Notices     []map[string]string
	Error       struct {
		Code     int
		Reason   string
		Input    string
		Message  string
		Problems []map[string]string
	}
}

func editJSON(t *testing.T, stdin string, args ...string) (int, editOut) {
	t.Helper()
	code, out, errs := runStdin(t, stdin, append([]string{"--format", "json"}, args...)...)
	var v editOut
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%v: %v %s %s", args, err, out, errs)
	}
	return code, v
}

func contents(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func shownFingerprint(t *testing.T, file string) string {
	t.Helper()
	_, out, _ := runLocal(t, "--format", "json", "lanes", "show", "--file", file)
	var v editOut
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	return v.Fingerprint
}

func TestLanesEditFromStandardInput(t *testing.T) {
	file := writeFile(t, "lanes.yaml", editFile)
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(file), "link.yaml")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	before := shownFingerprint(t, file)
	changes := `[{"op":"set","path":"/lanes/a/attempts","value":2}]`

	code, v := editJSON(t, changes, "lanes", "edit", "--file", link, "--expect", before, "--dry-run")
	if code != 0 || v.Saved || v.Fingerprint == before || contents(t, file) != editFile {
		t.Fatalf("dry run: %d %+v", code, v)
	}
	dry := v.Fingerprint
	code, v = editJSON(t, changes, "lanes", "edit", "--file", link, "--expect", before)
	if code != 0 || !v.Saved || !v.Complete || v.Fingerprint != dry || v.Fingerprint != shownFingerprint(t, file) || len(v.Lanes) != 1 {
		t.Fatalf("%d %+v", code, v)
	}
	if want := strings.Replace(editFile, "# keep\n", "# keep\n    attempts: 2\n", 1); contents(t, file) != want {
		t.Errorf("%q", contents(t, file))
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v", err)
	}
	if info, err = os.Stat(file); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("mode: %v %v", info.Mode(), err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}

	// The file has changed since the first fingerprint.
	now := contents(t, file)
	code, v = editJSON(t, changes, "lanes", "edit", "--file", file, "--expect", before)
	if code != ExitStale || v.Error.Reason != "stale_file" || v.Error.Input != "file" || contents(t, file) != now {
		t.Errorf("%d %+v", code, v)
	}
	// Nothing to change is not saved.
	code, v = editJSON(t, changes, "lanes", "edit", "--file", file)
	if code != 0 || v.Saved {
		t.Errorf("%d %+v", code, v)
	}
}

func TestLanesSetUnsetAndRemove(t *testing.T) {
	file := writeFile(t, "lanes.yaml", editFile)
	code, v := editJSON(t, "", "lanes", "set", "a", "attempts=2", "pr.allowed_paths=[x, y]", "--file", file)
	if code != 0 || !v.Saved || !strings.Contains(contents(t, file), "attempts: 2\n    pr: {allowed_paths: [x, y]}\n") {
		t.Fatalf("%d %+v %s", code, v, contents(t, file))
	}
	code, v = editJSON(t, "", "lanes", "unset", "a", "attempts", "pr", "--file", file)
	if code != 0 || contents(t, file) != editFile {
		t.Fatalf("%d %+v %q", code, v, contents(t, file))
	}
	code, v = editJSON(t, "", "lanes", "set", "--defaults", "attempts=4", "--file", file)
	if code != 0 || len(v.Lanes) != 2 || len(v.Notices) != 2 {
		t.Fatalf("%d %+v", code, v)
	}
	code, v = editJSON(t, "", "lanes", "unset", "--defaults", "attempts", "--file", file)
	if code != 0 || !strings.Contains(contents(t, file), "defaults: {}\n") {
		t.Fatalf("%d %+v %s", code, v, contents(t, file))
	}
	code, v = editJSON(t, "", "lanes", "remove", "b", "--file", file)
	if code != 0 || len(v.Lanes) != 0 || v.Notices[0]["code"] != "base_unknown" || strings.Contains(contents(t, file), "  b:") {
		t.Fatalf("%d %+v %s", code, v, contents(t, file))
	}
	code, v = editJSON(t, "", "lanes", "remove", "a", "--file", file)
	if code != ExitPolicy || v.Error.Reason != "last_lane" {
		t.Errorf("%d %+v", code, v)
	}

	// For people.
	code, out, errs := runLocal(t, "lanes", "set", "a", "attempts=5", "--file", file, "--dry-run")
	if code != 0 || !strings.Contains(out, "not saved (--dry-run)") || !strings.Contains(out, "lane a") || !strings.Contains(out, "/attempts") {
		t.Errorf("%d %s %s", code, out, errs)
	}
	code, out, _ = runLocal(t, "lanes", "set", "a", "attempts=4", "--file", file)
	if code != 0 || !strings.Contains(out, "  saved  sha256:") {
		t.Errorf("%d %s", code, out)
	}
	code, out, _ = runLocal(t, "lanes", "set", "a", "attempts=4", "--file", file)
	if code != 0 || !strings.Contains(out, "unchanged") {
		t.Errorf("%d %s", code, out)
	}
	code, out, _ = runLocal(t, "lanes", "unset", "a", "retention", "--file", file)
	if code != 0 || !strings.Contains(out, "notices:\n  /lanes/a/retention: not set in the file") {
		t.Errorf("%d %s", code, out)
	}
}

// An out-of-date --expect refuses every short form of an edit and leaves the file as it is.
func TestLanesSetUnsetAndRemoveRefuseAStaleExpect(t *testing.T) {
	file := writeFile(t, "lanes.yaml", editFile)
	before := shownFingerprint(t, file)
	if code, v := editJSON(t, "", "lanes", "set", "a", "attempts=2", "--file", file); code != ExitOK || !v.Saved {
		t.Fatalf("%d %+v", code, v)
	}
	now := contents(t, file)
	for _, args := range [][]string{
		{"set", "a", "attempts=3"},
		{"unset", "a", "attempts"},
		{"remove", "b"},
	} {
		args = append(append([]string{"lanes"}, args...), "--file", file, "--expect", before)
		code, v := editJSON(t, "", args...)
		if code != ExitStale || v.Error.Reason != "stale_file" || v.Error.Input != "file" || contents(t, file) != now {
			t.Errorf("%v: %d %+v", args, code, v.Error)
		}
	}
}

// Encoders that escape / and write characters as surrogate pairs send valid JSON that YAML
// does not read.
func TestEditsDecodeValuesAsJSON(t *testing.T) {
	const text = `"a\/b \ud83d\ude00"`
	for _, c := range []struct{ kind, doc, path, value string }{
		{"lanes", editFile, "/lanes/a/run/command/argv", "[" + text + "]"},
		{"factory", "version: 1\nrepos:\n  - o/a\n", "/description", text},
	} {
		file := writeFile(t, c.kind+".yaml", c.doc)
		code, v := editJSON(t, `[{"op":"set","path":"`+c.path+`","value":`+c.value+`}]`, c.kind, "edit", "--file", file)
		got, err := os.ReadFile(file)
		if code != 0 || err != nil || !strings.Contains(string(got), "a/b 😀") {
			t.Errorf("%s: %d %+v %v\n%s", c.kind, code, v.Error, err, got)
		}
	}
}

func TestLanesEditRefusals(t *testing.T) {
	file := writeFile(t, "lanes.yaml", editFile)
	badBase := writeFile(t, "base.yaml", "a: [")
	broken := writeFile(t, "broken.yaml", "a: [")
	ok := `[{"op":"set","path":"/lanes/a/attempts","value":2}]`
	for _, c := range []struct {
		stdin         string
		args          []string
		code          int
		reason, input string
	}{
		{"nope", []string{"edit", "--file", file}, ExitPolicy, "bad_change", ""},
		{`[{"op":"set","path":"/lanes/a/attempts","value":99}]`, []string{"edit", "--file", file}, ExitPolicy, "invalid", ""},
		{ok, []string{"edit", "--file", "nope"}, ExitPolicy, "unreadable", "file"},
		{ok, []string{"edit", "--file", file, "--base", "nope"}, ExitPolicy, "unreadable", "base"},
		{ok, []string{"edit", "--file", file, "--base", badBase}, ExitPolicy, "not_yaml", "base"},
		{ok, []string{"edit", "--file", broken}, ExitPolicy, "not_yaml", "file"},
		{"", []string{"set", "a", "nope=1", "--file", file}, ExitPolicy, "bad_change", ""},
		{"", []string{"set", "a", "attempts=[", "--file", file}, ExitPolicy, "bad_change", ""},
		{"", []string{"remove", "z", "--file", file}, ExitPolicy, "no_such_lane", ""},
		{"", []string{"edit"}, ExitUsage, "", ""},
		{"", []string{"edit", "extra", "--file", file}, ExitUsage, "", ""},
		{"", []string{"edit", "--file", file, "--base", ""}, ExitUsage, "", ""},
		{"", []string{"edit", "--file", file, "--expect", ""}, ExitUsage, "", ""},
		{"", []string{"edit", "--file", file, "--nope"}, ExitUsage, "", ""},
		{"", []string{"set", "--file", file}, ExitUsage, "", ""},
		{"", []string{"set", "a", "--file", file}, ExitUsage, "", ""},
		{"", []string{"set", "a", "attempts", "--file", file}, ExitUsage, "", ""},
		{"", []string{"remove", "a", "b", "--file", file}, ExitUsage, "", ""},
		{"", []string{"remove", "--file", file}, ExitUsage, "", ""},
	} {
		code, v := editJSON(t, c.stdin, append([]string{"lanes"}, c.args...)...)
		if code != c.code || v.Error.Reason != c.reason || v.Error.Input != c.input || v.Error.Message == "" {
			t.Errorf("%v: %d %+v", c.args, code, v.Error)
		}
		if c.reason == "invalid" && (len(v.Error.Problems) != 1 || v.Error.Problems[0]["code"] != "out_of_range") {
			t.Errorf("%+v", v.Error.Problems)
		}
	}
	if contents(t, file) != editFile {
		t.Error("a refused edit changed the file")
	}
	// A folder that cannot be written.
	dir := filepath.Dir(file)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if os.Getuid() != 0 {
		if code, v := editJSON(t, ok, "lanes", "edit", "--file", file); code != ExitPolicy || v.Error.Reason != "unwritable" {
			t.Errorf("%d %+v", code, v.Error)
		}
	}
}

func TestVersionListsLanesEdit(t *testing.T) {
	if _, out, _ := runLocal(t, "--format", "json", "version"); !strings.Contains(out, `"lanes-edit"`) {
		t.Error(out)
	}
}

// A guard that does not compile is reported by validate and show --file, and edit and set refuse it.
func TestLanesBadGuard(t *testing.T) {
	const bad = "    guards: {eligible: 'facts.ticket.('}\n"
	good := writeFile(t, "good.yaml", editFile)
	broken := writeFile(t, "broken.yaml", editFile+bad)
	if code, _, stderr := runStdin(t, "", "lanes", "validate", "--file", broken); code != ExitPolicy || !strings.Contains(stderr, "lane b: guards.eligible") {
		t.Errorf("validate: %d %s", code, stderr)
	}
	if code, out, _ := runStdin(t, "", "--format", "json", "lanes", "show", "--file", broken); code != 0 ||
		!strings.Contains(out, `"bad_guard"`) || !strings.Contains(out, `"/lanes/b/guards/eligible"`) {
		t.Errorf("show: %d %s", code, out)
	}
	for _, args := range [][]string{
		{"lanes", "edit", "--file", good},
		{"lanes", "set", "--file", good, "b", "guards.eligible=facts.ticket.("},
	} {
		code, v := editJSON(t, `[{"op":"set","path":"/lanes/b/guards/eligible","value":"facts.ticket.("}]`, args...)
		if code == 0 || v.Saved || len(v.Error.Problems) != 1 || v.Error.Problems[0]["code"] != "bad_guard" {
			t.Errorf("%v: %d %+v", args, code, v)
		}
	}
	if contents(t, good) != editFile {
		t.Error("a refused edit changed the file")
	}
}
