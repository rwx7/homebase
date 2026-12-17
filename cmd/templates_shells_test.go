package cmd

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rwx7/homebase/internal/assets"
	"github.com/rwx7/homebase/pkg/config"
)

// Inclusion of a module in a generated script is a template decision now, so
// most of what is pinned here renders the *shipped* templates. A Go unit test
// over a payload Go built would prove the Go side only, and the Go side is what
// stopped deciding.
//
// renderShipped renders one shipped template over a hand-written meta file,
// which is the only way to hand a template rows Go would never have marked: the
// question here is what the template does with row.Shells, not what Go did with
// a scope.

// renderShipped copies one shipped template into a temp dir beside a
// homebase_meta.json and renders it the way homebase does, with
// HB_GENERATED_DIR pointing at that dir.
func renderShipped(t *testing.T, templatePath, meta string) string {
	t.Helper()

	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	dir := t.TempDir()
	src, err := assets.ReadEmbeddedOrAbsolute(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	tpl := filepath.Join(dir, filepath.Base(templatePath))
	if err := os.WriteFile(tpl, src, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, metaFileName), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "rendered")
	cmd := exec.Command("walrus", "render", "--trust-path", dir, out+"="+tpl)
	cmd.Env = append(os.Environ(), "HB_GENERATED_DIR="+dir)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("render %s: %v\n%s", templatePath, err, b)
	}

	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// renderPayload renders one shipped template over a payload written with the
// same structs homebase writes, so a test cannot drift from the payload's shape.
func renderPayload(t *testing.T, templatePath string, p TemplateParam) string {
	t.Helper()

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return renderShipped(t, templatePath, string(b))
}

// scopeRows is the one set of rows every shell-sensitivity test uses: a module
// that named no shell, one tagged bash and one tagged zsh. Enabled is true for
// all three, so the only thing setting them apart is their shells.
func scopeRows(script string) []*ModuleScript {
	return []*ModuleScript{
		{Name: "allmod", Script: script, Enabled: true, Shells: []string{config.AllShells}},
		{Name: "bashonly", Script: script, Enabled: true, Shells: []string{"bash"}},
		{Name: "zshonly", Script: script, Enabled: true, Shells: []string{"zsh"}},
	}
}

func scopeParam(shells []string, groups []*ModuleGroup) TemplateParam {
	return TemplateParam{
		ModuleGroups:        groups,
		Shells:              shells,
		DefaultFilePriority: 99,
		HomebaseVar:         "DOTFILES",
		RepoDir:             "/repo",
		GeneratedDir:        ".generated",
	}
}

