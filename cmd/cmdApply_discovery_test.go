package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeDialectWithEnableCheck gives one dialect dir an enable-check template, so a
// module's enable script resolves for that dialect.
func writeDialectWithEnableCheck(t *testing.T, repo, name string) {
	t.Helper()
	dir := filepath.Join(repo, ".homebase", name)
	writeFile(t, filepath.Join(dir, "shell.toml"),
		"load_profile = \"load.zsh.j2\"\n"+
			"apply_profile = \"apply_profile.sh.j2\"\n"+
			"prefix = \"_\"\n"+
			"[module_templates]\n"+
			"apply = \"apply.sh=module/apply.sh\"\n"+
			"env = \"env.sh=module/env.sh\"\n"+
			"enabled_script = \"enabled.sh=module/enabled.sh\"\n")
	writeFile(t, filepath.Join(dir, "module/enabled.sh"), "#!/bin/sh\nexit 0\n")
}

// countRuns reads the enable check's tally: one line per execution, so the line
// count is the number of times the script ran.
func countRuns(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatal(err)
	}
	return strings.Count(string(b), "run\n")
}

// TestDiscoveryRunsEnableCheckOncePerDialect: discovery is dialect-dependent, so one
// apply over a shells = [zsh, bash] repo needs one profile per dialect -- not one per
// place the run re-selects a shell. A module's enable check forks a process and can
// write (that is how it answers), so how many times it runs is the honest measure of
// how many times discovery rebuilt itself.
//
// Measured before the fix: 8 runs. SelectShell replaced the profile wholesale, and the
// apply path re-selected it eight times -- once up front, twice for the loaders plus a
// restore, twice for the apply groups plus a restore, once per apply pass.
func TestDiscoveryRunsEnableCheckOncePerDialect(t *testing.T) {
	// modules: one dialect profile, so one check.
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	count := filepath.Join(t.TempDir(), "enabled-runs")
	for _, name := range []string{"zsh", "bash"} {
		writeDialectWithEnableCheck(t, repo, name)
	}
	writeTestModule(t, repo, "m", map[string]string{
		"_env.sh":     "",
		"_apply.toml": "enabled_script = \"_enabled.sh\"\n",
		"_enabled.sh": "#!/bin/sh\necho run >> " + count + "\nexit 0\n",
	})

	if out, err := captureStdout(t, func() error {
		return cliCommand([]string{"modules"}, cfg)
	}); err != nil {
		t.Fatalf("modules: %v\n%s", err, out)
	}
	if got := countRuns(t, count); got != 1 {
		t.Errorf("homebase modules ran the enable check %d times, want 1", got)
	}

	// apply: two dialect profiles, so two checks. Fresh repo and config, so the
	// numbers above cannot be flattered by a profile the earlier command left behind.
	cfg2, repo2 := newMultiShellConfig(t, "zsh", "bash")
	count2 := filepath.Join(t.TempDir(), "enabled-runs")
	for _, name := range []string{"zsh", "bash"} {
		writeDialectWithEnableCheck(t, repo2, name)
	}
	writeTestModule(t, repo2, "m", map[string]string{
		"_env.sh":     "",
		"_apply.toml": "enabled_script = \"_enabled.sh\"\n",
		"_enabled.sh": "#!/bin/sh\necho run >> " + count2 + "\nexit 0\n",
	})

	out, err := captureStdout(t, func() error {
		return cliCommand([]string{"apply", "--dry-run"}, cfg2)
	})
	if err != nil {
		t.Fatalf("apply --dry-run: %v\n%s", err, out)
	}
	if got := countRuns(t, count2); got != 2 {
		t.Errorf("one apply ran the enable check %d times, want 2 (one per dialect): output:\n%s", got, out)
	}
}

// TestSelectShellReusesProfilePerDialect: re-selecting a shell must not re-scan the
// repo, and two dialects must still get distinct profiles. Re-selecting used to throw
// the profile away and re-run discovery -- re-globbing every module, re-parsing every
// _apply.toml and re-forking every enable check.
func TestSelectShellReusesProfilePerDialect(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	writeTestModule(t, repo, "m", map[string]string{"_env.sh": ""})

	if err := cfg.SelectShell("zsh"); err != nil {
		t.Fatal(err)
	}
	zsh := cfg.Profile
	if zsh == nil {
		t.Fatal("SelectShell(zsh) loaded no profile")
	}

	if err := cfg.SelectShell("bash"); err != nil {
		t.Fatal(err)
	}
	bash := cfg.Profile
	if bash == nil {
		t.Fatal("SelectShell(bash) loaded no profile")
	}
	if bash == zsh {
		t.Fatal("the two dialects share one Profile object: editing one would edit the other")
	}

	if err := cfg.SelectShell("zsh"); err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != zsh {
		t.Error("re-selecting zsh rebuilt the profile instead of reusing the cached one")
	}

	// The cache is per shell template dir, not per shell name: a run pointing
	// --templates-dir somewhere else must discover again, not replay the old scan.
	other := filepath.Join(repo, "othertpl", "zsh")
	writeFile(t, filepath.Join(other, "shell.toml"),
		"load_profile = \"load.zsh.j2\"\napply_profile = \"apply_profile.sh.j2\"\nprefix = \"_\"\n[module_templates]\napply = \"apply.sh=module/apply.sh\"\nenv = \"env.sh=module/env.sh\"\n")
	writeTestModule(t, repo, "newmod", map[string]string{"_env.sh": ""})
	cfg.SetTemplatesDir("othertpl")
	if err := cfg.SelectShell("zsh"); err != nil {
		t.Fatal(err)
	}
	if cfg.Profile == zsh {
		t.Error("SelectShell kept the old profile after --templates-dir changed the template dir")
	}
	if cfg.Profile.GetModule("newmod") == nil {
		t.Error("the profile built for the new template dir does not see a module that exists")
	}
}
