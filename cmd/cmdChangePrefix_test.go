package cmd

import (
	"os"
	"os/exec"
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

// writeDialectTemplates writes a shell.toml with module_templates for one shell
// and returns its directory, so Spec(role).Out resolves to prefix+role output.
func writeDialectTemplates(t *testing.T, templatesDir, shell, prefix, moduleTemplates string) string {
	t.Helper()
	dir := filepath.Join(templatesDir, shell)
	body := "load_profile = \"load.zsh.j2\"\n" +
		"apply_profile = \"apply_profile.sh.j2\"\n" +
		"prefix = \"" + prefix + "\"\n" +
		"[module_templates]\n" + moduleTemplates + "\n"
	writeFile(t, filepath.Join(dir, "shell.toml"), body)
	return dir
}

func TestEnumerateRenamesRoles(t *testing.T) {
	repo := t.TempDir()
	writeTestModule(t, repo, "m", map[string]string{
		"_apply.sh":       "",
		"_apply-00.sh":    "",
		"_env.sh":         "",
		"_env-10.sh":      "",
		"_config.zsh":     "",
		"_completion.zsh": "",
		"_apply.toml":     "",
	})
	templates := t.TempDir()
	zshDir := writeDialectTemplates(t, templates, "zsh", "_",
		"apply = \"apply.sh=module/apply.sh\"\nenv = \"env.sh=module/env.sh\"\nconfig = \"config.zsh=module/config.zsh\"\ncompletion = \"completion.zsh=module/completion.zsh\"")
	bashDir := writeDialectTemplates(t, templates, "bash", "_",
		"apply = \"apply.sh=module/apply.sh\"\nenv = \"env.sh=module/env.sh\"\nconfig = \"config.bash=module/config.bash\"\ncompletion = \"completion.bash=module/completion.bash\"")
	zsh := dialectAt(t, zshDir)
	bash := dialectAt(t, bashDir)

	renames, err := enumerateRenames(repo, []*config.ShellTOML{zsh, bash}, "_", "+")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range renames {
		got[filepath.Base(r.oldPath)] = filepath.Base(r.newPath)
	}
	want := map[string]string{
		"_apply.sh":       "+apply.sh",
		"_apply-00.sh":    "+apply-00.sh",
		"_env.sh":         "+env.sh",
		"_env-10.sh":      "+env-10.sh",
		"_config.zsh":     "+config.zsh",
		"_completion.zsh": "+completion.zsh",
		"_apply.toml":     "+apply.toml",
	}
	for old, want := range want {
		if got[old] != want {
			t.Errorf("rename %q: got %q, want %q", old, got[old], want)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d renames, want %d: %v", len(got), len(want), got)
	}
}

func TestEnumerateRenamesSkipsNonRoleFiles(t *testing.T) {
	repo := t.TempDir()
	writeTestModule(t, repo, "m", map[string]string{
		"_antidote":       "", // no role extension
		"_config.zsh.zwc": "", // compiled artifact
		"notes.txt":       "", // plain file
	})
	templates := t.TempDir()
	zshDir := writeDialectTemplates(t, templates, "zsh", "_",
		"apply = \"apply.sh=module/apply.sh\"\nenv = \"env.sh=module/env.sh\"")
	zsh := dialectAt(t, zshDir)

	renames, err := enumerateRenames(repo, []*config.ShellTOML{zsh}, "_", "+")
	if err != nil {
		t.Fatal(err)
	}
	if len(renames) != 0 {
		t.Errorf("expected no renames, got %d: %v", len(renames), renames)
	}
}

func TestEnumerateRenamesEnabledScript(t *testing.T) {
	repo := t.TempDir()
	writeTestModule(t, repo, "m", map[string]string{
		"_apply.toml": "enabled_script = \"_enabled.sh\"\n",
		"_enabled.sh": "exit 0\n",
	})
	writeTestModule(t, repo, "n", map[string]string{
		"_apply.toml": "enabled_script = \"check.sh\"\n",
		"check.sh":    "exit 0\n",
	})
	templates := t.TempDir()
	zshDir := writeDialectTemplates(t, templates, "zsh", "_",
		"apply = \"apply.sh=module/apply.sh\"\nenv = \"env.sh=module/env.sh\"")
	zsh := dialectAt(t, zshDir)

	renames, err := enumerateRenames(repo, []*config.ShellTOML{zsh}, "_", "+")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range renames {
		got[filepath.Base(r.oldPath)] = filepath.Base(r.newPath)
	}
	if got["_enabled.sh"] != "+enabled.sh" {
		t.Errorf("enabled script rename: got %q, want +enabled.sh", got["_enabled.sh"])
	}
	if _, ok := got["check.sh"]; ok {
		t.Errorf("check.sh should not be renamed (no old prefix), got %v", got)
	}
}

func TestApplyRenamesMoves(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.sh"), "x")
	writeFile(t, filepath.Join(dir, "b.sh"), "y")
	renames := []renamePlan{
		{oldPath: filepath.Join(dir, "a.sh"), newPath: filepath.Join(dir, "+a.sh")},
		{oldPath: filepath.Join(dir, "b.sh"), newPath: filepath.Join(dir, "+b.sh")},
	}
	if err := applyRenames(dir, renames); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.sh")); !os.IsNotExist(err) {
		t.Errorf("a.sh should be gone")
	}
	if _, err := os.Stat(filepath.Join(dir, "+a.sh")); err != nil {
		t.Errorf("+a.sh should exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.sh")); !os.IsNotExist(err) {
		t.Errorf("b.sh should be gone")
	}
	if _, err := os.Stat(filepath.Join(dir, "+b.sh")); err != nil {
		t.Errorf("+b.sh should exist: %v", err)
	}
}

func TestApplyRenamesRefusesCollision(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.sh"), "x")
	writeFile(t, filepath.Join(dir, "+a.sh"), "target-exists")
	writeFile(t, filepath.Join(dir, "b.sh"), "y")
	writeFile(t, filepath.Join(dir, "+b.sh"), "target-exists")
	renames := []renamePlan{
		{oldPath: filepath.Join(dir, "a.sh"), newPath: filepath.Join(dir, "+a.sh")},
		{oldPath: filepath.Join(dir, "b.sh"), newPath: filepath.Join(dir, "+b.sh")},
	}
	if err := applyRenames(dir, renames); err == nil {
		t.Fatal("expected collision error, got nil")
	}
	// neither source moved
	if _, err := os.Stat(filepath.Join(dir, "a.sh")); err != nil {
		t.Errorf("a.sh should still be in place: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.sh")); err != nil {
		t.Errorf("b.sh should still be in place: %v", err)
	}
}

// TestApplyRenamesUsesGitMv verifies that when the repo is git and the source is
// tracked, applyRenames moves the file with `git mv` so the rename is staged.
func TestApplyRenamesUsesGitMv(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	git("init", "-q")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "test")
	writeFile(t, filepath.Join(dir, "a.sh"), "x")
	git("add", "a.sh")

	renames := []renamePlan{
		{oldPath: filepath.Join(dir, "a.sh"), newPath: filepath.Join(dir, "+a.sh")},
	}
	if err := applyRenames(dir, renames); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "+a.sh")); err != nil {
		t.Errorf("+a.sh should exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.sh")); !os.IsNotExist(err) {
		t.Errorf("a.sh should be gone")
	}
	// git mv stages the rename: +a.sh is tracked, a.sh is no longer.
	if out, err := exec.Command("git", "-C", dir, "ls-files", "--", "+a.sh").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "+a.sh" {
		t.Errorf("+a.sh should be tracked by git mv: out=%q err=%v", out, err)
	}
	if out, err := exec.Command("git", "-C", dir, "ls-files", "--", "a.sh").CombinedOutput(); err == nil && strings.TrimSpace(string(out)) == "a.sh" {
		t.Errorf("a.sh should no longer be tracked: %q", out)
	}
}

