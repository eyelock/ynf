package spool

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

// The most runs/ keeps of runs that have ended when nothing ships them: past either, the oldest
// ended runs go. factory/ has a limit of its own.
const (
	RunsByteLimit = 256 << 20
	RunsFileLimit = 50_000
)

// killedAfter is how long a run with no end mark is left alone after it was last written to. Past
// it, its ynf is taken to have been killed.
const killedAfter = 7 * 24 * time.Hour

// trimLog is where removals are counted, in manifests/, as ynr doctor and ynr query read it.
const trimLog = ".ynf.trim"

// trimLine is one line of the trim log. A reader takes the last line of each pass.
type trimLine struct {
	Pass  string    `json:"pass"`
	At    time.Time `json:"at"`
	Files int       `json:"files"`
	Bytes int64     `json:"bytes"`
	// Through is the modification time of the newest file the pass removes.
	Through time.Time `json:"through"`
}

// endedPath is the mark of a run that has ended, beside its manifest where the run cannot reach.
func (s *Spool) endedPath(id string) string {
	return filepath.Join(s.Root, ManifestsDir, id+".ended")
}

// markEnded records that a run has ended, so the limit on runs/ may remove its folder.
func (s *Spool) markEnded(id string) {
	f, err := os.OpenFile(s.endedPath(id), os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err == nil {
		err = f.Close()
	}
	if err != nil {
		s.Log.Warn("a run's end could not be marked: its spool folder is kept until it has not been written to for 7 days", "run", id, "err", err)
	}
}

// forget removes a run's manifest and end mark, once its folder is gone.
func (s *Spool) forget(id string) {
	_ = os.Remove(filepath.Join(s.Root, ManifestsDir, id+".json"))
	_ = os.Remove(s.endedPath(id))
}

// removeVolumeDir removes the folder of a run whose volume has been taken away, and its manifest
// with it. A folder that still holds something stays, marked ended for the limit on runs/.
func (s *Spool) removeVolumeDir(id string) {
	if err := os.Remove(s.RunDir(id)); err != nil && !os.IsNotExist(err) {
		s.markEnded(id)
		return
	}
	s.forget(id)
}

// runFile is one file in a run's folder, by its path under runs/.
type runFile struct {
	path string
	size int64
	mod  time.Time
}

// runUsage is what one run's folder holds.
type runUsage struct {
	id    string
	files []runFile
	dirs  []string // parents before their children
	size  int64
	// written is when anything in the folder was last written to.
	written time.Time
	// ended is when the run ended, zero for one that is not known to have.
	ended time.Time
}

// measure reads a run's folder without following a link.
func measure(runs *os.Root, id string) runUsage {
	u := runUsage{id: id}
	_ = fs.WalkDir(runs.FS(), id, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		if fi.ModTime().After(u.written) {
			u.written = fi.ModTime()
		}
		if d.IsDir() {
			u.dirs = append(u.dirs, p)
			return nil
		}
		f := runFile{path: path.Clean(p), mod: fi.ModTime()}
		if d.Type().IsRegular() {
			f.size = fi.Size()
		}
		u.files = append(u.files, f)
		u.size += f.size
		return nil
	})
	return u
}

// limitRuns removes the oldest ended runs while runs/ is over its limit, with their manifests,
// and counts what it removes in manifests/.ynf.trim. It does nothing when the files are shipped:
// with the collector on, or ynr serve running. A run that is still going is never removed: an
// ended run has a mark, one whose ynf was killed has not been written to for killedAfter, and a
// run with a volume's lease is CleanStale's. It never fails the run.
func (s *Spool) limitRuns() {
	if s.Collector || s.isShipping() {
		return
	}
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	runs, err := os.OpenRoot(filepath.Join(s.Root, RunsDir))
	if err != nil {
		return
	}
	defer func() { _ = runs.Close() }()
	ents, err := fs.ReadDir(runs.FS(), ".")
	if err != nil {
		return
	}

	var total int64
	var count int
	var old []runUsage
	now := time.Now()
	for _, e := range ents {
		id := e.Name()
		if !e.IsDir() || !ValidName(id) {
			continue
		}
		u := measure(runs, id)
		total += u.size
		count += len(u.files)
		if len(u.files) == 0 || s.inUse(id) {
			continue
		}
		if fi, err := os.Lstat(s.endedPath(id)); err == nil {
			u.ended = fi.ModTime()
		} else if now.Sub(u.written) >= killedAfter {
			u.ended = u.written
		} else {
			continue
		}
		old = append(old, u)
	}
	maxBytes, maxFiles := s.limits()
	if total <= maxBytes && count <= maxFiles {
		return
	}
	slices.SortFunc(old, func(a, b runUsage) int { return a.ended.Compare(b.ended) })

	line := trimLine{Pass: passID(), At: now.UTC()}
	n := 0
	for ; n < len(old) && (total > maxBytes || count > maxFiles); n++ {
		total -= old[n].size
		count -= len(old[n].files)
		line.Bytes += old[n].size
		line.Files += len(old[n].files)
		for _, f := range old[n].files {
			if f.mod.After(line.Through) {
				line.Through = f.mod.UTC()
			}
		}
	}
	if n == 0 {
		return
	}
	// Nothing goes uncounted: where the count cannot be written, nothing is removed.
	if err := s.appendTrim(line); err != nil {
		s.Log.Warn("the spool's runs/ is over its limit, and nothing was removed: the removal could not be counted", "err", err)
		return
	}

	got := trimLine{Pass: line.Pass, At: line.At}
	gone := 0
	for _, u := range old[:n] {
		for _, f := range u.files {
			if runs.Remove(f.path) != nil {
				continue // already gone, or not ynf's to remove
			}
			got.Files++
			got.Bytes += f.size
			if f.mod.After(got.Through) {
				got.Through = f.mod.UTC()
			}
		}
		for i := len(u.dirs) - 1; i >= 0; i-- {
			_ = runs.Remove(u.dirs[i])
		}
		if _, err := runs.Lstat(u.id); os.IsNotExist(err) {
			s.forget(u.id)
			gone++
		}
	}
	if got.Files != line.Files || got.Bytes != line.Bytes {
		if err := s.appendTrim(got); err != nil {
			s.Log.Warn("the count of what was removed from the spool could not be corrected", "err", err)
		}
	}
	s.Log.Info("the oldest ended runs were removed from the spool to keep runs/ within its limit",
		"runs", gone, "files", got.Files, "bytes", got.Bytes)
}

func (s *Spool) limits() (int64, int) {
	b, f := s.RunsBytes, s.RunsFiles
	if b <= 0 {
		b = RunsByteLimit
	}
	if f <= 0 {
		f = RunsFileLimit
	}
	return b, f
}

// inUse reports whether a run is one this process has not ended, or has a volume's lease.
func (s *Spool) inUse(id string) bool {
	s.mu.Lock()
	running := s.running[id]
	s.mu.Unlock()
	if running {
		return true
	}
	for _, p := range []string{s.ownerPath(id), s.ownerPath(id) + ".cleaning"} {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

// appendTrim adds a line to manifests/.ynf.trim, never through a link.
func (s *Spool) appendTrim(l trimLine) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.Root, ManifestsDir, trimLog), os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func passID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // it does not fail
	return hex.EncodeToString(b)
}
