package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Acceptance is one thing ynh recorded as accepted while a run used `--trust`: the run record
// keeps it, so what the run was allowed to execute is on the record and not only in ynh's output.
type Acceptance struct {
	// ID is the harness, or `include:<key>` for a remote include of a folder run.
	ID string `json:"id"`
	// Commit is the commit accepted, when ynh recorded it or the include's key names it.
	Commit string `json:"commit,omitempty"`
	// Digest covers every string the accepted thing can execute.
	Digest string `json:"digest"`
	// Commands is how many executable strings the digest covered.
	Commands int `json:"commands"`
	// Via is how ynh recorded it: `run --trust` or `install --trust`.
	Via string `json:"via,omitempty"`
}

// ReadAcceptances reads ynh's trust record in a run's own home, which holds only what this run
// accepted. A home with no record, or one that cannot be read, gives none.
func ReadAcceptances(ynhHome string) []Acceptance {
	b, err := os.ReadFile(filepath.Join(ynhHome, "trust.json"))
	if err != nil {
		return nil
	}
	var store struct {
		Harnesses map[string]struct {
			Digest   string `json:"digest"`
			Commands int    `json:"commands"`
			Via      string `json:"via"`
			SHA      string `json:"sha"`
		} `json:"harnesses"`
	}
	if json.Unmarshal(b, &store) != nil {
		return nil
	}
	var out []Acceptance
	for id, r := range store.Harnesses {
		a := Acceptance{ID: id, Commit: r.SHA, Digest: r.Digest, Commands: r.Commands, Via: r.Via}
		if a.Commit == "" {
			// An include's key reads <repository>@<sha>.
			if i := strings.LastIndex(id, "@"); i >= 0 && len(id)-i-1 == 40 {
				a.Commit = id[i+1:]
			}
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// FolderCommit is the commit of the repository a harness folder is in, or "" when it is in none.
func FolderCommit(ctx context.Context, dir string) string {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
