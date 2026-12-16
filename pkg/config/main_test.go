package config

import (
	"os"
	"testing"
)

// TestMain pins $SHELL so the suite means the same thing on every machine:
// shell detection reads the login shell, and a developer's own shell must not
// decide what a test asserts. Tests that exercise detection override it with
// t.Setenv.
//
// It also hermeticizes repo resolution: the pointer file ($HOME/.config/homebase/
// dotfiles), the variable HOMEBASE_VAR names (DOTFILES by default), and BASH_ENV
// must not come from the machine running the tests, or Init resolves to the
// developer's real dotfiles instead of the test's. See cmd/main_test.go for the
// full rationale. Tests that exercise resolution set these with t.Setenv.
func TestMain(m *testing.M) {
	os.Setenv("SHELL", "")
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
