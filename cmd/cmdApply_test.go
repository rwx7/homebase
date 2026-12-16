package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/rwx7/homebase/pkg/config"
)

// metaRow is a row of the render data writeDotshellScript drops into
// <generated_dir>/homebase_meta.json — the same file the templates x_parse, so
// asserting it is asserting the loader's real input. The tags here are the
// payload's tags: the wire key is spelled by the tag, never by the Go field.
type metaRow struct {
	Name           string `json:"name"`
	Script         string `json:"script"`
	Enabled        bool   `json:"enabled"`
	DisabledReason string `json:"disabled_reason"`
	ExplicitApply  bool   `json:"explicit_apply"`
	// Shells is the module's own list as authored, normalized so an untagged
	// module says ["ALL"]: what a module wants, not what this script serves.
	Shells []string `json:"shells"`
	// Priority is the load slot that ordered this row: the file's entry in its
	// module's _apply.toml [priority] table, or the configured
	// default_file_priority when that table has no entry for the file.
	Priority int `json:"priority"`
}

type applyMeta struct {
	// Shells is the shells this script is written for: one name in a loader,
	// every shell the run builds in the module apply pass.
	Shells []string `json:"shells"`
	// EnvModules is the apply pass's env rows. The template turns them into the
	// list of files it concatenates, so it has to see each row's shells.
	EnvModules   []metaRow `json:"env_modules"`
	ModuleGroups []struct {
		Description string    `json:"description"`
		Modules     []metaRow `json:"modules"`
	} `json:"module_groups"`
}

// newApplyTestConfig builds a repo plus the profile templates apply and the
// loader render, with the four role bases homebase discovers.
func newApplyTestConfig(t *testing.T) (*config.Configuration, string) {
	t.Helper()

	return newApplyTestConfigIn(t, t.TempDir())
}

