package config

import (
	"os"
	"path/filepath"
	"testing"
)

// writeShellTOML builds a shell template dir holding the given shell.toml body and
// returns the dir.
func writeShellTOMLDir(t *testing.T, body string) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shell.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestSpecAnswersOncePerRole: a role's output name, its template source and the
// toml derived from the apply slot all come out of one call. The old shape had a
// Path getter and a Base getter per role, so a role's identity was spread over two
// methods that had to be kept in step by hand.
func TestSpecAnswersOncePerRole(t *testing.T) {
	dir := writeShellTOMLDir(t, `
load_profile = "load.bash.j2"
apply_profile = "apply_profile.sh.j2"
prefix = "_"
[module_templates]
apply      = "apply.sh=../zsh/module/apply.sh"
env        = "env.sh=module/env.sh"
config     = "module/config.sh"
completion = "completion.sh=module/completion.sh"
enabled_script = "enabled.sh=module/enabled.sh"
`)

	st, err := NewShellTOML("", dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		role Role
		out  string
		src  string // as shell.toml wrote it
	}{
		{ApplyRole, "_apply.sh", "../zsh/module/apply.sh"},
		{EnvRole, "_env.sh", "module/env.sh"},
		// no "out=" part: the output name is the source's base name
		{ConfigRole, "_config.sh", "module/config.sh"},
		{CompletionRole, "_completion.sh", "module/completion.sh"},
		{EnabledRole, "_enabled.sh", "module/enabled.sh"},
	} {
		got := st.Spec(tc.role)
		if got.Out != tc.out {
			t.Errorf("Spec(%s).Out = %q, want %q", tc.role, got.Out, tc.out)
		}
		if got.Src != tc.src {
			t.Errorf("Spec(%s).Src = %q, want the unresolved source %q", tc.role, got.Src, tc.src)
		}
		if want := filepath.Join(dir, tc.src); got.Template != want {
			t.Errorf("Spec(%s).Template = %q, want %q", tc.role, got.Template, want)
		}
	}

	// the toml a module applies is derived from the apply slot, not a name of its own
	if got := st.Spec(ApplyRole).TOML; got != "_apply.toml" {
		t.Errorf("Spec(apply).TOML = %q, want _apply.toml", got)
	}
	for _, role := range []Role{EnvRole, ConfigRole, CompletionRole, EnabledRole} {
		if got := st.Spec(role).TOML; got != "" {
			t.Errorf("Spec(%s).TOML = %q, want empty: only apply has a toml slot", role, got)
		}
	}
}

