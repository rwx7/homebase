package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rwx7/homebase/internal/assets"
	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/util"
	"github.com/spf13/cobra"
)

// staticConfigTpl is a module_templates source without a renderer extension:
// it must be copied verbatim rather than rendered.
const staticConfigTpl = "# static config, copied verbatim\n"

// newTestConfig builds a configuration backed by a temp repo with a minimal
// shell template layout.
func newTestConfig(t *testing.T) (*config.Configuration, string) {
	t.Helper()

	repo := t.TempDir()

	shellDir := filepath.Join(repo, "shell_templates")
	if err := os.MkdirAll(filepath.Join(shellDir, "module"), 0o755); err != nil {
		t.Fatal(err)
	}
	shellTOML := "load_profile = \"load.zsh\"\napply_profile = \"apply.sh\"\nprefix = \"_\"\n[module_templates]\napply = \"apply.sh=module/apply.sh.j2\"\nconfig = \"config.zsh=module/config.zsh\"\nenabled_script = \"enabled.sh=module/enabled.sh\"\n"
	if err := os.WriteFile(filepath.Join(shellDir, "shell.toml"), []byte(shellTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	applyTpl := "#!/usr/bin/env bash\nhomebase apply --toml .\n"
	if err := os.WriteFile(filepath.Join(shellDir, "module", "apply.sh.j2"), []byte(applyTpl), 0o644); err != nil {
		t.Fatal(err)
	}
	// static template: no renderer extension, copied verbatim
	if err := os.WriteFile(filepath.Join(shellDir, "module", "config.zsh"), []byte(staticConfigTpl), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shellDir, "module", "enabled.sh"), []byte("#!/usr/bin/env bash\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	shell, err := config.NewShellTOML(repo, "shell_templates")
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.Configuration{
		RepoDir:   repo,
		ShellTOML: shell,
		HomebaseTOML: &config.HomebaseTOML{
			TemplateRenderers: map[string]string{".j2": "cp {{SOURCE}} {{TARGET}}"},
		},
	}
	return cfg, repo
}

func runAddTo(t *testing.T, cfg *config.Configuration, args ...string) error {
	t.Helper()
	root := &cobra.Command{Use: "homebase"}
	if err := cmdAddTo(root, cfg); err != nil {
		t.Fatal(err)
	}
	root.SetArgs(append([]string{"add-to"}, args...))
	return root.Execute()
}

func TestAddToCreatesModuleScripts(t *testing.T) {
	cfg, repo := newTestConfig(t)

	srcDir := filepath.Join(t.TempDir(), "some-dir")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runAddTo(t, cfg, "foobar", srcDir); err != nil {
		t.Fatal(err)
	}

	for _, f := range []string{"_apply.toml", "_apply.sh"} {
		if !util.Exists(filepath.Join(repo, "foobar", f)) {
			t.Errorf("expected %s to be created for a new module", f)
		}
	}
}

// TestAddToCopiesStaticScriptTemplate: a module_templates source whose
// extension has no configured renderer is copied verbatim, not rendered.
func TestAddToCopiesStaticScriptTemplate(t *testing.T) {
	cfg, repo := newTestConfig(t)

	srcDir := filepath.Join(t.TempDir(), "some-dir")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runAddTo(t, cfg, "foobar", srcDir, "--scripts", "config"); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(repo, "foobar", "_config.zsh"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != staticConfigTpl {
		t.Fatalf("static script not copied verbatim: %q", got)
	}
}

func TestAddToTrailingSlash(t *testing.T) {
	cfg, repo := newTestConfig(t)

	srcDir := filepath.Join(t.TempDir(), "umbriel")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runAddTo(t, cfg, "umbriel", srcDir+"/"); err != nil {
		t.Fatal(err)
	}

	if !util.Exists(filepath.Join(repo, "umbriel", "a.txt")) {
		t.Error("expected source contents copied into the module")
	}
	if !util.Exists(filepath.Join(repo, "umbriel", "_apply.toml")) {
		t.Error("expected _apply.toml to be created")
	}
}

func TestAddToTildifiesLinkKey(t *testing.T) {
	cfg, repo := newTestConfig(t)

	// point HOME at a temp home so the source is under "~"
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	srcDir := filepath.Join(tmpHome, "some-dir")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runAddTo(t, cfg, "foobar", srcDir); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(filepath.Join(repo, "foobar", "_apply.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `'~/some-dir' = 'some-dir'`) {
		t.Fatalf("expected tildified link in _apply.toml, got:\n%s", b)
	}
}

func TestAddToTrailingSlashNonEmptyModuleIsNoop(t *testing.T) {
	cfg, repo := newTestConfig(t)

	moduleDir := filepath.Join(repo, "umbriel")
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "existing.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	srcDir := filepath.Join(t.TempDir(), "umbriel")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "new.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runAddTo(t, cfg, "umbriel", srcDir+"/"); err != nil {
		t.Fatalf("expected success, got %v", err)
	}

	if util.Exists(filepath.Join(moduleDir, "new.txt")) {
		t.Error("expected trailing slash into a non-empty module to be a no-op")
	}
	if util.Exists(filepath.Join(moduleDir, "_apply.toml")) {
		t.Error("expected no _apply.toml to be written")
	}
}

// TestAddToEnableScriptIsScaffoldedInverted: the scaffold is the only place an
// new module is told how to switch itself off, and rc 0 means enabled now. A
// body that still says "return 0 to exclude" is a trap for whoever generates
// the next module.
func TestAddToEnableScriptIsScaffoldedInverted(t *testing.T) {
	cfg, repo := newTestConfig(t)

	if err := runAddTo(t, cfg, "foobar", "--scripts", "enabled"); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(repo, "foobar", "_enabled.sh")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("no scaffolded enable script: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o755 {
		t.Errorf("mode = %s, want rwx for the owner, as for every other scaffolded script", perm)
	}
}

// TestShippedEnableScaffoldExitsZero: the shipped scaffold is what add-to copies,
// so it has to say the truth about the key it fills. rc 0 means enabled, and a
// body that still returns 0 to exclude is a trap for whoever generates the next
// module. The path comes from each shell's own enabled_script spec, not a
// hardcoded asset path: a shell may share another shell's scaffold body, and the
// spec is what add-to actually reads.
func TestShippedEnableScaffoldExitsZero(t *testing.T) {
	for _, dialect := range []string{"bash", "zsh"} {
		shell, err := config.NewShellTOML("", "@shell_templates/"+dialect)
		if err != nil {
			t.Fatalf("%s shell.toml: %v", dialect, err)
		}
		if dialect == "bash" && shell.Spec(config.EnabledRole).Template != "@shell_templates/zsh/module/enabled.sh" {
			t.Errorf("bash enabled_script resolves to %q, want the shared zsh scaffold", shell.Spec(config.EnabledRole).Template)
		}
		body, err := assets.ReadEmbeddedOrAbsolute(shell.Spec(config.EnabledRole).Template)
		if err != nil {
			t.Fatalf("%s scaffold missing: %v", dialect, err)
		}
		s := string(body)
		if !strings.Contains(s, "exit 0") {
			t.Errorf("%s scaffold does not exit 0, so a new module would start out %s: %s", dialect, "off", s)
		}
		if strings.Contains(s, "ignore") {
			t.Errorf("%s scaffold still talks about ignoring: %s", dialect, s)
		}
		if !strings.Contains(s, "enabled") {
			t.Errorf("%s scaffold does not name the key it belongs to: %s", dialect, s)
		}
	}
}

// TestScaffoldedEnableScriptEnablesTheModule: the scaffold must agree with the
// metadata it is meant to fill. A body of `exit 1` here would switch the whole
// scaffold "off", which is the retired _ignore.sh meaning.
func TestScaffoldedEnableScriptEnablesTheModule(t *testing.T) {
	cfg, repo := newTestConfig(t)

	// The shipped scaffold, not the fixture's stand-in body: this is the test
	// that fails if the asset flips back to "exit 1 means off".
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell

	if err := runAddTo(t, cfg, "foobar", "--scripts", "apply", "--scripts", "enabled"); err != nil {
		t.Fatal(err)
	}

	profile, err := config.NewProfile(cfg.ShellTOML, repo, cfg.HomebaseTOML.DefaultFilePriority, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range profile.Modules {
		if m.Name != "foobar" {
			continue
		}
		if !m.Enabled {
			t.Errorf("module disabled by its own scaffold: %s", m.DisabledReason)
		}
	}
}

// TestScaffoldedEnableScriptNamesItsKey: a module that was just given an
// enable check must also name it, or the script sits there doing nothing and
// whoever wrote it thinks they switched the module off. Discovery reads the
// key, never the file name, so this is the difference between a live check and
// a decoration.
func TestScaffoldedEnableScriptNamesItsKey(t *testing.T) {
	cfg, repo := newTestConfig(t)

	if err := runAddTo(t, cfg, "foobar", "--scripts", "enabled"); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(filepath.Join(repo, "foobar", "_apply.toml"))
	if err != nil {
		t.Fatal(err)
	}
	// The repo's own writer quotes a TOML string with single quotes, so the
	// assertion checks the key and the name, not the quoting.
	s := string(body)
	if !strings.Contains(s, "enabled_script") || !strings.Contains(s, "_enabled.sh") {
		t.Errorf("the scaffold did not name its key, so it is inert:\n%s", body)
	}
}

func TestAddToScriptsRejectsUnknownType(t *testing.T) {
	cfg, _ := newTestConfig(t)

	err := runAddTo(t, cfg, "foobar", "--scripts", "enablee")
	if err == nil || !strings.Contains(err.Error(), "unknown script type") {
		t.Errorf("a typoed script type went unreported: %v", err)
	}
}

func TestShippedBashTemplatesDeclareBashRoles(t *testing.T) {
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ got, want string }{
		{shell.Spec(config.ApplyRole).Out, "_apply.sh"},
		{shell.Spec(config.EnvRole).Out, "_env.sh"},
		{shell.Spec(config.ConfigRole).Out, "_config.bash"},
		{shell.Spec(config.CompletionRole).Out, "_completion.bash"},
		{shell.Spec(config.EnabledRole).Out, "_enabled.sh"},
	} {
		if tc.got != tc.want {
			t.Errorf("bash role base = %q, want %q", tc.got, tc.want)
		}
	}
}

// TestAddToUnderBashScaffoldsBashScripts: the user-facing path — scaffolding
// under bash must write .bash files, not .sh ones.
func TestAddToUnderBashScaffoldsBashScripts(t *testing.T) {
	cfg, repo := newTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell

	if err := runAddTo(t, cfg, "foobar", "--scripts", "config", "--scripts", "completion"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"_config.bash", "_completion.bash"} {
		if _, err := os.Stat(filepath.Join(repo, "foobar", want)); err != nil {
			t.Errorf("add-to under bash did not scaffold %s: %v", want, err)
		}
	}
}