// newApplyTestConfigIn is newApplyTestConfig with a caller-chosen repo dir, for
// the cases where the path itself is the point (a directory holding a space).
func newApplyTestConfigIn(t *testing.T, repo string) (*config.Configuration, string) {
	t.Helper()

	// HB_TEST_REPO names a repo built by another test (a child process of this
	// test binary), so both sides describe the same module dirs.
	if fromEnv := os.Getenv("HB_TEST_REPO"); fromEnv != "" {
		repo = fromEnv
	}

	shellDir := filepath.Join(repo, "shell_templates", "zsh")
	if err := os.MkdirAll(filepath.Join(shellDir, "module"), 0o755); err != nil {
		t.Fatal(err)
	}
	shellTOML := `load_profile = "load.zsh.j2"
apply_profile = "apply_profile.sh.j2"
apply_file_format = "/usr/bin/env bash %s"
prefix = "_"
[module_templates]
apply = "apply.sh=module/apply.sh.j2"
env = "env.sh=module/env.sh"
config = "config.sh=module/config.sh"
completion = "completion.sh=module/completion.sh"
enabled_script = "enabled.sh=module/enabled.sh"
`
	writeFile(t, filepath.Join(shellDir, "shell.toml"), shellTOML)
	writeFile(t, filepath.Join(shellDir, "load.zsh.j2"), "#!zsh\n# loader for {{ meta.HomebaseVar }}\n")
	writeFile(t, filepath.Join(shellDir, "apply_profile.sh.j2"), "#!/usr/bin/env bash\n# apply profile\n")
	writeFile(t, filepath.Join(shellDir, "module/apply.sh.j2"), "#!/usr/bin/env bash\nhomebase apply --toml .\n")
	writeFile(t, filepath.Join(shellDir, "module/env.sh"), "# env\n")
	writeFile(t, filepath.Join(shellDir, "module/config.sh"), "# config\n")
	writeFile(t, filepath.Join(shellDir, "module/completion.sh"), "# completion\n")
	writeFile(t, filepath.Join(shellDir, "module/enabled.sh"), "exit 0\n")

	// homebase.toml is read for real so the render payload carries the
	// configured default slot, not a hand-built struct's zero value.
	writeFile(t, filepath.Join(repo, "homebase.toml"), "")
	homebase, err := config.NewHomebaseTOML(repo)
	if err != nil {
		t.Fatal(err)
	}
	homebase.TemplateRenderers = map[string]string{".j2": "cp {{SOURCE}} {{TARGET}}"}

	shell, err := config.NewShellTOML(repo, filepath.Join("shell_templates", "zsh"))
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.Configuration{
		RepoDir:      repo,
		ShellTOML:    shell,
		HomebaseTOML: homebase,
	}
	return cfg, repo
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTestModule creates a module dir holding the given files.
func writeTestModule(t *testing.T, repo, name string, files map[string]string) {
	t.Helper()

	dir := filepath.Join(repo, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// runApplyMeta runs one of the two profile builders over cfg and reads back the
// meta file it rendered. `sub` is the directory under generated_dir the build
// wrote into: the shell dir for a loader, "" for the apply profile.
func runApplyMeta(t *testing.T, cfg *config.Configuration, sub string, build func(*applyCmd) (string, error), args ...string) applyMeta {
	t.Helper()

	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}

	ac := &applyCmd{config: cfg}
	ac.flags.explicitModules = args

	if _, err := build(ac); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(filepath.Join(cfg.RepoDir, cfg.GeneratedDir(), sub, metaFileName))
	if err != nil {
		t.Fatal(err)
	}

	var meta applyMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

// rows renders a group as "<module>/<script>" for readable want lists.
func rows(got []metaRow) string {
	out := make([]string, 0, len(got))
	for _, m := range got {
		out = append(out, m.Name+"/"+m.Script)
	}
	return strings.Join(out, ",")
}

func TestLoaderOrderComesFromPriorityNotFileName(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)

	writeTestModule(t, repo, "a", map[string]string{
		"_env.sh":     "",
		"_env-100.sh": "",
		"_apply.toml": "[priority]\n\"_env.sh\" = 200\n\"_env-100.sh\" = 10\n",
	})
	writeTestModule(t, repo, "b", map[string]string{"_env.sh": ""})

	meta := runApplyMeta(t, cfg, "zsh", func(ac *applyCmd) (string, error) {
		return ac.buildShellLoader("")
	})

	// The -100 in a's file name must not carry the sort: under the old
	// glob-by-name it would have come before b's bare _env.sh (100 < 99).
	want := "a/_env-100.sh,b/_env.sh,a/_env.sh"
	if got := rows(meta.ModuleGroups[0].Modules); got != want {
		t.Errorf("loader env group = %s, want %s", got, want)
	}
	// The loader carries no env path list of its own: one env file is written by
	// the apply pass and sourced by every loader, so that pass is the only place
	// the list is built. The order above is what the apply pass reproduces.
	if len(meta.EnvModules) != 0 {
		t.Errorf("loader meta EnvModules = %q, want none: a loader does not build the env file", rows(meta.EnvModules))
	}
}

// TestMetaApplyRowsCarryTheirSlot pins the number that decided each row's
// position: the [priority] slot, the configured default for a file with no
// entry, and the slot of a module the generated script never mentions.
func TestMetaApplyRowsCarryTheirSlot(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	writeFile(t, filepath.Join(repo, "homebase.toml"), "default_file_priority = 7\n")
	homebase, err := config.NewHomebaseTOML(repo)
	if err != nil {
		t.Fatal(err)
	}
	homebase.TemplateRenderers = map[string]string{".j2": "cp {{SOURCE}} {{TARGET}}"}
	cfg.HomebaseTOML = homebase

	writeTestModule(t, repo, "early", map[string]string{
		"_apply.sh":   "",
		"_env.sh":     "",
		"_apply.toml": "[priority]\n\"_apply.sh\" = 5\n\"_env.sh\" = 3\n",
	})
	writeTestModule(t, repo, "unlisted", map[string]string{"_apply.sh": "", "_env.sh": ""})
	writeTestModule(t, repo, "off", map[string]string{
		"_apply.sh":   "",
		"_apply.toml": "enabled = false\n[priority]\n\"_apply.sh\" = 11\n",
	})

	meta := runApplyMeta(t, cfg, "", func(ac *applyCmd) (string, error) {
		return ac.buildModulesApplyer(applyGroupCase(cfg))
	})

	var got []string
	for _, row := range meta.ModuleGroups[0].Modules {
		got = append(got, fmt.Sprintf("%s/%s=%d", row.Name, row.Script, row.Priority))
	}
	// 5 < 7 < 11: the order is the slots, and `unlisted` says 7 rather than 0
	// because that is the slot its file actually loaded at.
	want := "early/_apply.sh=5,unlisted/_apply.sh=7,off/_apply.sh=11"
	if strings.Join(got, ",") != want {
		t.Errorf("apply rows = %s, want %s", strings.Join(got, ","), want)
	}

	got = nil
	for _, row := range meta.EnvModules {
		got = append(got, fmt.Sprintf("%s/%s=%d", row.Name, row.Script, row.Priority))
	}
	if strings.Join(got, ",") != "early/_env.sh=3,unlisted/_env.sh=7" {
		t.Errorf("env rows = %s, want early/_env.sh=3,unlisted/_env.sh=7", strings.Join(got, ","))
	}
}

// TestMetaLoaderRowsCarryTheirSlot: a module can put several files in one load
// role, each at its own slot, so the number belongs on the row and not on the
// module.
func TestMetaLoaderRowsCarryTheirSlot(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	writeTestModule(t, repo, "a", map[string]string{
		"_config.sh":    "",
		"_config-10.sh": "",
		"_apply.toml":   "[priority]\n\"_config.sh\" = 40\n\"_config-10.sh\" = 8\n",
	})

	meta := runApplyMeta(t, cfg, "zsh", func(ac *applyCmd) (string, error) {
		return ac.buildShellLoader("")
	})

	var got []string
	for _, group := range meta.ModuleGroups {
		for _, row := range group.Modules {
			got = append(got, fmt.Sprintf("%s/%s=%d", row.Name, row.Script, row.Priority))
		}
	}
	if strings.Join(got, ",") != "a/_config-10.sh=8,a/_config.sh=40" {
		t.Errorf("loader rows = %s, want a/_config-10.sh=8,a/_config.sh=40", strings.Join(got, ","))
	}
}

func TestApplyerAppliesTomlOnlyWhenNoScript(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)

	writeTestModule(t, repo, "mod1", map[string]string{"_apply.sh": "", "_apply.toml": ""})
	writeTestModule(t, repo, "mod2", map[string]string{"_apply.toml": ""})
	writeTestModule(t, repo, "mod3", map[string]string{"_apply.sh": "", "_apply.toml": "explicit_apply = true\n"})

	meta := runApplyMeta(t, cfg, "", func(ac *applyCmd) (string, error) {
		return ac.buildModulesApplyer(applyGroupCase(cfg))
	})

	// A toml alongside a script never becomes its own row: the script calls
	// `homebase apply --toml .` instead.
	group := meta.ModuleGroups[0]
	if got := rows(group.Modules); got != "mod1/_apply.sh,mod2/_apply.toml,mod3/_apply.sh" {
		t.Errorf("apply rows = %s, want mod1/_apply.sh,mod2/_apply.toml,mod3/_apply.sh", got)
	}
	if !group.Modules[2].ExplicitApply {
		t.Error("mod3 ExplicitApply = false, want true")
	}
}

func TestExplicitNamingBeatsExplicitApply(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)

	writeTestModule(t, repo, "mod3", map[string]string{"_apply.sh": "", "_apply.toml": "explicit_apply = true\n"})

	meta := runApplyMeta(t, cfg, "", func(ac *applyCmd) (string, error) {
		return ac.buildModulesApplyer(applyGroupCase(cfg))
	}, "mod3")

	// Naming a module is the user asking for it, which is what ExplicitApply is
	// supposed to mean. A row that says otherwise makes every apply look
	// user-driven.
	if got := meta.ModuleGroups[0].Modules[0].ExplicitApply; got {
		t.Error("ExplicitApply = true for a named module, want false")
	}
}

