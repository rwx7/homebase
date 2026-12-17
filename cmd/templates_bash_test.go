package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rwx7/homebase/pkg/config"
)

// TestBashLoaderTemplateIsSafeToSource renders the shipped bash loader with the
// real renderer, sources it in a plain bash, and checks what the sourcing shell
// is left with. The loader is not a program: it is sourced into an interactive
// shell, so shell options, IFS and the working directory belong to the user and
// must still be theirs afterwards. Skips when walrus is not installed.
func TestBashLoaderTemplateIsSafeToSource(t *testing.T) {
	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	cfg, repo := newApplyTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell
	// the fixture's Configuration is built by hand, so the variable name the
	// templates interpolate has to be set the way config loading would set it
	cfg.HomebaseVar = "DOTFILES"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}",
	}

	writeTestModule(t, repo, "m", map[string]string{
		"+env.sh":          "HB_TEST_ENV_DOUBLE=1",
		"+config.bash":     "HB_TEST_CFG=loaded",
		"+completion.bash": "HB_TEST_COMP=loaded",
	})
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")
	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}

	loader, err := (&applyCmd{config: cfg}).buildShellLoader("bash")
	if err != nil {
		t.Fatal(err)
	}

	// the loader concatenates the env scripts into one file and sources it
	// once; the loader itself must not source every env script, or every shell
	// sources them twice. The fixture's env script sets a marker variable, so
	// sourcing it per module would leave the marker set.
	writeFile(t, filepath.Join(repo, ".generated", "env"), "HB_TEST_ENV=loaded\n")

	cwd := t.TempDir()
	runner := filepath.Join(t.TempDir(), "source-it.sh")
	writeFile(t, runner, `#!/usr/bin/env bash
cd "$1" || exit 9
IFS=$' \t\n'
source "$2"
echo "DONE_SOURCED"
echo "OPTS=$-"
[[ "$IFS" == $' \t\n' ]] || echo "IFS_CHANGED"
echo "PWD_IS_REPO=$([[ "$PWD" == "$3" ]] && echo yes || echo no)"
echo "ENV=${HB_TEST_ENV:-unset}"
echo "ENV_DOUBLE=${HB_TEST_ENV_DOUBLE:-unset}"
echo "CFG=${HB_TEST_CFG:-unset}"
echo "COMP=${HB_TEST_COMP:-unset}"
echo "MODE=${HB_MODE:-unset}"
`)

	cmd := exec.Command("bash", runner, cwd, loader, cwd)
	// a real shell has DOTFILES exported by its rc file before sourcing
	cmd.Env = append(os.Environ(), "DOTFILES="+repo)
	out, err := cmd.CombinedOutput()
	got := string(out)
	if err != nil {
		t.Fatalf("sourcing the loader failed: %v\n%s", err, got)
	}
	t.Log("\n" + got)

	// the file must be valid bash on its own terms
	if b, err := exec.Command("bash", "-n", loader).CombinedOutput(); err != nil {
		t.Fatalf("bash -n %s: %v\n%s", loader, err, b)
	}

	for _, want := range []string{
		"DONE_SOURCED",    // the loader did not exit the sourcing shell
		"ENV=loaded",       // .generated/env sourced once
		"ENV_DOUBLE=unset", // the module's env script was not sourced per module
		"CFG=loaded",       // module config sourced from its own dir
		"COMP=loaded",     // module completion sourced
		"MODE=load",       // scripts can tell load from apply
		"PWD_IS_REPO=yes", // working directory restored
	} {
		if !strings.Contains(got, want) {
			t.Errorf("loader did not provide %q. Sourcing shell was left with:\n%s", want, got)
		}
	}

	opts := ""
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "OPTS=") {
			opts = strings.TrimPrefix(line, "OPTS=")
		}
	}
	for _, opt := range []string{"e", "x", "u"} {
		if strings.Contains(opts, opt) {
			t.Errorf("loader left 'set -%s' on in the sourcing shell (flags: %s)", opt, opts)
		}
	}
	if strings.Contains(got, "IFS_CHANGED") {
		t.Error("loader changed IFS in the sourcing shell")
	}
}

