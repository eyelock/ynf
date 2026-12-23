package spool

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// endedRun is a run of s that wrote size bytes and ended at when.
func endedRun(t *testing.T, s *Spool, id string, size int, when time.Time) {
	t.Helper()
	r, err := s.Begin(manifest(id), false)
	if err != nil {
		t.Fatal(err)
	}
	writeAged(t, r.Dir, "a.jsonl", size, when)
	r.End(t.TempDir())
	if err := os.Chtimes(s.endedPath(id), when, when); err != nil {
		t.Fatal(err)
	}
}

func writeAged(t *testing.T, dir, name string, size int, when time.Time) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{p, dir} {
		if err := os.Chtimes(q, when, when); err != nil {
			t.Fatal(err)
		}
	}
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func kept(t *testing.T, s *Spool, id string, want bool) {
	t.Helper()
	for _, p := range []string{s.RunDir(id), filepath.Join(s.Root, ManifestsDir, id+".json")} {
		if there(p) != want {
			t.Errorf("%s: kept %v, want %v", p, !want, want)
		}
	}
	if !want && there(s.endedPath(id)) {
		t.Errorf("%s: the end mark stayed", id)
	}
}

func trimLines(t *testing.T, s *Spool) []trimLine {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.Root, ManifestsDir, ".ynf.trim"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []trimLine
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var line trimLine
		if err := json.Unmarshal([]byte(l), &line); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		out = append(out, line)
	}
	return out
}

// TestOverTheLimitTheOldestEndedRunGoesAndIsCounted: at a run's end, runs/ over its limit loses
// the oldest ended run with its manifest, and no more than it takes; a running run stays.
func TestOverTheLimitTheOldestEndedRunGoesAndIsCounted(t *testing.T) {
	for name, limit := range map[string]func(*Spool){
		"bytes": func(s *Spool) { s.RunsBytes = 250 },
		"files": func(s *Spool) { s.RunsFiles = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newSpool(t)
			now := time.Now()
			// The oldest of all is still running.
			running, err := s.Begin(manifest("running"), false)
			if err != nil {
				t.Fatal(err)
			}
			defer running.End(t.TempDir())
			writeAged(t, running.Dir, "r.jsonl", 50, now.Add(-30*24*time.Hour))
			endedRun(t, s, "older", 100, now.Add(-2*time.Hour))
			if got := trimLines(t, s); got != nil {
				t.Fatalf("within the limit: %+v", got)
			}
			limit(s)
			endedRun(t, s, "newer", 120, now.Add(-time.Hour))

			kept(t, s, "older", false)
			kept(t, s, "newer", true)
			kept(t, s, "running", true)
			lines := trimLines(t, s)
			if len(lines) != 1 || lines[0].Files != 1 || lines[0].Bytes != 100 || lines[0].Pass == "" || lines[0].At.IsZero() ||
				!lines[0].Through.Equal(now.Add(-2*time.Hour)) {
				t.Errorf("counted: %+v", lines)
			}
		})
	}
}