func TestApplyerReportsADisabledModuleInsteadOfDroppingIt(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)

	// A disabled module stays a row: the apply profile emits a comment line for
	// it, and silently dropping it would hide why.
	writeTestModule(t, repo, "old", map[string]string{"_apply.sh": "", "_apply.toml": "enabled = false\n"})

	meta := runApplyMeta(t, cfg, "", func(ac *applyCmd) (string, error) {
		return ac.buildModulesApplyer(applyGroupCase(cfg))
	})

	modules := meta.ModuleGroups[0].Modules
	if len(modules) != 1 {
		t.Fatalf("apply rows = %s, want one disabled row", rows(modules))
	}
	if modules[0].Enabled {
		t.Error("Enabled = true for an ignored module, want false")
	}
	if modules[0].DisabledReason == "" {
		t.Error("DisabledReason is empty, want the reason a disabled module ran into")
	}
}

// runApplyMetaMap reads the meta file as a document, because a payload that
// dropped a key must not be confused with a struct field that never existed.
func runApplyMetaMap(t *testing.T, cfg *config.Configuration, sub string, build func(*applyCmd) (string, error)) map[string]any {
	t.Helper()

	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}
	ac := &applyCmd{config: cfg}
	if _, err := build(ac); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(filepath.Join(cfg.RepoDir, cfg.GeneratedDir(), sub, metaFileName))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestMetaCarriesDefaultPriorityAndNoStrictFlag(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)

	// The repo says where its unprioritized module files load; the templates
	// interpolate it instead of stating a number that can drift.
	writeFile(t, filepath.Join(repo, "homebase.toml"), "default_file_priority = 7\n")
	homebase, err := config.NewHomebaseTOML(repo)
	if err != nil {
		t.Fatal(err)
	}
	homebase.TemplateRenderers = map[string]string{".j2": "cp {{SOURCE}} {{TARGET}}"}
	cfg.HomebaseTOML = homebase

	writeTestModule(t, repo, "a", map[string]string{"_env.sh": ""})

	got := runApplyMetaMap(t, cfg, "zsh", func(ac *applyCmd) (string, error) {
		return ac.buildShellLoader("")
	})

	if slot, _ := got["default_file_priority"].(float64); slot != 7 {
		t.Errorf("default_file_priority = %v, want 7", got["default_file_priority"])
	}
	if _, ok := got["IsStrict"]; ok {
		t.Error("IsStrict is in the payload; the flag is deleted, not renamed")
	}
}