// TestBashApplyProfileRoutesTOMLModules: a module applied only through its
// apply.toml has that toml as its apply row, so the bash apply profile must
// hand it to the TOML applier. Running it with `bash` on the toml instead dies
// with 127 on the first `[link]` line.
func TestBashApplyProfileRoutesTOMLModules(t *testing.T) {
	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	cfg, repo := newApplyTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell
	cfg.HomebaseVar = "DOTFILES"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}",
	}

	// a fake homebase on PATH records the call instead of needing the FD 3
	// IPC channel, so the profile can be run on its own
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	fake := filepath.Join(bin, "homebase")
	writeFile(t, fake, "#!/usr/bin/env bash\nprintf '%s wd=%s\\n' \"$*\" \"$PWD\" >> \""+calls+"\"\n")
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}

	writeTestModule(t, repo, "tomlonly", map[string]string{
		"+apply.toml": "[link]\n'~/.config/tomlonly' = 'config'\n",
	})
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")
	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}

	script, err := (&applyCmd{config: cfg}).buildModulesApplyer(applyGroupCase(cfg))
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("bash", script)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(),
		"DOTFILES="+repo,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("apply profile with a toml-only module: %v\n%s", err, out)
	}

	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatalf("the profile never ran the TOML applier: %v\napply output:\n%s", err, out)
	}
	// The shared body hands the applier the module's own path rather than cd-ing
	// into it first, so the call names the module directory and the working
	// directory stays wherever the profile was started.
	if want := "apply --toml " + filepath.Join(repo, "tomlonly") + " wd=" + repo; strings.TrimSpace(string(got)) != want {
		t.Errorf("wrong TOML call:\n got %q\nwant %q", strings.TrimSpace(string(got)), want)
	}
}

// TestBashApplyProfileSkipsExplicitApply: a module that set explicit_apply in
// its apply.toml waits for `homebase apply <module>`; the apply profile must
// not run it. Naming the module on the command line is the user asking for it,
// so then it does run.
func TestBashApplyProfileSkipsExplicitApply(t *testing.T) {
	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	cfg, repo := newApplyTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell
	cfg.HomebaseVar = "DOTFILES"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}",
	}

	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	fake := filepath.Join(bin, "homebase")
	writeFile(t, fake, "#!/usr/bin/env bash\nprintf '%s\\n' \"$*\" >> \""+calls+"\"\n")
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}

	writeTestModule(t, repo, "waiting", map[string]string{
		"+apply.toml": "explicit_apply = true\n[link]\n'~/.config/waiting' = 'config'\n",
	})
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")

	// runApply renders the profile, runs it and returns what it called
	runApply := func(t *testing.T, explicit []string) string {
		t.Helper()
		if err := os.Remove(calls); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := cfg.LoadProfile(); err != nil {
			t.Fatal(err)
		}
		ac := &applyCmd{config: cfg}
		ac.flags.explicitModules = explicit
		script, err := ac.buildModulesApplyer(applyGroupCase(cfg))
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", script)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"DOTFILES="+repo,
			"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("apply profile: %v\n%s", err, out)
		}
		got, err := os.ReadFile(calls)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(got)
	}

	if got := runApply(t, nil); strings.Contains(got, "apply --toml") {
		t.Errorf("explicit_apply module was applied by a plain apply, calls:\n%s", got)
	}
	if got := runApply(t, []string{"waiting"}); !strings.Contains(got, "apply --toml "+filepath.Join(repo, "waiting")) {
		t.Errorf("an explicitly named module must still be applied, calls:\n%q", got)
	}
}

// TestBashApplyProfileWritesEnvFile: the loader sources one file built from
// every module's env scripts; that file is written by the bash apply profile.
// Without it a bash user gets no PATH.
func TestBashApplyProfileWritesEnvFile(t *testing.T) {
	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	cfg, repo := newApplyTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell
	cfg.HomebaseVar = "DOTFILES"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}",
	}

	writeTestModule(t, repo, "m", map[string]string{
		"+env.sh":   "export HB_TEST_ENV=from_module\n",
		"+apply.sh": "#!/usr/bin/env bash\n",
	})
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")
	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}

	script, err := (&applyCmd{config: cfg}).buildModulesApplyer(applyGroupCase(cfg))
	if err != nil {
		t.Fatal(err)
	}

	// RunApplyProfile runs the apply profile from the repo dir; the env
	// concatenation inside it uses paths relative to that.
	cmd := exec.Command("bash", script)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "DOTFILES="+repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("apply profile: %v\n%s", err, out)
	}

	envFile := filepath.Join(repo, ".generated", "env")
	body, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("env file: %v", err)
	}
	if !strings.Contains(string(body), "HB_TEST_ENV=from_module") {
		t.Errorf("env file does not carry the module's env script:\n%s", body)
	}
}

