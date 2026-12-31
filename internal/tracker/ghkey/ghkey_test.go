package ghkey_test

import (
	"testing"

	"github.com/eyelock/ynf/internal/tracker/ghkey"
)

// TestPartsComeBackAsTheyWere, with nothing a key or a branch cannot hold.
func TestPartsComeBackAsTheyWere(t *testing.T) {
	for _, s := range []string{"a", "@scope/name", "a:b", "a~b", "a..b", "a#b c"} {
		p := ghkey.Part(s)
		got, err := ghkey.Unpart(p)
		if err != nil || got != s {
			t.Errorf("%q -> %q -> %q %v", s, p, got, err)
		}
	}
	if ghkey.Name("h/o/r") != "o/r" || ghkey.Name("o/r") != "o/r" || ghkey.Label("@a b") != "-a-b" {
		t.Fail()
	}
}
