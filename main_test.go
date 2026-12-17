package main

import (
	"os"
	"testing"
)

// TestMain hermeticizes repo resolution so the suite means the same thing on
// every machine. The repo a run works on resolves pointer-first
// ($HOME/.config/homebase/dotfiles), then the variable HOMEBASE_VAR names
// (DOTFILES by default), then ~/dotfiles. A developer's own machine carries all
// three, so the lock tests — which pin where the single-instance lock lives —
// would resolve to the developer's real dotfiles instead of their temp repo
// unless those channels are cleared. See cmd/main_test.go for the full rationale.
// Tests that exercise resolution set these with t.Setenv.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "homebase-test-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Unsetenv("DOTFILES")
	os.Unsetenv("HOMEBASE_VAR")
	os.Unsetenv("BASH_ENV")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