// TestBashApplyProfileSkipsForeignShellModule runs the generated apply profile and
// checks both halves of an exclusion made by the template: the module is not run
// at all, and the run says out loud that it left it out. A silent skip is the
// failure this feature would otherwise reintroduce, one module at a time.
func TestBashApplyProfileSkipsForeignShellModule(t *testing.T) {
	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	cfg, repo := newApplyTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell
	cfg.HomebaseVar = "DOTFILES"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}",
	}
	cfg.RunShell = "bash"

	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	fake := filepath.Join(bin, "homebase")
	writeFile(t, fake, "#!/usr/bin/env bash\nprintf '%s\\n' \"$*\" >> \""+calls+"\"\n")
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}

	// A module with no apply script is applied through its toml, so the fake
	// homebase records exactly the call this run must not make.
	writeTestModule(t, repo, "zshonly", map[string]string{
		"+apply.toml": "shells = [\"zsh\"]\n[link]\n'~/.config/zshonly' = 'config'\n",
	})
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")

	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}
	ac := &applyCmd{config: cfg}
	script, err := ac.buildModulesApplyer(applyGroupCase(cfg))
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("bash", script)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(),
		"DOTFILES="+repo,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("apply profile: %v\n%s", err, out)
	}

	// The skip is a comment in the generated script, which is the file a person
	// reads when a module stopped being applied. What the run prints is proof of
	// the other half: the module was never executed.
	scriptBody := readScript(t, script)
	want := "# skipped zshonly: shells zsh, this pass serves bash"
	if !strings.Contains(scriptBody, want) {
		t.Errorf("apply profile lacks %q, got:\n%s", want, scriptBody)
	}
	if b, err := os.ReadFile(calls); err == nil && strings.Contains(string(b), "apply --toml") {
		t.Errorf("a module the pass does not serve was applied anyway, calls:\n%s", string(b))
	}
}

// TestBashLoaderTemplateCommentsEachExclusion renders the shipped bash loader over
// a payload holding a module that belongs to another shell. The loader is the file
// a person opens when a module stopped working, so it has to say which module it
// left out and which shells it was wearing -- while staying a comment-only change
// for every repo that declares no shells at all.
func TestBashLoaderTemplateCommentsEachExclusion(t *testing.T) {
	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	cfg, repo := newApplyTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell
	cfg.HomebaseVar = "DOTFILES"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}",
	}
	cfg.RunShell = "bash"

	writeTestModule(t, repo, "zshonly", map[string]string{
		"+env.sh":     "",
		"+apply.toml": "shells = [\"zsh\"]\n",
	})
	writeTestModule(t, repo, "mine", map[string]string{"+config.bash": ""})
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")

	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}
	loader, err := (&applyCmd{config: cfg}).buildShellLoader("bash")
	if err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(loader)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)

	want := "# skipped zshonly: shells zsh, this loader serves bash"
	if !strings.Contains(got, want) {
		t.Errorf("loader lacks %q, got:\n%s", want, got)
	}
	if strings.Contains(got, "\"zshonly/") {
		t.Errorf("a module this loader does not serve is in its mods list:\n%s", got)
	}
	// The exclusion block is a comment, so it must not make the file unsafe to
	// source or non-ASCII for the shells that read it.
	if out, err := exec.Command("bash", "-n", loader).CombinedOutput(); err != nil {
		t.Fatalf("bash -n %s: %v\n%s", loader, err, out)
	}
	for _, line := range strings.Split(got, "\n") {
		for _, bad := range []string{"set ", "trap ", "IFS="} {
			if strings.HasPrefix(strings.TrimSpace(line), bad) && !strings.HasPrefix(strings.TrimSpace(line), "#") {
				t.Errorf("loader added an unsafe line: %q", line)
			}
		}
	}
}
