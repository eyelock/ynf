package telemetry_test

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eyelock/ynf/internal/telemetry"
)

// With no ynr serve, nothing else removes a spool file, so ynf's exporter keeps its own within the
// limit in the laptop's local/ and a spool root's factory/.
func TestYnfsOwnSpoolFilesStayWithinTheLimit(t *testing.T) {
	const limit = 256 << 20
	state, root := t.TempDir(), t.TempDir()
	for name, c := range map[string]struct {
		dir  string
		opts telemetry.Options
	}{
		"local": {
			dir:  filepath.Join(state, "ynr", "spool", "local"),
			opts: telemetry.Options{Environ: []string{"XDG_STATE_HOME=" + state}},
		},
		"factory": {
			dir:  filepath.Join(root, "factory"),
			opts: telemetry.Options{Environ: []string{}, Spool: telemetry.Settings{Root: root}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.MkdirAll(c.dir, 0o700); err != nil {
				t.Fatal(err)
			}
			// 320 MiB of earlier ynf processes' files, sparse, the first the oldest, and another
			// tool's file, older than all of them.
			old := func(file string, age time.Duration) string {
				p := filepath.Join(c.dir, file)
				if err := os.WriteFile(p, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Truncate(p, 8<<20); err != nil {
					t.Fatal(err)
				}
				at := time.Now().Add(-age)
				if err := os.Chtimes(p, at, at); err != nil {
					t.Fatal(err)
				}
				return p
			}
			other := old("ynm-01ARZ3NDEKTSV4RRFFQ69G5FAV-000001.jsonl", 100*time.Hour)
			var mine []string
			for i := range 40 {
				mine = append(mine, old(fmt.Sprintf("ynf-01ARZ3NDEKTSV4RRFFQ69G5FAV-%06d.jsonl", i+1), time.Duration(50-i)*time.Hour))
			}

			tel := telemetry.Setup(context.Background(), c.opts)
			_, span := tel.Tracer().Start(context.Background(), "x")
			span.End()
			tel.Shutdown(context.Background())

			var total int64
			err := filepath.WalkDir(c.dir, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || p == other || filepath.Ext(p) != ".jsonl" {
					return err
				}
				fi, err := d.Info()
				if err == nil {
					total += fi.Size()
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if total > limit {
				t.Errorf("ynf's files hold %d bytes, over %d", total, limit)
			}
			if _, err := os.Stat(mine[0]); !os.IsNotExist(err) {
				t.Errorf("the oldest file is still there: %v", err)
			}
			if _, err := os.Stat(mine[len(mine)-1]); err != nil {
				t.Errorf("the newest earlier file went: %v", err)
			}
			if _, err := os.Stat(other); err != nil {
				t.Errorf("another tool's file went: %v", err)
			}
			if b, err := os.ReadFile(filepath.Join(c.dir, ".ynf.trim")); err != nil || len(b) == 0 {
				t.Errorf("the removals are not counted: %v", err)
			}
		})
	}
}
