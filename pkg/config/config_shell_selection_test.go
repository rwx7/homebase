package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newSelectionConfig builds a config over a repo whose .homebase holds zsh and
// bash template dirs, which is the layout a real dotfiles repo uses, with no
// homebase.toml keys set yet.
func newSelectionConfig(t *testing.T) *Configuration {
	t.Helper()

	repo := t.TempDir()
	writeShellDir(t, repo, filepath.Join(".homebase", "zsh"), "load.zsh")
	writeShellDir(t, repo, filepath.Join(".homebase", "bash"), "load.bash")

	cfg := &Configuration{RepoDir: repo, HomebaseTOML: &HomebaseTOML{}}
	cfg.SetTemplatesDir(".homebase")

	return cfg
}

func TestSelectedShellsResolvesConfiguredList(t *testing.T) {
	cfg := newSelectionConfig(t)

	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	if got := cfg.SelectedShells(); strings.Join(got, ",") != "zsh,bash" {
		t.Errorf("SelectedShells() = %q, want [zsh bash] in the order written", got)
	}

	// ALL expands to every shell homebase has templates for, in place, so a repo
	// that wants its own shell first and everything else after gets that.
	cfg.HomebaseTOML.Shells = []string{"zsh", AllShells}
	if got := cfg.SelectedShells(); strings.Join(got, ",") != "zsh,bash" {
		t.Errorf("SelectedShells() with ALL = %q, want [zsh bash]: zsh named outright, then every known shell it does not already name", got)
	}
}

func TestSelectedShellsFallsBackToDefaultShell(t *testing.T) {
	cfg := newSelectionConfig(t)

	cfg.HomebaseTOML.DefaultShell = "fish"
	if got := cfg.SelectedShells(); strings.Join(got, ",") != "fish" {
		t.Errorf("SelectedShells() with default_shell = fish = %q, want [fish]", got)
	}

	cfg.HomebaseTOML.DefaultShell = ""
	if got := cfg.SelectedShells(); strings.Join(got, ",") != "bash,zsh" {
		t.Errorf("SelectedShells() with nothing configured = %q, want every known shell", got)
	}
}

func TestRunShellNarrowsToASingleShell(t *testing.T) {
	cfg := newSelectionConfig(t)
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	cfg.RunShell = "zsh"

	if got := cfg.SelectedShells(); strings.Join(got, ",") != "zsh" {
		t.Errorf("SelectedShells() with --shell zsh = %q, want [zsh]", got)
	}
}

func TestRunShellAllNarrowsNothing(t *testing.T) {
	cfg := newSelectionConfig(t)
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	cfg.RunShell = AllShells

	if got := cfg.SelectedShells(); strings.Join(got, ",") != "zsh,bash" {
		t.Errorf("SelectedShells() with --shell ALL = %q, want the configured list", got)
	}
}

func TestDialectShellPrefersFlagThenTemplateDirThenList(t *testing.T) {
	cfg := newSelectionConfig(t)
	cfg.HomebaseTOML.Shells = []string{"bash", "zsh"}

	if cfg.DialectShell() != "bash" {
		t.Errorf("DialectShell() = %q, want the first shell of the list", cfg.DialectShell())
	}

	// A repo that names one template dir outright owns the dialect, so there is
	// no shell name to select: the empty answer means "use that dir".
	cfg.HomebaseTOML.ShellTemplatesDir = "@shell_templates/zsh"
	if got := cfg.DialectShell(); got != "" {
		t.Errorf("DialectShell() with shell_templates_dir = %q, want \"\"", got)
	}
	if got := cfg.selectShellDir(cfg.DialectShell()); got != "@shell_templates/zsh" {
		t.Errorf("selectShellDir(DialectShell()) = %q, want @shell_templates/zsh", got)
	}

	cfg.HomebaseTOML.ShellTemplatesDir = ""
	cfg.RunShell = "zsh"
	if got := cfg.DialectShell(); got != "zsh" {
		t.Errorf("DialectShell() with --shell zsh = %q, want zsh", got)
	}
}

