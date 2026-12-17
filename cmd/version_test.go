package cmd

import (
	"regexp"
	"testing"
)

// The test binary may report a stamped version or "(devel)" depending on how
// it was built, so accept both shapes and reject anything else.
func TestResolveVersion(t *testing.T) {
	v := resolveVersion()
	if v == "" {
		t.Fatal("empty version")
	}
	if v != "(devel)" && !regexp.MustCompile(`^v[0-9]`).MatchString(v) {
		t.Fatalf("unexpected version shape: %q", v)
	}
}
