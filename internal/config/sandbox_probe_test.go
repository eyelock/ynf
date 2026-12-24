package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The sandbox's spool lanes write their own records, and `make e2e` looks for them in ynr's hands.
// This runs each lane's script as the fixture declares it: a run with no spool folder must say so,
// and a record must appear under its closed name only once it is whole (ynr ADR-004), since ynr
// deletes a closed file it finds empty.
func TestSandboxSpoolProbes(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "sandbox", "seed", ".agents", "factory", "lanes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	type command struct {
		Argv []string `yaml:"argv"`
	}
	var f struct {
		Lanes map[string]struct {
			Run struct {
				Command command `yaml:"command"`
			} `yaml:"run"`
		} `yaml:"lanes"`
	}
	if err := yaml.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}

	// Stand-ins on PATH: gofmt has nothing to format, and mv notes what it was asked to rename.
	bin := t.TempDir()
	moves := filepath.Join(bin, "moves")
	mv, err := exec.LookPath("mv")
	if err != nil {
		t.Skip("no mv on PATH")
	}
	for name, script := range map[string]string{
		"gofmt": "exit 0",
		"sleep": "exit 0",
		"mv":    `wc -c < "$1" | tr -d ' ' >> "` + moves + `"; echo "$1 $2" >> "` + moves + `"; exec "` + mv + `" "$@"`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(t *testing.T, lane, spool string) (stdout, stderr string) {
		t.Helper()
		argv := f.Lanes[lane].Run.Command.Argv
		if len(argv) != 3 || argv[0] != "sh" || argv[1] != "-c" {
			t.Fatalf("lane %s: argv %q, want a sh -c script", lane, argv)
		}
		cmd := exec.Command("sh", "-c", strings.ReplaceAll(argv[2], "{label.pkg}", "."))
		cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "TRACEPARENT=00-0123456789abcdef0123456789abcdef-00000000000000cc-01"}
		if spool != "" {
			cmd.Env = append(cmd.Env, "YNR_SPOOL="+spool)
		}
		var out, errOut strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errOut
		if err := cmd.Run(); err != nil {
			t.Fatalf("lane %s: %v\n%s", lane, err, errOut.String())
		}
		return out.String(), errOut.String()
	}

	for _, lane := range []string{"spool", "spool-image", "spool-flood"} {
		t.Run(lane+" without a folder says so", func(t *testing.T) {
			for _, spool := range []string{"", filepath.Join(t.TempDir(), "missing")} {
				if _, stderr := run(t, lane, spool); !strings.Contains(stderr, "probe: no record written") {
					t.Errorf("YNR_SPOOL=%q: stderr %q does not say no record was written", spool, stderr)
				}
			}
		})
	}
	for _, lane := range []string{"spool", "spool-image"} {
		t.Run(lane+" renames a whole record into place", func(t *testing.T) {
			if err := os.RemoveAll(moves); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			stdout, stderr := run(t, lane, dir)
			if !strings.Contains(stdout, "probe: record written") || stderr != "" {
				t.Errorf("stdout %q, stderr %q: want the record written and no complaint", stdout, stderr)
			}
			files, err := filepath.Glob(filepath.Join(dir, "*"))
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 1 || !strings.HasSuffix(files[0], ".jsonl") || strings.HasSuffix(files[0], ".open.jsonl") {
				t.Fatalf("the folder holds %q, want one closed .jsonl file", files)
			}
			record, err := os.ReadFile(files[0])
			if err != nil {
				t.Fatal(err)
			}
			log, err := os.ReadFile(moves)
			if err != nil {
				t.Fatal("the record was written under its closed name, not renamed into place")
			}
			got := strings.Split(strings.TrimSpace(string(log)), "\n")
			want := []string{strconv.Itoa(len(record)), strings.TrimSuffix(files[0], ".jsonl") + ".open.jsonl " + files[0]}
			if !slices.Equal(got, want) || !strings.HasSuffix(string(record), "\n") {
				t.Errorf("mv saw %q, want the whole record (%q) renamed from its .open.jsonl name", got, want)
			}
		})
	}
}