// TestRolesAreTheDiscoverySet: the scaffold-only role must not join discovery, and
// the order of Roles() is the order discovery and reporting walk.
func TestRolesAreTheDiscoverySet(t *testing.T) {
	dir := writeShellTOMLDir(t, `
load_profile = "load.bash.j2"
apply_profile = "apply_profile.sh.j2"
prefix = "_"
[module_templates]
apply = "module/apply.sh"
env = "module/env.sh"
config = "module/config.sh"
completion = "module/completion.sh"
enabled_script = "module/enabled.sh"
`)

	st, err := NewShellTOML("", dir)
	if err != nil {
		t.Fatal(err)
	}

	want := []Role{ApplyRole, EnvRole, ConfigRole, CompletionRole}
	got := st.Roles()
	if len(got) != len(want) {
		t.Fatalf("Roles() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Roles()[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	for _, role := range got {
		if spec := st.Spec(role); spec.Out == "" || spec.Src == "" {
			t.Errorf("Roles() lists %s but Spec(%s) = %+v, want an output name and a template", role, role, spec)
		}
	}
	if spec := st.Spec(EnabledRole); spec.Out != "_enabled.sh" {
		t.Errorf("Spec(enabled).Out = %q, want _enabled.sh (scaffold-only, never discovered)", spec.Out)
	}
}

// TestDiscoveryUsesTheSpecItIsGiven: a repo that renames a role's output must be
// discovered through that same name, and every role key must be present in a
// module's Scripts even when it found no file -- `modules --json` promises an empty
// list rather than a missing key.
func TestDiscoveryUsesTheSpecItIsGiven(t *testing.T) {
	shellDir := writeShellTOMLDir(t, `
load_profile = "load.bash.j2"
apply_profile = "apply_profile.sh.j2"
apply_file_format = "/usr/bin/env bash %s"
prefix = "_"
extname = ".bash"
[module_templates]
apply = "renamed.bash=module/apply.sh"
env = "env.sh=module/env.sh"
config = "config.sh=module/config.sh"
completion = "completion.sh=module/completion.sh"
`)

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "homebase.toml"), []byte("version = \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeApplyTOMLFile(t, filepath.Join(repo, "m", "_apply.toml"), "shells = [\"ALL\"]\n")
	writeFileString(t, filepath.Join(repo, "m", "_renamed.bash"), "#!/usr/bin/env bash\ntrue\n")

	shell, err := NewShellTOML("", shellDir)
	if err != nil {
		t.Fatal(err)
	}

	profile, err := NewProfile(shell, repo, 99, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := profile.GetModule("m")
	if m == nil {
		t.Fatalf("the renamed apply script was not discovered: %+v", profile.Modules)
	}
	if got := scriptNames(m.files(ApplyRole)); len(got) != 1 || got[0] != "_renamed.bash" {
		t.Errorf("apply rows = %v, want [_renamed.bash]", got)
	}

	for _, role := range shell.Roles() {
		if _, ok := m.Scripts[role]; !ok {
			t.Errorf("Scripts is missing the %q key; want an entry (possibly empty) for every role", role)
		}
	}
	if len(m.Scripts) != len(shell.Roles()) {
		t.Errorf("Scripts has %d keys, want one per role (%d)", len(m.Scripts), len(shell.Roles()))
	}
}

// TestUndeclaredRoleMatchesNoFiles: a dialect may ship only some of the module
// templates. A role with no declared template must contribute no files -- an empty
// base name used to build the glob `<moduleDir>/*<ext>`, which matched every file
// in the module and put them under a role the dialect never writes.
func TestUndeclaredRoleMatchesNoFiles(t *testing.T) {
	shellDir := writeShellTOMLDir(t, `
load_profile = "load.bash.j2"
apply_profile = "apply_profile.sh.j2"
prefix = "_"
extname = ".bash"
[module_templates]
apply = "apply.bash=module/apply.sh"
env = "env.bash=module/env.sh"
`)

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "homebase.toml"), []byte("version = \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// the prefix is "_", so the file names carry exactly one underscore
	if err := os.MkdirAll(filepath.Join(repo, "m"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"_apply.bash", "_env.bash", "_config.bash", "_completion.bash"} {
		path := filepath.Join(repo, "m", f)
		if err := os.WriteFile(path, []byte("#!/bin/sh\ntrue\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	shell, err := NewShellTOML("", shellDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := shell.Spec(ConfigRole); got.Out != "" {
		t.Fatalf("Spec(config) = %+v, want an empty spec: this dialect declares no config template", got)
	}

	profile, err := NewProfile(shell, repo, 99, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := profile.GetModule("m")
	if m == nil {
		t.Fatal("module m not discovered")
	}
	for _, role := range []Role{ConfigRole, CompletionRole} {
		if files := m.Scripts[role]; len(files) != 0 {
			t.Errorf("%s rows = %v, want none: this dialect writes no %s file", role, scriptNames(files), role)
		}
	}
	for _, role := range []Role{ApplyRole, EnvRole} {
		if len(m.Scripts[role]) != 1 {
			t.Errorf("%s rows = %v, want exactly the one %s file", role, scriptNames(m.Scripts[role]), role)
		}
	}
}

func scriptNames(files []Script) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Name)
	}
	return out
}

func writeApplyTOMLFile(t *testing.T, path, body string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeFileString(t *testing.T, path, body string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}
