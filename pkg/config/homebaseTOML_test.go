package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultShellKey(t *testing.T) {
	cases := map[string]struct {
		tomlBody string
		want     string
	}{
		// the code floor lives in shell selection, not in this struct: an
		// absent key is the zero value (SPEC §5.3)
		"unset gives the zero value": {``, ""},
		"explicit value is honored":  {"default_shell = 'zsh'\n", "zsh"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			err := os.WriteFile(filepath.Join(repo, "homebase.toml"), []byte(tc.tomlBody), 0o644)
			if err != nil {
				t.Fatal(err)
			}

			homebase, err := NewHomebaseTOML(repo)
			if err != nil {
				t.Fatal(err)
			}

			if homebase.DefaultShell != tc.want {
				t.Errorf("DefaultShell = %q, want %q", homebase.DefaultShell, tc.want)
			}
		})
	}
}

func TestDefaultFilePriority(t *testing.T) {
	cases := map[string]struct {
		tomlBody string
		want     int
	}{
		"unset gives the default": {``, DefaultFilePriority},
		"explicit zero is a slot": {"default_file_priority = 0\n", 0},
		"explicit value wins":     {"default_file_priority = 500\n", 500},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			err := os.WriteFile(filepath.Join(repo, "homebase.toml"), []byte(tc.tomlBody), 0o644)
			if err != nil {
				t.Fatal(err)
			}

			homebase, err := NewHomebaseTOML(repo)
			if err != nil {
				t.Fatal(err)
			}

			if homebase.DefaultFilePriority != tc.want {
				t.Errorf("DefaultFilePriority = %d, want %d", homebase.DefaultFilePriority, tc.want)
			}
		})
	}
}
