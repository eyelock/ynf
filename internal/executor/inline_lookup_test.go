package executor_test

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/executor"
)

// TestInlineRefusesAnUnusableID: a run user whose uid or gid cannot be used stops the run before
// anything is handed over or started, from Run and from RunUID.
func TestInlineRefusesAnUnusableID(t *testing.T) {
	tests := []struct {
		name, uid, gid, want string
	}{
		{name: "uid not a number", uid: "abc", gid: "1000", want: "unusable uid"},
		{name: "uid is -1", uid: "4294967295", gid: "1000", want: "unusable uid"},
		{name: "gid not a number", uid: "1000", gid: "", want: "unusable gid"},
		{name: "gid too large", uid: "1000", gid: "4294967296", want: "unusable gid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "started")
			in := executor.Inline{
				User: "bad",
				Lookup: func(string) (*user.User, error) {
					return &user.User{Uid: tt.uid, Gid: tt.gid}, nil
				},
				Chown: func(p string, uid, gid int) error {
					t.Errorf("chown %s to %d:%d", p, uid, gid)
					return nil
				},
				Credential: func(*exec.Cmd, uint32, uint32) {},
			}
			_, err := in.Run(context.Background(), executor.Job{Argv: []string{"touch", marker}, Worktree: dir, RunDir: dir})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Run error = %v, want %q", err, tt.want)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("the command was started: %v", err)
			}
			if tt.want == "unusable uid" {
				if _, _, err := in.RunUID(context.Background(), executor.Job{}); err == nil {
					t.Fatal("RunUID accepted it")
				}
			}
		})
	}
}