func TestReplaceTokensBoundary(t *testing.T) {
	repo := t.TempDir()
	writeTestModule(t, repo, "m", map[string]string{
		"notes.txt": "use _config.bash and _config.bashrc\nrun _apply-10.sh and _apply-100.sh\n",
	})
	tokens := map[string]string{
		"_config.bash": "+config.bash",
		"_apply-10.sh": "+apply-10.sh",
	}
	if err := replaceTokensInModules(repo, tokens); err != nil {
		t.Fatal(err)
	}
	got := string(mustRead(t, filepath.Join(repo, "m", "notes.txt")))
	if !strings.Contains(got, "+config.bash") {
		t.Errorf("_config.bash should be replaced: %q", got)
	}
	if !strings.Contains(got, "+apply-10.sh") {
		t.Errorf("_apply-10.sh should be replaced: %q", got)
	}
	if !strings.Contains(got, "_config.bashrc") {
		t.Errorf("_config.bashrc must be untouched: %q", got)
	}
	if !strings.Contains(got, "_apply-100.sh") {
		t.Errorf("_apply-100.sh must be untouched: %q", got)
	}
}

func TestReplaceTokensUpdatesPriorityKeys(t *testing.T) {
	repo := t.TempDir()
	writeTestModule(t, repo, "m", map[string]string{
		"_apply.toml": "# priority block\n\"_apply-10.sh\" = 10\nenabled_script = \"_enabled.sh\"\n# end\n",
	})
	tokens := map[string]string{
		"_apply-10.sh": "+apply-10.sh",
		"_enabled.sh":  "+enabled.sh",
	}
	if err := replaceTokensInModules(repo, tokens); err != nil {
		t.Fatal(err)
	}
	got := string(mustRead(t, filepath.Join(repo, "m", "_apply.toml")))
	if !strings.Contains(got, `"+apply-10.sh" = 10`) {
		t.Errorf("priority key not updated: %q", got)
	}
	if !strings.Contains(got, `enabled_script = "+enabled.sh"`) {
		t.Errorf("enabled_script not updated: %q", got)
	}
	if !strings.Contains(got, "# priority block") || !strings.Contains(got, "# end") {
		t.Errorf("comments must survive: %q", got)
	}
}

