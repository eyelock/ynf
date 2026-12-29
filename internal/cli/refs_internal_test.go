package cli

import (
	"errors"
	"testing"
)

// TestReferences: a reference resolves to the system's host and the tracker's own key before
// anything is stored; a shorthand means the configured forge (ADR-002, ADR-011).
func TestReferences(t *testing.T) {
	names := func(name, _ string) (string, error) {
		if name == "jira" {
			return "example.atlassian.net", nil
		}
		return "", errors.New("no tracker is configured as " + name)
	}
	for in, want := range map[string]string{
		"o/r#5":                               "item/github.example.internal/o/r/issues/5",
		"github.com/eyelock/ynh#77":           "item/github.com/eyelock/ynh/issues/77",
		"example.atlassian.net/PLAT-881":      "item/example.atlassian.net/PLAT-881",
		"item/example.atlassian.net/PLAT-881": "item/example.atlassian.net/PLAT-881",
		"item/github.com/o/r/pulls/412":       "item/github.com/o/r/pulls/412",
	} {
		got, err := key(in, "github.example.internal", names)
		if err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"o/r", "o#5", "o/r#0", "o/r#x", "/r#5", "a/b/c/d#5", "PLAT-881", "nohost/PLAT-881", "example.atlassian.net/a/b", "example.atlassian.net/"} {
		if k, err := key(bad, "github.com", names); err == nil {
			t.Errorf("%q accepted as %q", bad, k)
		}
	}
	if _, err := key("jira/PLAT-881", "github.com", nil); err == nil {
		t.Error("a tracker name with no factory to resolve it")
	}
}