// findLine returns the first line of body holding needle, so an assertion can
// talk about one comment line without matching a whole script.
func findLine(body, needle string) string {
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, needle) {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// TestApplyTemplateAppliesOnlyRowsItServes hands the shipped apply template a
// payload serving one shell, with no marking of any kind: the template has to
// read row.Shells and leave bashonly out, because nothing else in the payload
// says it does not belong.
func TestApplyTemplateAppliesOnlyRowsItServes(t *testing.T) {
	body := renderPayload(t, "@shell_templates/zsh/apply_profile.sh.j2",
		scopeParam([]string{"zsh"}, []*ModuleGroup{{
			Description: "module apply scripts discovered by 'homebase apply'",
			Modules:     scopeRows("+apply.sh"),
		}}))

	for _, want := range []string{"allmod", "zshonly"} {
		if !strings.Contains(body, "$apply_func \""+want+"/+apply.sh\"") {
			t.Errorf("a pass serving [zsh] does not apply %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "$apply_func \"bashonly") {
		t.Errorf("a pass serving [zsh] applied bashonly anyway:\n%s", body)
	}

	comment := findLine(body, "bashonly")
	if !strings.HasPrefix(comment, "#") {
		t.Errorf("bashonly is left out by %q, want a comment line", comment)
	}
	if !strings.Contains(comment, "bash") {
		t.Errorf("the line leaving bashonly out names no shells, got %q", comment)
	}
}

// TestLoaderTemplateLoadsOnlyRowsItServes: a loader is written for one shell, so
// the shipped zsh loader takes allmod and zshonly and comments bashonly out, and
// the bash loader is the mirror image.
func TestLoaderTemplateLoadsOnlyRowsItServes(t *testing.T) {
	for _, tc := range []struct{ dialect, taken, leftOut, leftOutShells string }{
		{"zsh", "zshonly", "bashonly", "bash"},
		{"bash", "bashonly", "zshonly", "zsh"},
	} {
		t.Run(tc.dialect, func(t *testing.T) {
			script := "+config." + tc.dialect
			body := renderPayload(t, "@shell_templates/"+tc.dialect+"/load_profile."+tc.dialect+".j2",
				scopeParam([]string{tc.dialect}, []*ModuleGroup{{
					Description: "configure",
					Modules:     scopeRows(script),
				}}))

			for _, want := range []string{"allmod", tc.taken} {
				if !strings.Contains(body, "\""+want+"/"+script+"\"") {
					t.Errorf("the %s loader leaves out %s:\n%s", tc.dialect, want, body)
				}
			}
			if strings.Contains(body, "\""+tc.leftOut+"/"+script+"\"") {
				t.Errorf("the %s loader sources %s:\n%s", tc.dialect, tc.leftOut, body)
			}

			comment := findLine(body, tc.leftOut)
			if !strings.HasPrefix(comment, "#") {
				t.Errorf("%s is left out by %q, want a comment line", tc.leftOut, comment)
			}
			if !strings.Contains(comment, tc.leftOutShells) {
				t.Errorf("the line leaving %s out does not name the shells it declares, got %q", tc.leftOut, comment)
			}
		})
	}
}

// TestTemplatesIncludeRowsWithoutShellsKey: a loader on disk outlives the change
// that added row.Shells, and a person's own template in a custom --templates-dir
// meets rows that never had the key. Such a row is a module nobody restricted, so
// it loads, exactly as it did before tagging existed. This renders the shipped
// template over raw JSON rather than the payload structs, because Go always
// fills the key in.
func TestTemplatesIncludeRowsWithoutShellsKey(t *testing.T) {
	for _, dialect := range []string{"zsh", "bash"} {
		t.Run(dialect, func(t *testing.T) {
			script := "+config." + dialect
			meta := `{"shells":["` + dialect + `"],"module_groups":[{"description":"configure",` +
				`"modules":[{"name":"untagged","script":"` + script + `","enabled":true}]}],` +
				`"default_file_priority":99,"prefix":"","homebase_var":"DOTFILES","repo_dir":"/repo","generated_dir":".generated"}`

			body := renderShipped(t,
				"@shell_templates/"+dialect+"/load_profile."+dialect+".j2", meta)

			if !strings.Contains(body, "\"untagged/"+script+"\"") {
				t.Errorf("a row with no Shells key was dropped from the %s loader:\n%s", dialect, body)
			}
			if comment := findLine(body, "untagged"); comment != "" && strings.HasPrefix(comment, "#") {
				t.Errorf("a row with no Shells key is treated as excluded: %q", comment)
			}
		})
	}
}

// --- through the builders, which is how a real run reaches those templates ---

// shippedTemplateConfig points a test config at one dialect's shipped templates
// and renders .j2 through the renderer this repo configures of its own accord.
func shippedTemplateConfig(t *testing.T, dialect string) (*config.Configuration, string) {
	t.Helper()

	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	cfg, repo := newApplyTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/"+dialect)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell
	cfg.HomebaseVar = "DOTFILES"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}",
	}
	return cfg, repo
}

// threeShellModules writes one module per shells case: no key, shells = ["bash"]
// and shells = ["zsh"]. Each carries an apply script, an env file and a config
// script of its dialect, so it has rows in the apply pass and in either loader.
func threeShellModules(t *testing.T, repo, dialect string) {
	t.Helper()

	for _, m := range []struct{ name, toml string }{
		{"allmod", ""},
		{"bashonly", "shells = [\"bash\"]\n"},
		{"zshonly", "shells = [\"zsh\"]\n"},
	} {
		files := map[string]string{
			"+apply.sh":          "#!/usr/bin/env bash\n",
			"+env.sh":            "# env\n",
			"+config." + dialect: "# config\n",
		}
		if m.toml != "" {
			files["+apply.toml"] = m.toml
		}
		writeTestModule(t, repo, m.name, files)
	}
}

// readScript reads back a generated file the builder returned.
func readScript(t *testing.T, path string) string {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// TestShippedApplyProfileEnvCatDoesNotReadStdin: with no surviving env row the
// cat that builds the env file gets no file arguments at all, and cat then reads
// the terminal the apply script inherited -- homebase apply hangs instead of
// finishing. The shipped template has to end the list with /dev/null.
func TestShippedApplyProfileEnvCatDoesNotReadStdin(t *testing.T) {
	param := scopeParam([]string{"zsh"}, []*ModuleGroup{{Description: "apply", Modules: scopeRows("+apply.sh")}})
	param.EnvModules = []*ModuleScript{}
	body := renderPayload(t, "@shell_templates/zsh/apply_profile.sh.j2", param)
	if !strings.Contains(body, "cat /dev/null >") {
		t.Errorf("apply profile builds the env file without the /dev/null sentinel:\n%s", body)
	}
}

// TestApplyProfileIncludesByShellsData: one apply pass stands for every shell the
// run builds, so a pass serving both shells applies all three modules and a pass
// serving only zsh leaves bashonly out, as a comment naming both sides.
func TestApplyProfileIncludesByShellsData(t *testing.T) {
	cfg, repo := shippedTemplateConfig(t, "zsh")
	threeShellModules(t, repo, "zsh")

	render := func() string {
		t.Helper()
		if err := cfg.SelectShell(""); err != nil {
			t.Fatal(err)
		}
		script, err := (&applyCmd{config: cfg}).buildModulesApplyer(applyGroupCase(cfg))
		if err != nil {
			t.Fatal(err)
		}
		return readScript(t, script)
	}

	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	both := render()
	for _, want := range []string{"allmod", "bashonly", "zshonly"} {
		if !strings.Contains(both, "$apply_func \""+want+"/+apply.sh\"") {
			t.Errorf("a pass serving [zsh bash] does not apply %s:\n%s", want, both)
		}
	}

	cfg.HomebaseTOML.Shells = []string{"zsh"}
	only := render()
	for _, want := range []string{"allmod", "zshonly"} {
		if !strings.Contains(only, "$apply_func \""+want+"/+apply.sh\"") {
			t.Errorf("a pass serving [zsh] does not apply %s:\n%s", want, only)
		}
	}
	if strings.Contains(only, "$apply_func \"bashonly") {
		t.Errorf("a pass serving [zsh] applied bashonly anyway:\n%s", only)
	}
	if comment := findLine(only, "bashonly"); !strings.HasPrefix(comment, "#") || !strings.Contains(comment, "bash") {
		t.Errorf("bashonly is left out without a comment naming its shells, got %q", comment)
	}
}

// TestLoaderIncludesByShellsData: each loader is built for the one shell it is
// named for, so the zsh loader takes allmod and zshonly and comments bashonly
// out, and the bash loader mirrors that. Inclusion is asserted on the config
// role, because both shipped loaders keep env files out of their lists: those
// are concatenated into one file by the apply pass, not sourced per module.
func TestLoaderIncludesByShellsData(t *testing.T) {
	for _, dialect := range []string{"zsh", "bash"} {
		t.Run(dialect, func(t *testing.T) {
			cfg, repo := shippedTemplateConfig(t, dialect)
			threeShellModules(t, repo, dialect)
			cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
			if err := cfg.SelectShell(dialect); err != nil {
				t.Fatal(err)
			}

			script, err := (&applyCmd{config: cfg}).buildShellLoader(dialect)
			if err != nil {
				t.Fatal(err)
			}
			body := readScript(t, script)
			configScript := "+config." + dialect

			for _, want := range []string{"allmod", dialect + "only"} {
				if !strings.Contains(body, "\""+want+"/"+configScript+"\"") {
					t.Errorf("the %s loader leaves out %s:\n%s", dialect, want, body)
				}
			}
			// env scripts are concatenated into .generated/env and sourced once;
			// the loader's own list must not carry them, or every shell sources
			// them twice.
			if strings.Contains(body, "/+env") {
				t.Errorf("the %s loader sources env scripts per module:\n%s", dialect, body)
			}
			other := "zshonly"
			if dialect == "zsh" {
				other = "bashonly"
			}
			if strings.Contains(body, "\""+other+"/") {
				t.Errorf("the %s loader takes %s:\n%s", dialect, other, body)
			}
			if comment := findLine(body, other); !strings.HasPrefix(comment, "#") {
				t.Errorf("%s is left out of the %s loader by %q, want a comment line", other, dialect, comment)
			}
		})
	}
}

// TestNamedModuleAppliesWhateverItsShellsSay: naming modules is the user asking
// for those modules, and a shells tag is a claim about default runs, not a
// refusal. So an apply of named modules serves every shell, whatever the tags
// say, and the module is applied under a run that would otherwise leave it out.
func TestNamedModuleAppliesWhateverItsShellsSay(t *testing.T) {
	cfg, repo := shippedTemplateConfig(t, "zsh")
	writeTestModule(t, repo, "kshmod", map[string]string{
		"+apply.sh":   "#!/usr/bin/env bash\n",
		"+apply.toml": "shells = [\"ksh\"]\n",
	})
	writeTestModule(t, repo, "allmod", map[string]string{"+apply.sh": "#!/usr/bin/env bash\n"})
	cfg.HomebaseTOML.Shells = []string{"zsh"}

	if err := cfg.SelectShell(""); err != nil {
		t.Fatal(err)
	}
	ac := &applyCmd{config: cfg}
	ac.flags.explicitModules = []string{"kshmod", "allmod"}
	script, err := ac.buildModulesApplyer(applyGroupCase(cfg))
	if err != nil {
		t.Fatal(err)
	}

	body := readScript(t, script)
	for _, want := range []string{"kshmod", "allmod"} {
		if !strings.Contains(body, "$apply_func \""+want+"/+apply.sh\"") {
			t.Errorf("naming %s did not apply it under a [zsh] run:\n%s", want, body)
		}
	}
}

// TestApplyerMetaCarriesEnvRowsWithShells: the apply profile writes the env file
// every loader sources, and it decides which env files go in. For the template to
// decide at all it has to be handed the env rows with their shells, instead of a
// list of paths Go already filtered.
func TestApplyerMetaCarriesEnvRowsWithShells(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	writeTestModule(t, repo, "allmod", map[string]string{"_env.sh": "# env\n", "_apply.sh": "#!/usr/bin/env sh\n"})
	writeTestModule(t, repo, "basher", map[string]string{
		"_env.sh":     "# env\n",
		"_apply.sh":   "#!/usr/bin/env sh\n",
		"_apply.toml": "shells = [\"bash\"]\n",
	})

	meta := runApplyMetaMap(t, cfg, "", func(ac *applyCmd) (string, error) {
		return ac.buildModulesApplyer(applyGroupCase(cfg))
	})

	if _, ok := meta["EnvScripts"]; ok {
		t.Error("apply meta still carries EnvScripts, a path list Go filtered: the template decides")
	}
	if _, ok := meta["env_scripts"]; ok {
		t.Error("apply meta carries env_scripts under the new spelling: the template still decides")
	}

	rows, ok := meta["env_modules"].([]any)
	if !ok {
		t.Fatalf("apply meta env_modules = %v, want a list of env rows the template filters", meta["env_modules"])
	}
	got := map[string][]string{}
	for _, item := range rows {
		row, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("env_modules row = %T, want an object", item)
		}
		name, _ := row["name"].(string)
		got[name] = stringList(t, row["shells"])
	}
	if !filepath.IsAbs(repo) {
		t.Fatalf("fixture repo is not absolute: %s", repo)
	}
	for _, want := range []string{"allmod", "basher"} {
		if got[want] == nil {
			t.Errorf("EnvModules has no row for %s, got %v", want, got)
		}
	}
	if len(got["allmod"]) > 0 && got["allmod"][0] != config.AllShells {
		t.Errorf("allmod EnvModules row Shells = %q, want [%s]", got["allmod"], config.AllShells)
	}
	if len(got["basher"]) > 0 && got["basher"][0] != "bash" {
		t.Errorf("basher EnvModules row Shells = %q, want [bash]: the row keeps the module's own list", got["basher"])
	}
}

// TestApplyPassEnvFileLeavesOutForeignEnv: the env file the loaders source is
// built by the apply pass, so a module tagged for a shell this pass does not
// serve contributes nothing to it. Its PATH entries would otherwise be exported
// into a shell that never got the module.
func TestApplyPassEnvFileLeavesOutForeignEnv(t *testing.T) {
	cfg, repo := shippedTemplateConfig(t, "zsh")
	writeTestModule(t, repo, "mine", map[string]string{
		"+env.sh":   "export HB_MINE=1\n",
		"+apply.sh": "#!/usr/bin/env bash\n",
	})
	writeTestModule(t, repo, "theirs", map[string]string{
		"+env.sh":     "export HB_THEIRS=1\n",
		"+apply.sh":   "#!/usr/bin/env bash\n",
		"+apply.toml": "shells = [\"bash\"]\n",
	})
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")
	cfg.HomebaseTOML.Shells = []string{"zsh"}

	if err := cfg.SelectShell(""); err != nil {
		t.Fatal(err)
	}
	ac := &applyCmd{config: cfg}
	script, err := ac.buildModulesApplyer(applyGroupCase(cfg))
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("bash", script)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "DOTFILES="+repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("apply profile: %v\n%s", err, out)
	}

	body := readScript(t, filepath.Join(repo, ".generated", "env"))
	if !strings.Contains(body, "HB_MINE=1") {
		t.Errorf("the env file left out a module this pass serves:\n%s", body)
	}
	if strings.Contains(body, "HB_THEIRS") {
		t.Errorf("the env file carries the env of a module this pass does not serve:\n%s", body)
	}
}