func TestLoaderLandsInShellDirAndApplyerStaysFlat(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	writeTestModule(t, repo, "a", map[string]string{"_env.sh": ""})
	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}
	ac := &applyCmd{config: cfg}

	if _, err := ac.buildShellLoader("bash"); err != nil {
		t.Fatal(err)
	}
	loader := filepath.Join(repo, ".generated", "bash", "load_linux.zsh")
	if _, err := os.Stat(loader); err != nil {
		t.Errorf("loader: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".generated", "bash", metaFileName)); err != nil {
		t.Errorf("per-shell meta: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".generated", "load_linux.zsh")); err == nil {
		t.Error("loader still written flat in the generated dir")
	}

	if _, err := ac.buildModulesApplyer(applyGroupCase(cfg)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".generated", "apply_profile_linux.sh")); err != nil {
		t.Errorf("apply profile must stay flat: %v", err)
	}
}

// newMultiShellConfig reuses the single-shell fixture and adds .homebase/<name>
// template dirs for each name, discovering the same modules through both.
func newMultiShellConfig(t *testing.T, names ...string) (*config.Configuration, string) {
	t.Helper()
	cfg, repo := newApplyTestConfig(t)
	cfg.RunShell = ""
	for _, name := range names {
		dir := filepath.Join(repo, ".homebase", name)
		if err := os.MkdirAll(filepath.Join(dir, "module"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, "shell.toml"),
			"load_profile = \"load.zsh.j2\"\napply_profile = \"apply_profile.sh.j2\"\nprefix = \"_\"\n[module_templates]\napply = \"apply.sh=module/apply.sh\"\nenv = \"env.sh=module/env.sh\"\n")
		writeFile(t, filepath.Join(dir, "load.zsh.j2"), "#! loader for "+name+"\n")
		writeFile(t, filepath.Join(dir, "apply_profile.sh.j2"), "#! apply\n")
		writeFile(t, filepath.Join(dir, "module/apply.sh"), "#! apply\n")
		writeFile(t, filepath.Join(dir, "module/env.sh"), "# env\n")
	}
	cfg.SetTemplatesDir(".homebase")
	cfg.HomebaseTOML.Shells = names
	return cfg, repo
}

// readLoaderMeta reads one shell loader's metadata back from its own dir.
func readLoaderMeta(t *testing.T, repo, sub string) applyMeta {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, ".generated", sub, metaFileName))
	if err != nil {
		t.Fatal(err)
	}
	var meta applyMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

func TestApplyBuildsOneLoaderPerShell(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	writeTestModule(t, repo, "a", map[string]string{"_env.sh": ""})

	ac := &applyCmd{config: cfg}
	written, err := ac.buildShellLoaders()
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 2 {
		t.Fatalf("loaders written = %v, want 2", written)
	}
	for _, want := range []string{
		filepath.Join(repo, ".generated", "zsh", "load_linux.zsh"),
		filepath.Join(repo, ".generated", "bash", "load_linux.zsh"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Errorf("missing loader: %v", err)
		}
	}

	// each loader was rendered from its own shell dir: the fixture's loader
	// template names the shell it lives in
	zshBody, _ := os.ReadFile(filepath.Join(repo, ".generated", "zsh", "load_linux.zsh"))
	bashBody, _ := os.ReadFile(filepath.Join(repo, ".generated", "bash", "load_linux.zsh"))
	if !strings.Contains(string(zshBody), "loader for zsh") ||
		!strings.Contains(string(bashBody), "loader for bash") {
		t.Errorf("loaders were not rendered per shell: %q / %q", zshBody, bashBody)
	}

	// the apply pass that follows lands on the first shell of the run's list,
	// which is the dialect that writes it: zsh here, because shells = [zsh, bash]
	// and nothing else names a shell. $SHELL names nothing at all.
	if cfg.ShellTOML.Dir() != filepath.Join(repo, ".homebase", "zsh") {
		t.Errorf("pass shell lost after the loop: %q, want the first shell of the list", cfg.ShellTOML.Dir())
	}
}

func TestApplyShellTemplateDirNamesItsOwnDialect(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	// a repo that names one template dir outright owns the dialect: there is no
	// shell name to select, so the dir's own shell.toml is what the pass loads
	dir := filepath.Join(repo, ".homebase", "bash")
	cfg.HomebaseTOML.ShellTemplatesDir = dir
	cfg.RunShell = ""

	ac := &applyCmd{config: cfg}
	if err := ac.config.SelectShell(ac.config.DialectShell()); err != nil {
		t.Fatal(err)
	}
	if got := cfg.ShellTOML.Dir(); got != dir {
		t.Errorf("pass loaded %q, want the template dir homebase.toml names", got)
	}

	// --shell outranks it: the flag names both the loaders to build and the dialect
	ac2 := &applyCmd{config: cfg}
	_ = ac2
	cfg.RunShell = "zsh"
	if err := cfg.SelectShell(cfg.DialectShell()); err != nil {
		t.Fatal(err)
	}
	if got := cfg.ShellTOML.Dir(); got != filepath.Join(repo, ".homebase", "zsh") {
		t.Errorf("pass with --shell zsh loaded %q, want the zsh dir", got)
	}
}