// TestAKilledRunGoesAfterSevenDays: a run with no end mark is taken for killed only once nothing
// in it has been written to for seven days.
func TestAKilledRunGoesAfterSevenDays(t *testing.T) {
	s, _ := newSpool(t)
	s.RunsBytes = 1
	now := time.Now()
	for id, age := range map[string]time.Duration{"killed": 8 * 24 * time.Hour, "quiet": 6 * 24 * time.Hour} {
		if err := s.WriteManifest(manifest(id)); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(s.RunDir(id), "sub"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeAged(t, filepath.Join(s.RunDir(id), "sub"), "a.open.jsonl", 10, now.Add(-age))
		if err := os.Chtimes(s.RunDir(id), now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	s.limitRuns()
	kept(t, s, "killed", false)
	kept(t, s, "quiet", true)
}

// TestNothingIsRemovedWhereItIsShippedOrCannotBeCounted: with the collector on, with ynr serve
// running, with a volume's lease, or where the count cannot be written, an ended run stays.
func TestNothingIsRemovedWhereItIsShippedOrCannotBeCounted(t *testing.T) {
	for name, set := range map[string]func(*testing.T, *Spool){
		"collector": func(_ *testing.T, s *Spool) { s.Collector = true },
		"serving":   func(_ *testing.T, s *Spool) { s.Shipping = func() bool { return true } },
		"lease": func(t *testing.T, s *Spool) {
			if err := os.WriteFile(s.ownerPath("old"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"no count": func(t *testing.T, s *Spool) {
			if err := os.Mkdir(filepath.Join(s.Root, ManifestsDir, ".ynf.trim"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newSpool(t)
			endedRun(t, s, "old", 100, time.Now().Add(-time.Hour))
			set(t, s)
			s.RunsBytes = 1
			s.limitRuns()
			kept(t, s, "old", true)
		})
	}
}

// TestAPartRemovalIsCountedAsItWas: a file that will not go is not counted, and the pass says so
// with a second line; the run and its manifest stay.
func TestAPartRemovalIsCountedAsItWas(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root removes anything")
	}
	s, _ := newSpool(t)
	old := time.Now().Add(-time.Hour)
	endedRun(t, s, "old", 100, old)
	sub := filepath.Join(s.RunDir("old"), "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAged(t, sub, "b.jsonl", 7, old)
	if err := os.Chmod(sub, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o700) })
	s.RunsBytes = 1
	s.limitRuns()
	kept(t, s, "old", true)
	lines := trimLines(t, s)
	if len(lines) != 2 || lines[0].Pass != lines[1].Pass || lines[0].Files != 2 || lines[1].Files != 1 || lines[1].Bytes != 100 {
		t.Errorf("counted: %+v", lines)
	}
}

// records is a log handler that hands each message to a func.
type records func(msg string)

func (records) Enabled(context.Context, slog.Level) bool        { return true }
func (h records) Handle(_ context.Context, r slog.Record) error { h(r.Message); return nil }
func (h records) WithAttrs([]slog.Attr) slog.Handler            { return h }
func (h records) WithGroup(string) slog.Handler                 { return h }

// TestARunIsMarkedEndedOnlyOnceItIsCaptured: the mark lets another ynf remove the folder, so it
// comes after the copy; with ynr serve running there is no copy, and the run is still marked.
func TestARunIsMarkedEndedOnlyOnceItIsCaptured(t *testing.T) {
	s, _ := newSpool(t)
	copied := false
	s.Log = slog.New(records(func(msg string) {
		if msg != "spool files kept in the run capture" {
			return
		}
		copied = true
		if there(s.endedPath("r")) {
			t.Error("marked ended before its files were in the capture")
		}
	}))
	endedRun(t, s, "r", 10, time.Now())
	if !copied || !there(s.endedPath("r")) {
		t.Errorf("copied %v, marked %v", copied, there(s.endedPath("r")))
	}
	s.Shipping = func() bool { return true }
	endedRun(t, s, "shipped", 10, time.Now())
	if !there(s.endedPath("shipped")) {
		t.Error("not marked with ynr serve running")
	}
}

// TestARunThatWillNotGoHoldsNoOtherInItsPlace: newer ended runs go until runs/ is within its
// limit, a pass that can remove nothing counts and says nothing, and the run is tried again
// after killedAfter.
func TestARunThatWillNotGoHoldsNoOtherInItsPlace(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root removes anything")
	}
	s, _ := newSpool(t)
	var said []string
	s.Log = slog.New(records(func(msg string) {
		if strings.Contains(msg, "removed from the spool to keep") {
			said = append(said, msg)
		}
	}))
	now := time.Now()
	old := now.Add(-10 * time.Hour)
	r, err := s.Begin(manifest("stuck"), false)
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(r.Dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAged(t, sub, "a.jsonl", 100, old)
	if err := os.Chmod(sub, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o700) })
	r.End(t.TempDir())
	if err := os.Chtimes(s.endedPath("stuck"), old, old); err != nil {
		t.Fatal(err)
	}

	s.RunsBytes = 250
	for i, id := range []string{"a", "b", "c", "d"} {
		endedRun(t, s, id, 60, now.Add(time.Duration(i-5)*time.Hour))
	}
	kept(t, s, "stuck", true)
	kept(t, s, "a", false)
	kept(t, s, "b", false)
	kept(t, s, "c", true)
	kept(t, s, "d", true)
	last := map[string]trimLine{}
	for _, l := range trimLines(t, s) {
		last[l.Pass] = l
	}
	var files int
	var bytes int64
	for _, l := range last {
		files, bytes = files+l.Files, bytes+l.Bytes
	}
	if files != 2 || bytes != 120 {
		t.Errorf("counted %d files, %d bytes, want 2 and 120", files, bytes)
	}

	s.RunsBytes = 1
	s.limitRuns() // takes c and d
	lines, logged := len(trimLines(t, s)), len(said)
	s.limitRuns()
	s.limitRuns()
	if got := len(trimLines(t, s)); got != lines || len(said) != logged {
		t.Errorf("with nothing to remove: %d lines, %d messages more", got-lines, len(said)-logged)
	}

	if err := os.Chmod(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	s.limitRuns()
	kept(t, s, "stuck", true) // not yet
	then := now.Add(-killedAfter)
	if err := os.Chtimes(s.stuckPath("stuck"), then, then); err != nil {
		t.Fatal(err)
	}
	s.limitRuns()
	kept(t, s, "stuck", false)
	if there(s.stuckPath("stuck")) {
		t.Error("the stuck mark stayed")
	}
}

// TestAVolumeRunLeavesNoManifest: a run on its own volume takes its manifest with its folder.
func TestAVolumeRunLeavesNoManifest(t *testing.T) {
	s, _ := newSpool(t)
	s.Volumes = &fakeVolumes{}
	r, err := s.Begin(manifest("v"), false)
	if err != nil {
		t.Fatal(err)
	}
	writeAged(t, r.Dir, "a.jsonl", 10, time.Now())
	r.End(t.TempDir())
	kept(t, s, "v", false)
	if ents, err := os.ReadDir(filepath.Join(s.Root, ManifestsDir)); err != nil || len(ents) != 0 {
		t.Errorf("manifests/: %v %v, want empty", ents, err)
	}
}
