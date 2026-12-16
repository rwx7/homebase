package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/util"
)

// TestAddToNamesFilesFromTheRunsDialect pins where add-to gets its file names.
//
// add-to used to ask cfg.ShellTOML for the module's `_apply.toml` name while it was
// still *registering* the subcommand, before cobra had parsed a single flag. Two
// things make that wrong rather than merely early. `--shell` and `--templates-dir`
// are applied by PersistentPreRunE, after the tree exists, so the name baked in at
// registration is the dialect homebase.toml happened to name first -- not the one
// this run asked for. And the apply role's output name is what the `_apply.toml`
// name is derived from, so a dialect that names that role differently (SPEC §5.2's
// fish example: `apply = "apply.fish=module/apply.fish"`) gets a module file named
// after some other shell's convention.
//
// The shipped bash and zsh trees name the apply script the same, which is why this
// is invisible in day-to-day use -- and why the fixture here builds a second
// dialect instead of trusting two runs over bash and zsh to agree.
func TestAddToNamesFilesFromTheRunsDialect(t *testing.T) {
	cfg, repo := newTestConfig(t) // the dialect loaded when the tree is built: prefix `_`, apply.sh

	// A second dialect with no prefix, whose apply role lands in `apply.zsh`, so its
	// module config must be `apply.toml` rather than `_apply.toml`.
	altDir := filepath.Join(repo, "alt_templates")
	if err := os.MkdirAll(filepath.Join(altDir, "module"), 0o755); err != nil {
		t.Fatal(err)
	}
	altTOML := "load_profile = \"load.zsh\"\napply_profile = \"apply.sh\"\nprefix = \"\"\n" +
		"[module_templates]\napply = \"apply.zsh=module/apply.zsh\"\n"
	if err := os.WriteFile(filepath.Join(altDir, "shell.toml"), []byte(altTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(altDir, "module", "apply.zsh"), []byte("#!/usr/bin/env zsh\nhomebase apply --toml .\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	alt, err := config.NewShellTOML(repo, "alt_templates")
	if err != nil {
		t.Fatal(err)
	}

	// Register with the first dialect, then swap in the second the way
	// PersistentPreRunE does once --shell/--templates-dir have been parsed.
	root := &cobra.Command{Use: "homebase"}
	if err := cmdAddTo(root, cfg); err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = alt

	src := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(src, []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	root.SetArgs([]string{"add-to", "mymod", src})
	if err := root.Execute(); err != nil {
		t.Fatalf("add-to failed: %v", err)
	}

	modDir := filepath.Join(repo, "mymod")
	if !util.ExistsFile(filepath.Join(modDir, "apply.toml")) {
		t.Errorf("the run's dialect names its apply file `apply.zsh`, so the module config should be apply.toml; module dir: %s", lsDir(t, modDir))
	}
	if util.ExistsFile(filepath.Join(modDir, "_apply.toml")) {
		t.Errorf("wrote _apply.toml, the name derived from the dialect loaded at registration, not the run's dialect")
	}
	// The scaffolded script itself must follow the run's dialect too.
	if !util.ExistsFile(filepath.Join(modDir, "apply.zsh")) {
		t.Errorf("scaffolded apply script does not follow the run's dialect; module dir: %s", lsDir(t, modDir))
	}
}

func lsDir(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "(unreadable: " + err.Error() + ")"
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return "[" + strings.Join(names, " ") + "]"
}