func TestRunShellNarrowsToASingleLoader(t *testing.T) {
	cfg, _ := newMultiShellConfig(t, "zsh", "bash")
	cfg.RunShell = "bash"
	writeTestModule(t, cfg.RepoDir, "a", map[string]string{"_env.sh": ""})

	ac := &applyCmd{config: cfg}
	written, err := ac.buildShellLoaders()
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 1 || filepath.Base(filepath.Dir(written[0])) != "bash" {
		t.Errorf("--shell bash wrote %v, want only the bash loader", written)
	}
}

func TestIgnoreFlagCarriesToEveryLoader(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	writeTestModule(t, repo, "gone", map[string]string{"_env.sh": ""})
	writeTestModule(t, repo, "keep", map[string]string{"_env.sh": ""})

	ac := &applyCmd{config: cfg}
	ac.flags.ignoreModules = []string{"gone"}
	// what the apply run itself does with the flag: the list belongs to the run,
	// not to whichever profile happens to be loaded
	cfg.SetIgnoredModules(ac.flags.ignoreModules)
	if _, err := ac.buildShellLoaders(); err != nil {
		t.Fatal(err)
	}

	// Each shell gets its own profile, so an explicit --ignore would get lost if
	// it only reached the one that was loaded when the flag was read.
	for _, sub := range []string{"zsh", "bash"} {
		meta := readLoaderMeta(t, repo, sub)
		for _, g := range meta.ModuleGroups {
			for _, m := range g.Modules {
				if m.Name == "gone" && m.Enabled {
					t.Errorf("%s loader still enables an ignored module", sub)
				}
			}
		}
	}
}

// TestShellFlagAllNarrowsNothing pins --shell ALL at the cli seam: ALL is an
// instruction not to narrow, not a shell name to load templates for, and a repo
// that never named a shell still gets its one loader.
func TestShellFlagAllNarrowsNothing(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)

	for _, spelling := range []string{"ALL", "all"} {
		if _, err := captureStdout(t, func() error {
			return cliCommand([]string{"modules", "--shell", spelling}, cfg)
		}); err != nil {
			t.Fatalf("--shell %s: %v", spelling, err)
		}

		if cfg.RunShell != "" {
			t.Errorf("--shell %s: RunShell = %q, want \"\": ALL names no shell", spelling, cfg.RunShell)
		}
		// --shell ALL says "do not narrow", so the run keeps every shell homebase has
		// templates for rather than picking one of them out.
		if got := cfg.SelectedShells(); !slices.Contains(got, "zsh") || !slices.Contains(got, "bash") {
			t.Errorf("--shell %s: SelectedShells = %q, want every known shell", spelling, got)
		}
	}
}

// TestShellFlagRejectsGlobStar pins the refusal at the cli seam. A * that reaches
// homebase at all survived the caller's shell, so it came from a quote or a
// config file, and guessing which shell it stood for would apply the wrong scope
// to someone's dotfiles.
func TestShellFlagRejectsGlobStar(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)

	_, err := captureStdout(t, func() error {
		return cliCommand([]string{"modules", "--shell", "*"}, cfg)
	})
	if err == nil {
		t.Fatal("--shell *: want an error, got nil")
	}
	if !strings.Contains(err.Error(), config.AllShells) {
		t.Errorf("error %q does not name %s as the spelling that works", err, config.AllShells)
	}
}

// stringList reads one meta list the way a template sees it: JSON values, so a
// []string arrives as []any of strings.
func stringList(t *testing.T, v any) []string {
	t.Helper()

	list, ok := v.([]any)
	if !ok {
		return nil
	}
	var got []string
	for _, item := range list {
		name, ok := item.(string)
		if !ok {
			t.Fatalf("meta list holds %T, want strings", item)
		}
		got = append(got, name)
	}
	return got
}