// TestShippedTemplatesGuardAnOldPayload: the payload keys moved to snake_case
// with no compatibility shim, so a machine whose homebase binary is older than
// its $DOTFILES/.homebase templates renders every key as nil -- nil is falsy in
// the include test, and the file that comes out looks fine while running the
// wrong modules or none at all. The shipped templates have to say so in the
// generated file. A loader is sourced, so it returns; the apply profile runs as
// its own program, so it exits.
func TestShippedTemplatesGuardAnOldPayload(t *testing.T) {
	stale := `{"Shells":["zsh"],"ModuleGroups":[{"Description":"configure","Modules":[{"Name":"m","Script":"_config.zsh","Enabled":true,"Shells":["ALL"]}]}],"EnvModules":[],"DefaultFilePriority":99,"HomebaseVar":"DOTFILES","RepoDir":"/repo","GeneratedDir":".generated"}`

	apply := renderShipped(t, "@shell_templates/zsh/apply_profile.sh.j2", stale)
	if !strings.Contains(apply, "render payload mismatch") {
		t.Errorf("apply profile renders an old payload silently:\n%s", apply)
	}
	if !strings.Contains(apply, "exit 1") {
		t.Errorf("apply profile guard does not stop the run:\n%s", apply)
	}

	for _, dialect := range []string{"zsh", "bash"} {
		body := renderShipped(t, "@shell_templates/"+dialect+"/load_profile."+dialect+".j2", stale)
		if !strings.Contains(body, "render payload mismatch") {
			t.Errorf("%s loader renders an old payload silently:\n%s", dialect, body)
		}
		if !strings.Contains(body, "return 1") {
			t.Errorf("%s loader guard does not return: a loader is sourced, and exit there closes the user's shell:\n%s", dialect, body)
		}
		if line := findLine(body, "render payload mismatch"); strings.Contains(body, "exit 1\n") && strings.HasPrefix(line, "exit") {
			t.Errorf("%s loader guard exits instead of returning:\n%s", dialect, body)
		}
	}

	// The guard has to stay quiet for the payload homebase actually writes: a
	// false positive stops every apply and every shell startup.
	ok := scopeParam([]string{"zsh"}, []*ModuleGroup{{Description: "apply", Modules: scopeRows("+apply.sh")}})
	ok.EnvModules = []*ModuleScript{}
	for _, tpl := range []string{"@shell_templates/zsh/apply_profile.sh.j2", "@shell_templates/zsh/load_profile.zsh.j2"} {
		if body := renderPayload(t, tpl, ok); strings.Contains(body, "render payload mismatch") {
			t.Errorf("guard fired on a current payload for %s:\n%s", tpl, body)
		}
	}
}