func TestReplaceTokensSkipsBinary(t *testing.T) {
	repo := t.TempDir()
	writeTestModule(t, repo, "m", map[string]string{
		"blob.bin": "\x00\x01_apply-10.sh\x00",
	})
	before := mustRead(t, filepath.Join(repo, "m", "blob.bin"))
	tokens := map[string]string{"_apply-10.sh": "+apply-10.sh"}
	if err := replaceTokensInModules(repo, tokens); err != nil {
		t.Fatal(err)
	}
	after := mustRead(t, filepath.Join(repo, "m", "blob.bin"))
	if string(before) != string(after) {
		t.Errorf("binary file changed: before=%q after=%q", before, after)
	}
}

func TestUpdateShellPrefixes(t *testing.T) {
	// prefix line present, with comments around it
	dir1 := t.TempDir()
	writeFile(t, filepath.Join(dir1, "shell.toml"),
		"# header\nprefix = \"_\"\nload_profile = \"load.zsh.j2\"\napply_profile = \"apply_profile.sh.j2\"\n# footer\n")
	d1 := dialectAt(t, dir1)
	if err := updateShellPrefixes([]*config.ShellTOML{d1}, "+"); err != nil {
		t.Fatal(err)
	}
	got1 := string(mustRead(t, filepath.Join(dir1, "shell.toml")))
	if !strings.Contains(got1, `prefix = "+"`) {
		t.Errorf("prefix not updated: %q", got1)
	}
	if !strings.Contains(got1, "# header") || !strings.Contains(got1, "# footer") {
		t.Errorf("comments must survive: %q", got1)
	}

	// no prefix key -> appended
	dir2 := t.TempDir()
	writeFile(t, filepath.Join(dir2, "shell.toml"),
		"load_profile = \"load.zsh.j2\"\napply_profile = \"apply_profile.sh.j2\"\n")
	d2 := dialectAt(t, dir2)
	if err := updateShellPrefixes([]*config.ShellTOML{d2}, "+"); err != nil {
		t.Fatal(err)
	}
	got2 := string(mustRead(t, filepath.Join(dir2, "shell.toml")))
	if !strings.Contains(got2, `prefix = "+"`) {
		t.Errorf("prefix not appended: %q", got2)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// setupChangePrefixRepo builds a two-shell repo with one module whose files all
// carry the "_" prefix, plus a root bootstrap.sh that references _env.sh (a
// reference change-prefix must warn about, not edit).
func setupChangePrefixRepo(t *testing.T) (*config.Configuration, string) {
	t.Helper()
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	writeTestModule(t, repo, "m", map[string]string{
		"_env.sh":      "# env\n",
		"_apply-00.sh": "# apply\n",
		"_apply.toml":  "enabled_script = \"_enabled.sh\"\n\n[priority]\n\"_apply-00.sh\" = 0\n",
		"_enabled.sh":  "#!/bin/sh\nexit 0\n",
	})
	writeFile(t, filepath.Join(repo, "bootstrap.sh"), "#!/usr/bin/env bash\nsource \"$DOTFILES/$dir/_env.sh\"\n")
	return cfg, repo
}

func TestChangePrefix(t *testing.T) {
	cfg, repo := setupChangePrefixRepo(t)

	out, err := captureStdout(t, func() error {
		return cliCommand([]string{"change-prefix", "+"}, cfg)
	})
	if err != nil {
		t.Fatalf("change-prefix: %v\n%s", err, out)
	}

	// files renamed on disk
	for _, name := range []string{"+env.sh", "+apply-00.sh", "+apply.toml", "+enabled.sh"} {
		if _, err := os.Stat(filepath.Join(repo, "m", name)); err != nil {
			t.Errorf("missing renamed file %s: %v", name, err)
		}
	}
	for _, name := range []string{"_env.sh", "_apply-00.sh", "_apply.toml", "_enabled.sh"} {
		if _, err := os.Stat(filepath.Join(repo, "m", name)); !os.IsNotExist(err) {
			t.Errorf("old file %s should be gone", name)
		}
	}

	// +apply.toml content updated
	applyToml := string(mustRead(t, filepath.Join(repo, "m", "+apply.toml")))
	if !strings.Contains(applyToml, `"+apply-00.sh" = 0`) {
		t.Errorf("priority key not updated: %q", applyToml)
	}
	if !strings.Contains(applyToml, `enabled_script = "+enabled.sh"`) {
		t.Errorf("enabled_script not updated: %q", applyToml)
	}

	// both shell.toml carry prefix = "+"
	for _, shell := range []string{"zsh", "bash"} {
		st := string(mustRead(t, filepath.Join(repo, ".homebase", shell, "shell.toml")))
		if !strings.Contains(st, `prefix = "+"`) {
			t.Errorf("%s shell.toml prefix not updated: %q", shell, st)
		}
	}

	// output lists renames and warns about bootstrap.sh
	if !strings.Contains(out, "+env.sh") {
		t.Errorf("output should list renames: %s", out)
	}
	if !strings.Contains(out, "bootstrap.sh") {
		t.Errorf("output should warn about bootstrap.sh: %s", out)
	}

	// discovery still finds the + scripts
	zsh, err := config.NewShellTOML(repo, filepath.Join(repo, ".homebase", "zsh"))
	if err != nil {
		t.Fatal(err)
	}
	profile, err := config.NewProfile(zsh, repo, 0, []string{"zsh", "bash"})
	if err != nil {
		t.Fatalf("discovery after change-prefix: %v", err)
	}
	var mod *config.Module
	for _, m := range profile.Modules {
		if m.Name == "m" {
			mod = m
			break
		}
	}
	if mod == nil {
		t.Fatal("module m not discovered")
	}
	envScripts := mod.Scripts.Files(config.EnvRole)
	if len(envScripts) != 1 || envScripts[0].Name != "+env.sh" {
		t.Errorf("env scripts = %v, want [+env.sh]", envScripts)
	}
	applyFound := false
	for _, s := range mod.Scripts.Files(config.ApplyRole) {
		if s.Name == "+apply-00.sh" {
			applyFound = true
		}
	}
	if !applyFound {
		t.Errorf("apply scripts missing +apply-00.sh: %v", mod.Scripts.Files(config.ApplyRole))
	}

	// dry-run leaves every file unchanged
	cfg2, repo2 := setupChangePrefixRepo(t)
	if _, err := captureStdout(t, func() error {
		return cliCommand([]string{"change-prefix", "+", "--dry-run"}, cfg2)
	}); err != nil {
		t.Fatalf("change-prefix --dry-run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo2, "m", "_env.sh")); err != nil {
		t.Errorf("dry-run should leave _env.sh in place: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo2, "m", "+env.sh")); !os.IsNotExist(err) {
		t.Errorf("dry-run should not create +env.sh")
	}
	st2 := string(mustRead(t, filepath.Join(repo2, ".homebase", "zsh", "shell.toml")))
	if !strings.Contains(st2, `prefix = "_"`) {
		t.Errorf("dry-run should leave prefix unchanged: %q", st2)
	}
}