// TestLoaderMetaNamesTheShellItServes: the rows say which shells a module wants,
// and only the script's own shell turns that into "include it here". A loader is
// written for one shell, so that is the one name its meta carries.
func TestLoaderMetaNamesTheShellItServes(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	cfg.RunShell = "zsh"
	writeTestModule(t, repo, "allmod", map[string]string{"_env.sh": ""})

	meta := runApplyMetaMap(t, cfg, "zsh", func(ac *applyCmd) (string, error) {
		return ac.buildShellLoader("zsh")
	})

	if got := stringList(t, meta["shells"]); !slices.Equal(got, []string{"zsh"}) {
		t.Errorf("loader meta Shells = %q, want [zsh]", got)
	}

	rows := metaRowsByName(t, meta)
	if got := rows["allmod"]; !slices.Equal(got, []string{config.AllShells}) {
		t.Errorf("untagged module's row Shells = %q, want [%s]: the row carries the authored list, so the template tests it and no Go decision stands between", got, config.AllShells)
	}

	// The one unnamed loader build is `apply --toml`: one module's script, no
	// loader name of its own. An empty name there would be a shell no template can
	// match, so it reports what the run stands for instead. The unnamed loader
	// writes into the directory of the shell it loaded (LoaderSubdir's fallback),
	// which is what keeps it from landing on the flat meta the apply pass owns.
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	unnamed := runApplyMetaMap(t, cfg, cfg.LoaderSubdir(""), func(ac *applyCmd) (string, error) {
		return ac.buildShellLoader("")
	})
	if got, want := stringList(t, unnamed["shells"]), cfg.SelectedShells(); !slices.Equal(got, want) {
		t.Errorf("unnamed loader meta Shells = %q, want the run's shells %q, never an empty name", got, want)
	}
}

// TestApplyerMetaNamesEveryShellItRepresents: the module apply pass is one script
// standing for every shell the run builds, so its meta has to name all of them,
// and each row still says which shells that module asked for.
func TestApplyerMetaNamesEveryShellItRepresents(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	// both modules need an apply row to show up in the apply pass's meta: a
	// module with only an _env.sh has nothing for that pass to run
	writeTestModule(t, repo, "allmod", map[string]string{"_env.sh": "", "_apply.sh": "#!/usr/bin/env sh\n"})
	writeTestModule(t, repo, "basher", map[string]string{
		"_env.sh":     "",
		"_apply.sh":   "#!/usr/bin/env sh\n",
		"_apply.toml": "shells = [\"bash\"]\n",
	})

	meta := runApplyMetaMap(t, cfg, "", func(ac *applyCmd) (string, error) {
		return ac.buildModulesApplyer(applyGroupCase(cfg))
	})

	if got, want := stringList(t, meta["shells"]), cfg.SelectedShells(); !slices.Equal(got, want) {
		t.Errorf("apply meta Shells = %q, want the run's shells %q", got, want)
	}

	rows := metaRowsByName(t, meta)
	if got := rows["allmod"]; !slices.Equal(got, []string{config.AllShells}) {
		t.Errorf("allmod row Shells = %q, want [%s]", got, config.AllShells)
	}
	if got := rows["basher"]; !slices.Equal(got, []string{"bash"}) {
		t.Errorf("basher row Shells = %q, want [bash]: the module keeps its own list whatever the script stands for", got)
	}
}

// metaRowsByName flattens the groups of a meta document, because a test that
// asserts one module's row should not have to know which group it landed in.
func metaRowsByName(t *testing.T, meta map[string]any) map[string][]string {
	t.Helper()

	rows := map[string][]string{}
	for _, group := range applyMetaFromMap(t, meta).ModuleGroups {
		for _, row := range group.Modules {
			rows[row.Name] = row.Shells
		}
	}
	return rows
}

// applyMetaFromMap re-reads a meta document the typed way, so the row checks
// above and below read the same bytes the template will.
func applyMetaFromMap(t *testing.T, meta map[string]any) applyMeta {
	t.Helper()

	b, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	var got applyMeta
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// TestApplyWarnsAboutShellsHomebaseCannotServe: a module declaring fish on a homebase
// with bash and zsh templates is excluded from every run forever. Silent exclusion is
// the trap, so the run that does the excluding says it. The modules command reports the
// same fact structurally, as a row's shells and excluded keys, which is why this is the
// one place a line goes to stdout.
func TestApplyWarnsAboutShellsHomebaseCannotServe(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	writeTestModule(t, repo, "fishy", map[string]string{
		"_env.sh":     "",
		"_apply.toml": "shells = [\"fish\"]\n",
	})

	out, err := captureStdout(t, func() error {
		return cliCommand([]string{"apply", "--dry-run"}, cfg)
	})
	if err != nil {
		t.Fatalf("apply --dry-run: %v\n%s", err, out)
	}

	if !strings.Contains(out, "fish") {
		t.Errorf("apply output never mentions the shell it cannot serve, got:\n%s", out)
	}
	if !strings.Contains(out, "fishy") {
		t.Errorf("the warning does not name the module, got:\n%s", out)
	}
}

// warnLines returns the WARN lines of captured output, so a test can say how
// many times a run warned and about what without matching a whole script.
func warnLines(out string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "WARN") {
			lines = append(lines, line)
		}
	}
	return lines
}