// TestApplyProfileProfilerDoesNotForkToTimeRows: profiling with `date +%s%3N`
// spawned two processes per row, so 47 rows added ~90ms to the run being
// measured. The clock has to come from bash, and the summary has to name the
// numbers a serial-vs-parallel comparison needs.
func TestApplyProfileProfilerDoesNotForkToTimeRows(t *testing.T) {
	param := scopeParam([]string{"zsh"}, []*ModuleGroup{{Description: "apply", Modules: scopeRows("+apply.sh")}})
	body := renderPayload(t, "@shell_templates/zsh/apply_profile.sh.j2", param)

	if strings.Contains(body, "$(date ") {
		t.Errorf("apply profile still times rows by spawning date:\n%s", body)
	}
	for _, want := range []string{"EPOCHREALTIME", `durations["prelude"]`, "rows sum:", "slowest row:", "wall:"} {
		if !strings.Contains(body, want) {
			t.Errorf("apply profile summary is missing %q:\n%s", want, body)
		}
	}
}

// tailFixture builds a repo whose apply pass runs the given modules, renders the
// shipped apply profile over it, and returns the repo and that script. `mods`
// maps a module directory name to the files inside it; a name holding a "/" lands
// in that subdirectory of the module.
//
// Every `.zwc` in the map is made newer than the moment the fixture started, which
// is what makes "up to date" mean up to date: a module's files are written in Go's
// random map order, so a `.zwc` that lands a millisecond before its source is a
// stale file -- and stale-versus-current is exactly what these tests measure.
//
// The repo also holds a `homebase` that only records calls, because the shipped
// profile calls one and the test binary is not it.
func tailFixture(t *testing.T, mods map[string]map[string]string) (string, string) {
	t.Helper()

	for _, tool := range []string{"walrus", "zsh"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}

	cfg, repo := shippedTemplateConfig(t, "zsh")
	for _, mod := range sortedMapKeys(mods) {
		for name, body := range mods[mod] {
			path := filepath.Join(repo, mod, name)
			writeFile(t, path, body)
			if !strings.Contains(name, "/") {
				if err := os.Chmod(path, 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")

	fake := filepath.Join(repo, ".hbtestbin", "homebase")
	writeFile(t, fake, "#!/usr/bin/env bash\nprintf 'homebase %s wd=%s\\n' \"$*\" \"$PWD\" >> \""+filepath.Join(repo, ".hbtestbin", "calls")+"\"\n")
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	err := filepath.WalkDir(repo, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".zwc") {
			return err
		}
		return os.Chtimes(path, now, now)
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}
	script, err := (&applyCmd{config: cfg}).buildModulesApplyer(applyGroupCase(cfg))
	if err != nil {
		t.Fatal(err)
	}
	return repo, script
}

// runApplyProfile runs a tailFixture script the way RunApplyProfile does: from the
// repo directory, with the repo exported and the fixture's fake `homebase` first on
// PATH. A caller's own PATH= entry replaces the inherited one after that fake bin,
// so a test can hand the script a toolchain that is missing something.
func runApplyProfile(t *testing.T, repo, script string, env ...string) string {
	t.Helper()

	sep := string(os.PathListSeparator)
	path := filepath.Join(repo, ".hbtestbin") + sep + os.Getenv("PATH")
	keep := make([]string, 0, len(env))
	for _, e := range env {
		if p, ok := strings.CutPrefix(e, "PATH="); ok {
			path = filepath.Join(repo, ".hbtestbin") + sep + p
			continue
		}
		keep = append(keep, e)
	}

	cmd := exec.Command("bash", script)
	cmd.Dir = repo
	cmd.Env = append(withoutVars(os.Environ()), "DOTFILES="+repo, "HB_PROF=1", "PATH="+path)
	cmd.Env = append(cmd.Env, keep...)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("apply profile run: %v\n%s", err, out)
	}
	return string(out)
}

func sortedMapKeys(m map[string]map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestApplyProfileHiddenZshDoesNotFireTheTail: the gate walked every .zsh with
// `find`, the compiler globs `**/*.zsh(.)`, and zsh globs skip dot-files. The
// .zsh files under hidden paths therefore kept the gate tripped with .zwc files
// that will never exist, and every apply paid a zsh spawn to compile nothing.
func TestApplyProfileHiddenZshDoesNotFireTheTail(t *testing.T) {
	repo, script := tailFixture(t, map[string]map[string]string{
		"m1": {
			"+apply.sh":         "#!/usr/bin/env bash\necho ran m1\n",
			"good.zsh":          "# zsh\n",
			"good.zsh.zwc":      "compiled\n",
			".vendor/stale.zsh": "# never compiled by zsh's glob, and must not trip the gate\n",
		},
	})

	out := runApplyProfile(t, repo, script)

	if !strings.Contains(out, "ran m1") {
		t.Fatalf("the pass did not run the module:\n%s", out)
	}
	if strings.Contains(out, "zsh_compile") {
		t.Errorf("a hidden .zsh with no .zwc fired the compile tail:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(repo, "m1", ".vendor", "stale.zsh.zwc")); err == nil {
		t.Errorf("the tail compiled a hidden .zsh, which zsh's glob never matched before either")
	}
}

// TestApplyProfileRepoWithoutZgenomDoesNotFireTheTail: the gate also stats
// `zgenom/config/zshrc`, and it asked only whether that file's .zwc was missing.
// A repo with no zgenom module has no .zwc, so the gate reported work on every
// apply, forever, for a file that does not exist.
func TestApplyProfileRepoWithoutZgenomDoesNotFireTheTail(t *testing.T) {
	repo, script := tailFixture(t, map[string]map[string]string{
		"m1": {
			"+apply.sh":    "#!/usr/bin/env bash\necho ran m1\n",
			"good.zsh":     "# zsh\n",
			"good.zsh.zwc": "compiled\n",
		},
	})

	if out := runApplyProfile(t, repo, script); strings.Contains(out, "zsh_compile") {
		t.Errorf("a repo with no zgenom fired the compile tail:\n%s", out)
	}
}

// TestApplyProfileWalksOnlyTheModulesItApplies: a single-module apply walked the
// whole repo for .zsh files it could not have changed. The walk's paths are the
// rows the pass runs, so a disabled module, a module tagged for another shell,
// and a module waiting on explicit_apply are all absent, and a module named with
// a space survives as one quoted directory.
func TestApplyProfileWalksOnlyTheModulesItApplies(t *testing.T) {
	rows := []*ModuleScript{
		{Name: "run", Script: "+apply.sh", Enabled: true, Shells: []string{config.AllShells}},
		{Name: "off", Script: "+apply.sh", Enabled: false, Shells: []string{config.AllShells}},
		{Name: "foreign", Script: "+apply.sh", Enabled: true, Shells: []string{"bash"}},
		{Name: "waits", Script: "+apply.sh", Enabled: true, ExplicitApply: true, Shells: []string{config.AllShells}},
		{Name: "a bad mod", Script: "+apply.sh", Enabled: true, Shells: []string{config.AllShells}},
	}
	body := renderPayload(t, "@shell_templates/zsh/apply_profile.sh.j2",
		scopeParam([]string{"zsh"}, []*ModuleGroup{{Description: "apply", Modules: rows}}))

	wants := []string{`_hb_zsh_dirs+=("$DOTFILES/run")`, `_hb_zsh_dirs+=("$DOTFILES/a bad mod")`}
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("compile walk is missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"$DOTFILES/off", "$DOTFILES/foreign", "$DOTFILES/waits"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("compile walk covers %q, a module this pass does not apply:\n%s", unwanted, body)
		}
	}
}

// TestApplyProfileCleanRepoDoesNotSpawnZsh: with every .zwc current there is
// nothing to compile, and the pass must not pay a zsh startup to find that out.
func TestApplyProfileCleanRepoDoesNotSpawnZsh(t *testing.T) {
	repo, script := tailFixture(t, map[string]map[string]string{
		"m1": {
			"+apply.sh":    "#!/usr/bin/env bash\necho ran m1\n",
			"good.zsh":     "# zsh\n",
			"good.zsh.zwc": "compiled\n",
		},
	})

	if out := runApplyProfile(t, repo, script); strings.Contains(out, "zsh_compile") {
		t.Errorf("a clean repo spawned zsh to compile nothing:\n%s", out)
	}
}

// TestApplyProfileLeavesModulesItSkipsAlone: the compile set is what the pass
// applied. A stale .zsh in a module waiting on explicit_apply is not compiled by
// a pass that did not run that module, and gains its .zwc the first time a pass
// does. Compiling it here would mean walking directories this pass cannot have
// written, which is the cost this removes.
func TestApplyProfileLeavesModulesItSkipsAlone(t *testing.T) {
	repo, script := tailFixture(t, map[string]map[string]string{
		"m1": {
			"+apply.sh": "#!/usr/bin/env bash\necho ran m1\n",
			"stale.zsh": "# zsh\n",
		},
		"m2": {
			"+apply.toml": "explicit_apply = true\n",
			"+apply.sh":   "#!/usr/bin/env bash\necho ran m2\n",
			"stale.zsh":   "# zsh\n",
		},
	})

	out := runApplyProfile(t, repo, script)
	if strings.Contains(out, "ran m2") {
		t.Fatalf("the pass ran a module set explicit_apply:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(repo, "m1", "stale.zsh.zwc")); err != nil {
		t.Errorf("the pass did not compile the stale .zsh of a module it applied: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(repo, "m2", "stale.zsh.zwc")); err == nil {
		t.Errorf("the pass compiled a .zsh in a module it did not apply:\n%s", out)
	}
}

// TestApplyProfileCompilesStaleFilesAndSurvivesOneFailure: the list drives
// zcompile, one failing file must not cost every later file its compile, and a
// module directory named with a space is one directory, not two.
func TestApplyProfileCompilesStaleFilesAndSurvivesOneFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root")
	}

	repo, script := tailFixture(t, map[string]map[string]string{
		"a bad mod": {
			"+apply.sh": "#!/usr/bin/env bash\necho ran spaced\n",
			"stale.zsh": "# zsh\n",
		},
		"doomed": {
			"+apply.sh":    "#!/usr/bin/env bash\necho ran doomed\n",
			"ro/stale.zsh": "# zsh, in a directory that cannot hold its .zwc\n",
		},
	})

	ro := filepath.Join(repo, "doomed", "ro")
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })

	out := runApplyProfile(t, repo, script)

	if _, err := os.Stat(filepath.Join(repo, "a bad mod", "stale.zsh.zwc")); err != nil {
		t.Errorf("a stale .zsh in a spaced module directory was not compiled: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(repo, "doomed", "ro", "stale.zsh.zwc")); err == nil {
		t.Errorf("a .zwc was written into a read-only directory:\n%s", out)
	}
}

// TestApplyProfileWithoutZshStillApplies: zsh is the tail's tool, not a
// dependency of applying. A machine with no zsh must still get its modules
// applied, with the compile step simply failing to run.
func TestApplyProfileWithoutZshStillApplies(t *testing.T) {
	repo, script := tailFixture(t, map[string]map[string]string{
		"m1": {
			"+apply.sh": "#!/usr/bin/env bash\necho ran m1\n",
			"stale.zsh": "# zsh\n",
		},
	})

	// A PATH holding exactly what the profile runs, and no zsh.
	bin := t.TempDir()
	for _, tool := range []string{"cat", "find", "sort", "xargs", "rg"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skip(tool + " not installed")
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(bin, "zsh")); err == nil {
		t.Fatal("the restricted PATH must not resolve zsh")
	}

	out := runApplyProfile(t, repo, script, "PATH="+bin)
	if !strings.Contains(out, "ran m1") {
		t.Errorf("with no zsh on PATH the module was not applied:\n%s", out)
	}
}

// TestApplyProfileCompilesEachStaleFileOnce: the walk's paths are the pass's
// rows, and a module with two apply scripts has two rows. Walking its directory
// twice must not make one stale file count twice, or get compiled twice.
func TestApplyProfileCompilesEachStaleFileOnce(t *testing.T) {
	repo, script := tailFixture(t, map[string]map[string]string{
		"m1": {
			"+apply.sh":    "#!/usr/bin/env bash\necho ran m1\n",
			"+apply-99.sh": "#!/usr/bin/env bash\necho ran m1 late\n",
			"stale.zsh":    "# zsh\n",
		},
	})

	out := runApplyProfile(t, repo, script)
	if !strings.Contains(out, "Compiling 1 .zsh scripts") {
		t.Errorf("one stale .zsh was not reported as one file:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(repo, "m1", "stale.zsh.zwc")); err != nil {
		t.Errorf("the stale .zsh was not compiled: %v\n%s", err, out)
	}
}

// TestApplyProfileIgnoresDirectoriesNamedZsh: the compiler used to be zsh's glob
// `**/*.zsh(.)`, which only ever matched regular files. A walk that drops
// `-type f` would hand zcompile a directory named `something.zsh`, which fails,
// and report a file that is not one.
func TestApplyProfileIgnoresDirectoriesNamedZsh(t *testing.T) {
	repo, script := tailFixture(t, map[string]map[string]string{
		"m1": {"+apply.sh": "#!/usr/bin/env bash\necho ran m1\n"},
	})
	if err := os.MkdirAll(filepath.Join(repo, "m1", "plugin.zsh"), 0o755); err != nil {
		t.Fatal(err)
	}

	if out := runApplyProfile(t, repo, script); strings.Contains(out, "Compiling") {
		t.Errorf("a directory named *.zsh was treated as a file to compile:\n%s", out)
	}
}
