package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rwx7/homebase/pkg/util"
)

// TestAddToScriptsSkipsExistingSibling pins the guard in writeModuleScript: before
// scaffolding a module script, homebase looks for another file the same role could
// have produced (for `_config.zsh` the pattern is `_config*.zsh`, because a role can
// be renamed in _apply.toml) and refuses to write if one exists.
//
// The pattern has exactly one wildcard, inside a single path segment, and the
// wildcard means "any non-separator characters" -- which is why the glob library can
// be the stdlib one. Two behaviours are pinned here and one of them is a fix:
//
//   - The guard fires and the pre-existing scripts are left alone.
//   - The file named in the SKIP line is the lexicographically first match. The
//     previous glob returned readdir order, so which name got reported depended on
//     the directory; two runs over the same repo could name different files.
func TestAddToScriptsSkipsExistingSibling(t *testing.T) {
	cfg, repo := newTestConfig(t)

	// created in reverse order so a readdir-ordered glob would report _configzzz.zsh
	writeTestFile(t, filepath.Join(repo, "moddir", "_configzzz.zsh"), "#!/usr/bin/env zsh\nold\n")
	writeTestFile(t, filepath.Join(repo, "moddir", "_configaaa.zsh"), "#!/usr/bin/env zsh\nold\n")

	srcDir := filepath.Join(t.TempDir(), "some-dir")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := captureStdout(t, func() error {
		return runAddTo(t, cfg, "moddir", srcDir, "--scripts", "config")
	})
	if err != nil {
		t.Fatalf("add-to failed: %v\n%s", err, out)
	}

	if !strings.Contains(out, "SKIP") {
		t.Errorf("expected a SKIP line, got:\n%s", out)
	}
	if !strings.Contains(out, "_configaaa.zsh") {
		t.Errorf("SKIP line should name the first match in sorted order, got:\n%s", out)
	}
	if util.Exists(filepath.Join(repo, "moddir", "_config.zsh")) {
		t.Error("_config.zsh was written despite a matching script already existing")
	}
	for _, keep := range []string{"_configaaa.zsh", "_configzzz.zsh"} {
		got, err := os.ReadFile(filepath.Join(repo, "moddir", keep))
		if err != nil {
			t.Errorf("%s missing: %v", keep, err)
			continue
		}
		if !strings.Contains(string(got), "old") {
			t.Errorf("%s was overwritten: %q", keep, got)
		}
	}
}

// TestAddToScriptsWritesWhenNoSibling: the same guard must not block the normal
// case, so the pin above cannot be satisfied by a glob that matches nothing.
func TestAddToScriptsWritesWhenNoSibling(t *testing.T) {
	cfg, repo := newTestConfig(t)
	writeTestFile(t, filepath.Join(repo, "clean", "_config.other"), "unrelated\n")

	srcDir := filepath.Join(t.TempDir(), "some-dir")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := captureStdout(t, func() error {
		return runAddTo(t, cfg, "clean", srcDir, "--scripts", "config")
	})
	if err != nil {
		t.Fatalf("add-to failed: %v\n%s", err, out)
	}
	if !util.Exists(filepath.Join(repo, "clean", "_config.zsh")) {
		t.Errorf("expected _config.zsh to be scaffolded, output:\n%s", out)
	}
}
