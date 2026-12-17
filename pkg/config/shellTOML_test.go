package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rwx7/homebase/internal/assets"
)

// TestBashDialectSharesTheApplyTemplates: bash and zsh run module apply scripts
// with the same interpreter, so bash points at zsh's apply body instead of
// keeping a fork. One body means one place to fix, and a fork that has already
// drifted is the proof — zsh's copy carries the HB_MODE export, the kv store and
// the FD 3 shim that bash's never grew.
func TestBashDialectSharesTheApplyTemplates(t *testing.T) {
	st, err := NewShellTOML("", "@shell_templates/bash")
	if err != nil {
		t.Fatal(err)
	}

	if got := st.Resolve(st.ApplyProfile); got != "@shell_templates/zsh/apply_profile.sh.j2" {
		t.Errorf("bash apply profile resolves to %q, want the zsh copy", got)
	}
	if got := st.Spec(ApplyRole).Template; got != "@shell_templates/zsh/module/apply.sh" {
		t.Errorf("bash module apply template resolves to %q, want the zsh copy", got)
	}

	// Sharing a body must not rename the output: the prefixed apply name is the
	// file modules already ship and the name the loader globs for.
	if got := st.Spec(ApplyRole).Out; got != "+apply.sh" {
		t.Errorf("bash module apply output = %q, want +apply.sh", got)
	}
	if got := st.Spec(ApplyRole).TOML; got != "+apply.toml" {
		t.Errorf("bash module apply toml = %q, want +apply.toml", got)
	}

	body, err := assets.ReadEmbeddedOrAbsolute(st.Resolve(st.ApplyProfile))
	if err != nil {
		t.Fatalf("shared apply profile is not readable: %v", err)
	}
	for _, want := range []string{"HB_MODE=${HB_MODE:-apply}", "hb_kv_reinit"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("bash's apply profile does not carry %q, want the shared body, got:\n%s", want, body)
		}
	}
}

// TestSharedTemplatePointerReportsResolvedPath: a `..` pointer is resolved by
// filepath.Join before any filesystem sees it, so the file a failed read names is
// the one the user has to create.
func TestSharedTemplatePointerReportsResolvedPath(t *testing.T) {
	dir := t.TempDir()
	bashDir := filepath.Join(dir, "bash")
	if err := os.MkdirAll(bashDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// load_profile is the one key NewShellTOML insists on; the rest of the
	// dialect's keys are irrelevant to where a pointer resolves
	if err := os.WriteFile(filepath.Join(bashDir, "shell.toml"),
		[]byte("load_profile = \"load.bash.j2\"\napply_profile = \"../zsh/apply_profile.sh.j2\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// loading a pointer succeeds: nothing is read until the template is needed
	st, err := NewShellTOML("", bashDir)
	if err != nil {
		t.Fatal(err)
	}

	got := st.Resolve(st.ApplyProfile)
	if want := filepath.Join(dir, "zsh", "apply_profile.sh.j2"); got != want {
		t.Fatalf("pointer resolved to %q, want %q", got, want)
	}
	if _, err := assets.ReadEmbeddedOrAbsolute(got); err == nil {
		t.Fatal("the sibling zsh dir does not exist, so the read should have failed")
	} else if !strings.Contains(err.Error(), got) {
		t.Errorf("read error %q does not name the resolved path %q", err, got)
	}
}
