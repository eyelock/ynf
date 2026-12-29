package executor_test

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"testing"

	"github.com/eyelock/ynf/internal/executor"
)

// TestWhatARunStartsWithOfTheSessionVariable: ynf starts no session, so the containers and
// processes of a run get YNR_RESOURCE_ATTRIBUTES unchanged, and nothing when it is unset
// (ynr ADR-006).
func TestWhatARunStartsWithOfTheSessionVariable(t *testing.T) {
	const value = "ynh.session.id=s1,ynh.label.team=a%2Cb,service.name=x,broken"
	j := executor.Job{Image: "img", Argv: []string{"sh", "-c", "env"}, Worktree: t.TempDir(), RunDir: t.TempDir(),
		Egress: []string{"example.com"}, Env: map[string]string{}}
	starts := map[string]func(t *testing.T) string{
		"docker run": func(t *testing.T) string { return dockerArgs(t, j) },
		"egress proxy": func(*testing.T) string {
			return " " + strings.Join(executor.Docker{}.ProxyArgs(j, "p"), " ") + " "
		},
		"process": func(t *testing.T) string {
			out, err := executor.Process{}.Run(context.Background(), j)
			if err != nil || out.Exit != 0 {
				t.Fatalf("%v %+v", err, out)
			}
			return "\n" + string(out.Stdout)
		},
	}
	if _, err := user.Lookup("nobody"); err == nil {
		starts["inline"] = func(t *testing.T) string {
			in := executor.Inline{User: "nobody", Chown: func(string, int, int) error { return nil },
				Credential: func(*exec.Cmd, uint32, uint32) {}}
			out, err := in.Run(context.Background(), j)
			if err != nil || out.Exit != 0 {
				t.Fatalf("%v %+v", err, out)
			}
			return "\n" + string(out.Stdout)
		}
	}
	for name, start := range starts {
		t.Run(name, func(t *testing.T) {
			t.Setenv("YNR_RESOURCE_ATTRIBUTES", value)
			got := start(t)
			if !strings.Contains(got, "YNR_RESOURCE_ATTRIBUTES="+value+" ") && !strings.Contains(got, "YNR_RESOURCE_ATTRIBUTES="+value+"\n") {
				t.Errorf("not passed on unchanged: %s", got)
			}
			if err := os.Unsetenv("YNR_RESOURCE_ATTRIBUTES"); err != nil {
				t.Fatal(err)
			}
			if got := start(t); strings.Contains(got, "YNR_RESOURCE_ATTRIBUTES") {
				t.Errorf("unset, yet there: %s", got)
			}
		})
	}
}
