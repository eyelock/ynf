package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/eyelock/ynf/internal/policy"
)

func TestYnhReadsTheTitleFromTheTrajectory(t *testing.T) {
	dir := t.TempDir()
	lines := `{"type":"assistant_message","data":"<pr-title>plan</pr-title>"}
{"type":"assistant_message","data":"done\n<pr-title>Format it</pr-title>\n<pr-description>\nIt was not.\n</pr-description>"}
{"type":"sensor_result","data":{"name":"<pr-title>no</pr-title>"}}
{"type":"assistant_message","data":"nothing to add"}
not json
`
	path := filepath.Join(dir, "trajectory.jsonl")
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	r := YnhRunner{}.Interpret(0, []byte(`{}`), dir)
	if r.Title != "Format it" || r.Description != "\nIt was not.\n" {
		t.Fatalf("%q %q", r.Title, r.Description)
	}
	// A link the run left in place of the trajectory is not followed.
	other := t.TempDir()
	if err := os.Symlink(path, filepath.Join(other, "trajectory.jsonl")); err != nil {
		t.Fatal(err)
	}
	if r := (YnhRunner{}).Interpret(0, []byte(`{}`), other); r.Title != "" {
		t.Fatalf("followed a link: %q", r.Title)
	}
}

func TestCommandResultFileNamesTheChange(t *testing.T) {
	c := CommandRunner{Cmd: policy.Command{ResultFile: "{run_dir}/r.json"}}
	for body, want := range map[string]struct{ title, outcome string }{
		`{"outcome":"converged","title":"T","description":"D"}`: {"T", Converged},
		`{"outcome":"budget","title":7}`:                        {"", Budget},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "r.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if r := c.Interpret(0, nil, dir); r.Title != want.title || r.Outcome != want.outcome {
			t.Errorf("%s: %+v", body, r)
		}
	}
}
