package ynf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runSeedPinCheck(t *testing.T, pin, seedVersion string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	pinFile := filepath.Join(dir, ".golangci-lint-version")
	ci := filepath.Join(dir, "ci.yml")
	workflow := "jobs:\n  lint:\n    steps:\n      - uses: golangci/golangci-lint-action@v8\n        with:\n          # a comment\n          version: " + seedVersion + "\n          args: --config x\n"
	if err := os.WriteFile(pinFile, []byte(pin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ci, []byte(workflow), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("sh", "scripts/check-seed-pin.sh", pinFile, ci).CombinedOutput()
	return string(out), err
}

func TestSeedPinMatches(t *testing.T) {
	if out, err := runSeedPinCheck(t, "v2.15.0", "v2.15.0"); err != nil {
		t.Fatalf("matching pins failed: %v\n%s", err, out)
	}
}

func TestSeedPinDiffersNamesBoth(t *testing.T) {
	out, err := runSeedPinCheck(t, "v2.15.0", "v2.14.0")
	if err == nil {
		t.Fatal("differing pins passed")
	}
	if !strings.Contains(out, "v2.15.0") || !strings.Contains(out, "v2.14.0") {
		t.Fatalf("message must name both pins, got: %s", out)
	}
}

func TestSeedPinHoldsInThisRepository(t *testing.T) {
	if out, err := exec.Command("sh", "scripts/check-seed-pin.sh").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
