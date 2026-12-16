package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// writeShellDir creates a minimal shell template dir inside repo.
func writeShellDir(t *testing.T, repo, name, loadProfile string) string {
	t.Helper()
	dir := filepath.Join(repo, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := "load_profile = \"" + loadProfile + "\"\napply_profile = \"apply.sh\"\nprefix = \"_\"\n[module_templates]\napply = \"module/apply.sh\"\n"
	if err := os.WriteFile(filepath.Join(dir, "shell.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestNewShellTOMLApplyFileFormat(t *testing.T) {
	repo := t.TempDir()

	dir := writeShellDir(t, repo, "shell_templates", "load.zsh")
	shell, err := NewShellTOML("", dir)
	if err != nil {
		t.Fatal(err)
	}

	// apply dialect defaults to bash until a shell.toml declares otherwise
	if shell.ApplyFileFormat != "/usr/bin/env bash %s" {
		t.Errorf("ApplyFileFormat default = %q", shell.ApplyFileFormat)
	}
}

func TestSelectShellDirPrecedence(t *testing.T) {
	repo := t.TempDir()

	zshDir := writeShellDir(t, repo, filepath.Join(".homebase", "zsh"), "load.zsh")
	bashDir := writeShellDir(t, repo, filepath.Join(".homebase", "bash"), "load.sh")

	cfg := &Configuration{RepoDir: repo, HomebaseTOML: &HomebaseTOML{}}
	cfg.SetTemplatesDir(".homebase")
	if cfg.TemplatesDir != filepath.Join(repo, ".homebase") {
		t.Fatalf("TemplatesDir = %q", cfg.TemplatesDir)
	}

	// default selection with no $SHELL and no default_shell: the bash floor
	if dir := cfg.selectShellDir(""); dir != bashDir {
		t.Errorf("selectShellDir(\"\") = %q, want %q", dir, bashDir)
	}

	// per-run override: .homebase/bash
	if dir := cfg.selectShellDir("bash"); dir != bashDir {
		t.Errorf("selectShellDir(\"bash\") = %q, want %q", dir, bashDir)
	}

	// explicit override wins over homebase.toml
	cfg.HomebaseTOML.ShellTemplatesDir = zshDir
	if dir := cfg.selectShellDir("bash"); dir != bashDir {
		t.Errorf("override should win over shell_templates_dir: got %q", dir)
	}

	// homebase.toml is the config source of truth
	if dir := cfg.selectShellDir(""); dir != zshDir {
		t.Errorf("selectShellDir(\"\") with shell_templates_dir = %q, want %q", dir, zshDir)
	}

	// unknown shell falls back to the embedded templates, which fail to open
	cfg.HomebaseTOML.ShellTemplatesDir = ""
	if err := cfg.LoadShell("nonesuch"); err == nil {
		t.Errorf("expected error for unknown shell")
	}

	// unknown explicit name without a local dir errors (no embedded fallback)
	writeShellDir(t, repo, filepath.Join("tplroot", "weird"), "load.fsh")
	cfg.SetTemplatesDir("tplroot")
	if err := cfg.LoadShell("weird"); err != nil {
		t.Errorf("custom templates dir selection failed: %v", err)
	}
	if cfg.ShellTOML.LoadProfile != "load.fsh" {
		t.Errorf("LoadProfile = %q", cfg.ShellTOML.LoadProfile)
	}
}

func TestSelectedShellsPrecedence(t *testing.T) {
	cfg := &Configuration{HomebaseTOML: &HomebaseTOML{}}

	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	want := []string{"zsh", "bash"}
	if got := cfg.SelectedShells(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("SelectedShells() = %q, want %q", got, want)
	}

	// --shell narrows the run to one shell
	cfg.RunShell = "bash"
	if got := cfg.SelectedShells(); len(got) != 1 || got[0] != "bash" {
		t.Errorf("with RunShell set: %q, want [bash]", got)
	}
}

func TestSelectShellSwapsShellAndProfile(t *testing.T) {
	repo := t.TempDir()
	zshDir := writeShellDir(t, repo, filepath.Join(".homebase", "zsh"), "load.zsh")
	bashDir := writeShellDir(t, repo, filepath.Join(".homebase", "bash"), "load.bash")

	cfg := &Configuration{RepoDir: repo, HomebaseTOML: &HomebaseTOML{}}
	cfg.SetTemplatesDir(".homebase")

	if err := cfg.SelectShell("zsh"); err != nil {
		t.Fatal(err)
	}
	if cfg.ShellTOML.Dir() != zshDir || cfg.Profile == nil {
		t.Fatalf("zsh selection: dir=%q profile=%v", cfg.ShellTOML.Dir(), cfg.Profile)
	}

	// a second selection replaces both halves, so the loader loop cannot
	// discover zsh's modules and render them through bash's templates
	if err := cfg.SelectShell("bash"); err != nil {
		t.Fatal(err)
	}
	if cfg.ShellTOML.Dir() != bashDir {
		t.Errorf("bash selection kept dir %q, want %q", cfg.ShellTOML.Dir(), bashDir)
	}
}

func TestLoaderSubdirNames(t *testing.T) {
	repo := t.TempDir()
	writeShellDir(t, repo, filepath.Join(".homebase", "zsh"), "load.zsh")
	cfg := &Configuration{RepoDir: repo, HomebaseTOML: &HomebaseTOML{}}
	cfg.SetTemplatesDir(".homebase")
	if err := cfg.SelectShell(""); err != nil {
		t.Fatal(err)
	}

	// unnamed selection takes the base of the resolved templates dir: with no
	// $SHELL and no default_shell that is the bash floor, and this repo has no
	// .homebase/bash, so it resolves to the embedded bash templates
	if got := cfg.LoaderSubdir(""); got != "bash" {
		t.Errorf("LoaderSubdir(\"\") = %q, want bash", got)
	}
	if got := cfg.LoaderSubdir("zsh"); got != "zsh" {
		t.Errorf("LoaderSubdir(zsh) = %q, want zsh", got)
	}
}

// writeDialectShellDir writes a shell template dir whose role files carry the
// dialect's extension, the way the embedded templates name them, so a bash run
// and a zsh run discover different files.
func writeDialectShellDir(t *testing.T, repo, name, ext string) string {
	t.Helper()

	dir := filepath.Join(repo, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`load_profile = "load.%[1]s"
apply_profile = "apply.%[1]s"
apply_file_format = "/usr/bin/env bash %%s"
prefix = "_"
[module_templates]
apply = "apply.%[1]s=module/apply.%[1]s"
env = "env.%[1]s=module/env.%[1]s"
config = "config.%[1]s=module/config.%[1]s"
completion = "completion.%[1]s=module/completion.%[1]s"
`, ext)
	if err := os.WriteFile(filepath.Join(dir, "shell.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeScopedModule creates a module holding one env script per dialect given,
// plus an _apply.toml whose shells key holds the given body ("" writes none).
func writeScopedModule(t *testing.T, repo, name, shells string, dialects ...string) {
	t.Helper()

	dir := filepath.Join(repo, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, ext := range dialects {
		if err := os.WriteFile(filepath.Join(dir, "_env."+ext), []byte(""), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if shells != "" {
		body := "shells = " + shells + "\n"
		if err := os.WriteFile(filepath.Join(dir, "_apply.toml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// scopeRepo builds a repo whose modules declare bash only, zsh only and no shell
// at all, each with an env script in both dialects, and points .homebase at
// template dirs for both shells.
func scopeRepo(t *testing.T) *Configuration {
	t.Helper()

	repo := t.TempDir()
	writeDialectShellDir(t, repo, filepath.Join(".homebase", "bash"), "sh")
	writeDialectShellDir(t, repo, filepath.Join(".homebase", "zsh"), "zsh")
	writeScopedModule(t, repo, "bashonly", `["bash"]`, "sh", "zsh")
	writeScopedModule(t, repo, "zshonly", `["zsh"]`, "sh", "zsh")
	writeScopedModule(t, repo, "shared", "", "sh", "zsh")

	cfg := &Configuration{RepoDir: repo, HomebaseTOML: &HomebaseTOML{}}
	cfg.SetTemplatesDir(".homebase")
	return cfg
}

// TestSelectShellDiscoversEveryModuleForItsDialect: selecting a shell loads that
// shell's templates and a profile discovered through them, and it hands over
// every module whatever its shells say. Inclusion is a template decision, so the
// profile's job is to carry each row with its module's shells attached.
func TestSelectShellDiscoversEveryModuleForItsDialect(t *testing.T) {
	cfg := scopeRepo(t)

	for _, shellName := range []string{"zsh", "bash"} {
		if err := cfg.SelectShell(shellName); err != nil {
			t.Fatal(err)
		}

		for _, name := range []string{"bashonly", "zshonly", "shared"} {
			m := cfg.Profile.GetModule(name)
			if m == nil {
				t.Fatalf("%s run: module %s is gone: a run discovers every module, it does not narrow one out",
					shellName, name)
			}
			if !m.Enabled {
				t.Errorf("%s run: %s Enabled = false, want an enabled answer: only the templates decide",
					shellName, name)
			}
		}

		// The rows are the dialect's own files, and each keeps its module's list,
		// which is what a template tests against the shells the file serves.
		ext := "zsh"
		if shellName == "bash" {
			ext = "sh"
		}
		wantShells := map[string][]string{"bashonly": {"bash"}, "zshonly": {"zsh"}, "shared": {AllShells}}
		rows := cfg.Profile.RoleScripts(EnvRole, nil)
		if got := names(rows); !slices.Equal(got, []string{"bashonly/_env." + ext, "shared/_env." + ext, "zshonly/_env." + ext}) {
			t.Errorf("%s env rows = %v, want every module's row", shellName, got)
		}
		for _, row := range rows {
			if !reflect.DeepEqual(row.Shells, wantShells[row.Module]) {
				t.Errorf("%s run: %s row Shells = %v, want %v",
					shellName, row.Module, row.Shells, wantShells[row.Module])
			}
			if !row.Enabled {
				t.Errorf("%s run: %s row = %+v, want an enabled row", shellName, row.Module, row)
			}
		}
	}
}

// TestUnnamedShellSelectionDiscoversEverything: an unnamed selection stands for
// whatever template dir homebase.toml names, and a directory basename is not a
// shell name homebase ever read. Guessing one would empty a loader over a naming
// convention.
func TestUnnamedShellSelectionDiscoversEverything(t *testing.T) {
	repo := t.TempDir()
	writeDialectShellDir(t, repo, filepath.Join("tplroot", "custom"), "sh")
	writeScopedModule(t, repo, "zshonly", `["zsh"]`, "sh", "zsh")

	cfg := &Configuration{RepoDir: repo, HomebaseTOML: &HomebaseTOML{}}
	cfg.SetTemplatesDir("tplroot")
	cfg.HomebaseTOML.ShellTemplatesDir = filepath.Join(repo, "tplroot", "custom")

	if err := cfg.SelectShell(""); err != nil {
		t.Fatal(err)
	}
	if m := cfg.Profile.GetModule("zshonly"); m == nil || !m.Enabled {
		t.Errorf("zshonly = %+v, want an unnamed selection to narrow nothing", cfg.Profile.GetModule("zshonly"))
	}
}

func TestKnownShellsReadsBothTemplateTrees(t *testing.T) {
	repo := t.TempDir()
	writeShellDir(t, repo, filepath.Join(".homebase", "weird"), "load.fish")
	writeShellDir(t, repo, filepath.Join(".homebase", "zsh"), "load.zsh")

	cfg := &Configuration{RepoDir: repo, HomebaseTOML: &HomebaseTOML{}}
	cfg.SetTemplatesDir(".homebase")

	// The embedded tree contributes bash and zsh, the repo's own container adds
	// weird, and a name present in both trees appears once.
	want := []string{"bash", "weird", "zsh"}
	if got := cfg.knownShells(); !slices.Equal(got, want) {
		t.Errorf("knownShells() = %v, want %v", got, want)
	}
}

func TestProfileNamesShellsHomebaseCannotServe(t *testing.T) {
	modules := map[string][]string{"fishy": {"_env.sh"}, "zshonly": {"_env.sh"}}
	tomls := map[string]string{
		"fishy":   "shells = [\"fish\"]\n",
		"zshonly": "shells = [\"zsh\"]\n",
	}

	// A shell homebase has no templates for is a repo synced onto a machine that
	// does have it, so it must not fail discovery. It does have to be said out
	// loud, or the module simply stops appearing everywhere.
	profile, err := discoverKnown(t, []string{"bash", "zsh"}, modules, tomls)
	if err != nil {
		t.Fatalf("an unknown declared shell failed discovery: %v", err)
	}
	if got := profile.UnknownShells; !slices.Equal(got, []string{"fish"}) {
		t.Errorf("UnknownShells = %v, want [fish]: a legal name homebase has no templates for", got)
	}
	if m := profile.GetModule("fishy"); m == nil || !m.Enabled {
		t.Errorf("fishy = %+v, want a module discovery answers for whatever its shells say", m)
	}
	// UnmatchedShells names the zsh-only module a bash run leaves out, and stays
	// quiet about fishy: the UnknownShells warning above already names that one,
	// and one warning per module is what reaches a person.
	if got, want := profile.UnmatchedShells([]string{"bash"}), []string{"zshonly=zsh"}; !slices.Equal(got, want) {
		t.Errorf("UnmatchedShells = %v, want %v", got, want)
	}

	// Without a list of known shells homebase has no opinion to warn about.
	quiet, err := discoverKnown(t, nil, modules, tomls)
	if err != nil {
		t.Fatal(err)
	}
	if len(quiet.UnknownShells) != 0 {
		t.Errorf("UnknownShells = %v with no Known table, want none", quiet.UnknownShells)
	}
}