// TestApplyWarnsAboutModulesNoBuiltShellServes: homebase can build a fish
// loader, this run does not, so the fish-tagged module lands in no output at all.
// A module that vanishes from a person's config with nothing said is the failure
// the deleted exclusion reason used to cover.
func TestApplyWarnsAboutModulesNoBuiltShellServes(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "bash", "fish")
	// homebase has the templates; the run chose not to build them
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	writeTestModule(t, repo, "fishy", map[string]string{
		"_env.sh":     "",
		"_apply.toml": "shells = [\"fish\"]\n",
	})

	out, err := captureStdout(t, func() error {
		return cliCommand([]string{"apply", "--dry-run"}, cfg)
	})
	if err != nil {
		t.Fatalf("apply --dry-run: %v\n%s", err, out)
	}

	warns := warnLines(out)
	if len(warns) != 1 {
		t.Fatalf("warnings = %q, want exactly one about the module no built shell serves", warns)
	}
	for _, want := range []string{"fishy", "fish"} {
		if !strings.Contains(warns[0], want) {
			t.Errorf("warning %q does not name %s, got:\n%s", warns[0], want, out)
		}
	}
}

// TestShellNamesMatchExactly: shells = ["Zsh"] is a shell name homebase has no
// templates for, not a casing of zsh, so it belongs to no built shell and takes
// the same warning. A shell name that silently matched case-insensitively would
// put a module in a loader nobody asked for.
func TestShellNamesMatchExactly(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	writeTestModule(t, repo, "capsmod", map[string]string{
		"_env.sh":     "",
		"_apply.toml": "shells = [\"Zsh\"]\n",
	})

	out, err := captureStdout(t, func() error {
		return cliCommand([]string{"apply", "--dry-run"}, cfg)
	})
	if err != nil {
		t.Fatalf("apply --dry-run: %v\n%s", err, out)
	}

	var named []string
	for _, line := range warnLines(out) {
		if strings.Contains(line, "capsmod") && strings.Contains(line, "Zsh") {
			named = append(named, line)
		}
	}
	if len(named) != 1 {
		t.Fatalf("warnings = %q, want one naming capsmod and Zsh", warnLines(out))
	}
	if strings.Contains(out, "$apply_func \"capsmod") {
		t.Errorf("\"Zsh\" matched the zsh run, so the module was applied:\n%s", out)
	}
}

// applyGroupCase is the one-group shape: the run's own shells, the dialect the
// config already holds, and today's flat landing directory. Grouping is what puts
// more than one of these on a run.
func applyGroupCase(cfg *config.Configuration) applyGroup {
	return applyGroup{Shell: cfg.DialectShell(), Shells: cfg.SelectedShells()}
}

// TestApplyGroupsDedupByApplyOutputName: zsh and bash both produce `_apply.sh`, so
// one apply pass runs them, and that pass speaks for both shells. Deduping by the
// apply body rather than the load dialect is what keeps a bash-tagged module from
// being applied twice by two bash-compatible passes.
func TestApplyGroupsDedupByApplyOutputName(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "bash")
	writeTestModule(t, repo, "a", map[string]string{"_apply.sh": "#!/usr/bin/env sh\n"})

	groups, err := (&applyCmd{config: cfg}).applyGroups()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %+v, want one pass for one apply output name", groups)
	}
	g := groups[0]
	if g.Output != "_apply.sh" {
		t.Errorf("group Output = %q, want _apply.sh: the key is the apply output name", g.Output)
	}
	if g.Shell != "zsh" {
		t.Errorf("group Shell = %q, want zsh: the first listed shell represents the pass", g.Shell)
	}
	if !slices.Equal(g.Shells, []string{"zsh", "bash"}) {
		t.Errorf("group Shells = %q, want [zsh bash] in run order", g.Shells)
	}
}

// TestApplyGroupsSplitOnDifferentOutputNames: a second shell whose apply slot
// writes a different file name cannot share the first pass, because the pass is
// chosen by which body runs. Two groups then means two generated profiles, in
// list order, and the second cannot land on the first one's name.
func TestApplyGroupsSplitOnDifferentOutputNames(t *testing.T) {
	cfg, repo := newMultiShellConfig(t, "zsh", "fish")
	writeFile(t, filepath.Join(repo, ".homebase", "fish", "shell.toml"),
		"load_profile = \"load.zsh.j2\"\napply_profile = \"apply_profile.sh.j2\"\nprefix = \"_\"\n[module_templates]\napply = \"apply.fish=module/apply.sh\"\nenv = \"env.sh=module/env.sh\"\n")
	writeTestModule(t, repo, "a", map[string]string{"_apply.sh": "#!/usr/bin/env sh\n"})

	ac := &applyCmd{config: cfg}
	groups, err := ac.applyGroups()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 {
		t.Fatalf("groups = %+v, want one per apply output name", groups)
	}
	if got, want := groups[0].Output, "_apply.sh"; got != want {
		t.Errorf("first group Output = %q, want %q", got, want)
	}
	if got, want := groups[1].Output, "_apply.fish"; got != want {
		t.Errorf("second group Output = %q, want %q", got, want)
	}
	if got, want := groups[1].Shell, "fish"; got != want {
		t.Errorf("second group Shell = %q, want %q", got, want)
	}

	// Two passes are two generated profiles: the first keeps the flat path every
	// existing repo has, the second goes under its own shell's directory.
	out, err := captureStdout(t, func() error {
		return cliCommand([]string{"apply", "--dry-run"}, cfg)
	})
	if err != nil {
		t.Fatalf("apply --dry-run: %v\n%s", err, out)
	}
	flat := filepath.Join(repo, ".generated", "apply_profile_linux.sh")
	nested := filepath.Join(repo, ".generated", "fish", "apply_profile_linux.sh")
	first, second := strings.Index(out, flat), strings.Index(out, nested)
	if first < 0 || second < 0 {
		t.Fatalf("profiles written are not the two expected (flat %v, nested %v):\n%s", first >= 0, second >= 0, out)
	}
	if first > second {
		t.Errorf("passes ran out of list order: %s before %s", flat, nested)
	}
}

