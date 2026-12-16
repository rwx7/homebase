package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/rwx7/homebase/pkg/config"
)

// writeDialect writes a minimal shell.toml for one shell under templatesDir and
// returns its directory. load_profile and apply_profile must be set:
// config.NewShellTOML panics without them.
func writeDialect(t *testing.T, templatesDir, shell, prefix string) string {
	t.Helper()
	dir := filepath.Join(templatesDir, shell)
	body := "load_profile = \"load.zsh.j2\"\n" +
		"apply_profile = \"apply_profile.sh.j2\"\n" +
		"prefix = \"" + prefix + "\"\n"
	writeFile(t, filepath.Join(dir, "shell.toml"), body)
	return dir
}

func dialectAt(t *testing.T, dir string) *config.ShellTOML {
	t.Helper()
	shell, err := config.NewShellTOML("", dir)
	if err != nil {
		t.Fatalf("NewShellTOML(%s): %v", dir, err)
	}
	return shell
}

func TestLoadShellDialects(t *testing.T) {
	dir := t.TempDir()
	writeDialect(t, dir, "zsh", "_")
	writeDialect(t, dir, "bash", "_")

	dialects, err := loadShellDialects(dir)
	if err != nil {
		t.Fatalf("loadShellDialects: %v", err)
	}
	if len(dialects) != 2 {
		t.Errorf("got %d dialects, want 2", len(dialects))
	}

	empty := t.TempDir()
	if _, err := loadShellDialects(empty); err == nil {
		t.Error("expected error for templates dir with no shell.toml, got nil")
	}
}

func TestCurrentPrefixRejectsDisagreement(t *testing.T) {
	dir := t.TempDir()
	zsh := dialectAt(t, writeDialect(t, dir, "zsh", "_"))
	bash := dialectAt(t, writeDialect(t, dir, "bash", "+"))

	if _, err := currentPrefix([]*config.ShellTOML{zsh, bash}); err == nil {
		t.Fatal("expected error for disagreeing prefixes, got nil")
	} else if msg := err.Error(); !strings.Contains(msg, "zsh") || !strings.Contains(msg, "bash") {
		t.Errorf("error should name both shells, got: %v", err)
	}

	agree := t.TempDir()
	d1 := dialectAt(t, writeDialect(t, agree, "zsh", "_"))
	d2 := dialectAt(t, writeDialect(t, agree, "bash", "_"))
	got, err := currentPrefix([]*config.ShellTOML{d1, d2})
	if err != nil {
		t.Fatalf("currentPrefix agreeing: %v", err)
	}
	if got != "_" {
		t.Errorf("got prefix %q, want _", got)
	}
}

func TestValidateNewPrefix(t *testing.T) {
	cases := []struct {
		new, current string
		wantErr      bool
	}{
		{"", "_", true},    // empty
		{"a*b", "_", true}, // glob star
		{"a?b", "_", true}, // glob question
		{"a[b", "_", true}, // glob bracket
		{"a/b", "_", true}, // slash
		{"_", "_", true},   // same as current
		{"+", "_", false},  // valid
	}
	for _, c := range cases {
		err := validateNewPrefix(c.new, c.current)
		if c.wantErr && err == nil {
			t.Errorf("validateNewPrefix(%q, %q): expected error, got nil", c.new, c.current)
		}
		if !c.wantErr && err != nil {
			t.Errorf("validateNewPrefix(%q, %q): expected nil, got %v", c.new, c.current, err)
		}
	}
}
