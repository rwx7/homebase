package cmd

import (
	"os"
	"testing"
)

// TestMain pins $SHELL so the suite means the same thing on every machine:
// apply selects a shell from the login shell, and a developer's own shell must
// not decide what a test asserts. Tests that exercise selection set it per test.
//
// It also hermeticizes repo resolution. The repo a run works on resolves
// pointer-first ($HOME/.config/homebase/dotfiles), then the variable HOMEBASE_VAR
// names (DOTFILES by default), then ~/dotfiles. A developer's own machine carries
// all three, so a test that builds a temp repo still resolves to the developer's
// real dotfiles unless those channels are cleared: the pointer leaks through HOME,
// DOTFILES/HOMEBASE_VAR leak through the environment, and BASH_ENV leaks because
// every child bash sources it and re-exports the repo var. Isolating HOME also
// keeps the generated scripts' `~/.homebase_env` write out of the real home.
// Tests that exercise resolution set these with t.Setenv.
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