// TestMetaKeysAreSnakeCase: the meta file's keys are the wire contract, spelled
// in code by tags rather than by Go field names. An untagged field keeps
// silently writing a PascalCase key while the templates ask for the snake_case
// one, and a missing key reads as nil, which is falsy in the branch that decides
// whether a module runs.
func TestMetaKeysAreSnakeCase(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	writeTestModule(t, repo, "allmod", map[string]string{"_env.sh": "# env\n", "_apply.sh": "#!/usr/bin/env sh\n"})

	meta := runApplyMetaMap(t, cfg, "", func(ac *applyCmd) (string, error) {
		return ac.buildModulesApplyer(applyGroupCase(cfg))
	})

	for _, k := range []string{"module_groups", "env_modules", "shells", "default_file_priority",
		"homebase_var", "repo_dir", "generated_dir"} {
		if _, ok := meta[k]; !ok {
			t.Fatalf("meta has no %q key; keys: %v", k, keysOf(meta))
		}
	}

	groups, ok := meta["module_groups"].([]any)
	if !ok || len(groups) == 0 {
		t.Fatalf("meta module_groups = %v, want one group with rows", meta["module_groups"])
	}
	rows, ok := groups[0].(map[string]any)["modules"].([]any)
	if !ok || len(rows) == 0 {
		t.Fatalf("module_groups[0].modules = %v, want rows", groups[0])
	}
	row := rows[0].(map[string]any)
	for _, k := range []string{"name", "script", "enabled", "disabled_reason", "explicit_apply", "shells", "priority"} {
		if _, ok := row[k]; !ok {
			t.Errorf("row has no %q key; keys: %v", k, keysOf(row))
		}
	}
}

// TestMetaNoPascalCaseKeys: one untagged field hides inside a row, where a
// template never asks for it and the payload just carries a key nobody reads.
// Every key at every level has to be lowercase.
func TestMetaNoPascalCaseKeys(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	writeTestModule(t, repo, "allmod", map[string]string{"_env.sh": "# env\n", "_apply.sh": "#!/usr/bin/env sh\n"})

	meta := runApplyMetaMap(t, cfg, "", func(ac *applyCmd) (string, error) {
		return ac.buildModulesApplyer(applyGroupCase(cfg))
	})

	bad := []string{}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch vv := v.(type) {
		case map[string]any:
			for k, sub := range vv {
				if k != "" && k[0] >= 'A' && k[0] <= 'Z' {
					bad = append(bad, path+"."+k)
				}
				walk(path+"."+k, sub)
			}
		case []any:
			for i, sub := range vv {
				walk(fmt.Sprintf("%s[%d]", path, i), sub)
			}
		}
	}
	walk("meta", meta)
	if len(bad) > 0 {
		t.Errorf("meta carries %d PascalCase keys: %v", len(bad), bad)
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestApplyMissingPointerErrors pins the fresh-install guard: `homebase apply`
// with no pointer file fails with a directable error instead of falling back to a
// default repo or dying deep in config. The pointer is the only thing that names
// the repo for apply, so its absence must be said plainly.
func TestApplyMissingPointerErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no pointer written
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", "")

	err := Run([]string{"apply"})
	if err == nil || !strings.Contains(err.Error(), "homebase use") {
		t.Errorf("apply with no pointer = %v; want the 'run `homebase use` first' error", err)
	}
}

// TestApplyPointerToMissingDirErrors is the deleted-dir case: the pointer exists
// but names a directory that is not there. apply must fail with a clear
// repo-missing error, not silently apply nothing against a repo that is gone.
func TestApplyPointerToMissingDirErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", "")

	if err := config.WritePointer(filepath.Join(home, "gone")); err != nil {
		t.Fatal(err)
	}

	err := Run([]string{"apply"})
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("apply over a pointer to a missing dir = %v; want a repo-missing error, not a silent apply", err)
	}
}