func TestDialectShellIgnoresTheLoginShell(t *testing.T) {
	cfg := newSelectionConfig(t)
	cfg.HomebaseTOML.Shells = []string{"zsh"}

	// The same command has to generate the same output from a zsh session, a bash
	// one and a cron job, so the login shell names nothing here.
	t.Setenv("SHELL", "/usr/bin/bash")

	if got := cfg.DialectShell(); got != "zsh" {
		t.Errorf("DialectShell() with SHELL=/usr/bin/bash = %q, want zsh: $SHELL selects nothing", got)
	}
	if got := cfg.selectShellDir(""); !strings.HasSuffix(got, filepath.Join(".homebase", "zsh")) {
		t.Errorf("selectShellDir(\"\") = %q, want the zsh template dir the list names", got)
	}
}

func TestEmptyShellsListIsAnError(t *testing.T) {
	repo := t.TempDir()
	path := filepath.Join(repo, HomebaseTOMLBase)
	if err := os.WriteFile(path, []byte("shells = []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := NewHomebaseTOML(repo)
	if err == nil {
		t.Fatal("shells = [] loaded without an error, want one: it is a question with no answer")
	}
	for _, want := range []string{"shells", AllShells} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

func TestUnknownRunShellIsRejected(t *testing.T) {
	cfg := newSelectionConfig(t)
	cfg.RunShell = "ksh"

	err := cfg.SelectShell(cfg.RunShell)
	if err == nil {
		t.Fatal("--shell ksh loaded without an error, want one")
	}
	for _, want := range []string{"ksh", "zsh", "bash"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q: it must name the shell that failed and the shells that exist", err, want)
		}
	}
}

// TestConfiguredShellShapeIsAnError: the shapes a module's shells key is refused
// for are refused for the repo's own keys too. A blank entry in homebase.toml
// decides what a whole run generates, and today it reaches the filesystem as a
// path with nothing in it: open _assets/shell_templates/shell.toml.
func TestConfiguredShellShapeIsAnError(t *testing.T) {
	for _, tc := range []struct {
		body   string
		wanted string
	}{
		{`shells = [""]`, "blank"},
		{`shells = ["*"]`, AllShells},
		{`shells = ["fish/zsh"]`, "not a shell name"},
		{`default_shell = "*"`, AllShells},
		{`default_shell = "a/b"`, "not a shell name"},
	} {
		repo := t.TempDir()
		if err := os.WriteFile(filepath.Join(repo, HomebaseTOMLBase), []byte(tc.body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		ht, err := NewHomebaseTOML(repo)
		if err == nil {
			t.Errorf("%s loaded as %v, want an error naming %q", tc.body, ht, tc.wanted)
			continue
		}
		if !strings.Contains(err.Error(), tc.wanted) {
			t.Errorf("%s error %q does not name %q", tc.body, err, tc.wanted)
		}
	}
}

// TestUnknownConfiguredShellNamesTheTemplatesThatExist: the shell the ladder
// picks with no --shell is validated like one the user typed. A typo in
// homebase.toml should meet the message that names the shells that do exist,
// not a path into the embedded template tree.
func TestUnknownConfiguredShellNamesTheTemplatesThatExist(t *testing.T) {
	for _, tc := range []struct {
		name   string
		shells []string
		def    string
	}{
		{"first entry of shells", []string{"ksh", "zsh"}, ""},
		{"default_shell", nil, "ksh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := newSelectionConfig(t)
			cfg.HomebaseTOML.Shells = tc.shells
			cfg.HomebaseTOML.DefaultShell = tc.def

			err := cfg.LoadShell("")
			if err == nil {
				t.Fatal("a run whose dialect names no templates loaded without an error")
			}
			for _, want := range []string{"ksh", "homebase has templates for"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %q", err, want)
				}
			}
		})
	}
}
