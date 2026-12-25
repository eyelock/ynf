package main

import (
	"strings"
	"testing"
)

func TestMemoryOffReason(t *testing.T) {
	if got := memoryOffReason(""); got != "ynm is not installed" {
		t.Errorf("on the host: %q", got)
	}
	got := memoryOffReason("sandbox-factory:latest")
	if !strings.Contains(got, "factory image") || strings.Contains(got, "not installed") {
		t.Errorf("in a factory image: %q", got)
	}
}
