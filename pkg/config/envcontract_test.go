package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The environment this process hands its children is an interface, not an
// implementation detail: the generated loader, every module's apply script and
// any configured template renderer are separate processes, and the only channel
// to them is os.Environ(). They read $DOTFILES (or whatever variable
// HOMEBASE_VAR names) for the repo and $HOME for the tilde. A crontab-style run
// starts with neither set, so a homebase that does not write them hands every
// script an empty repo path and each module then looks missing.
//
// These tests pin that contract, because the fix for audit item 8 removes
// import-time environment writes and it is easy to remove the ones that matter.

func TestInitPublishesTheRepoDirUnderTheConfiguredName(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", repo)

	cfg := &Configuration{}
	if err := cfg.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	wantVar := "DOTFILES"
	if got := os.Getenv("HOMEBASE_VAR"); got != wantVar {
		t.Errorf("HOMEBASE_VAR = %q, want %q: children read it to find the repo variable", got, wantVar)
	}
	if got := os.Getenv(wantVar); got != cfg.RepoDir {
		t.Errorf("$%s = %q, want the resolved repo dir %q", wantVar, got, cfg.RepoDir)
	}
	if !filepath.IsAbs(cfg.RepoDir) {
		t.Errorf("RepoDir = %q, want an absolute path", cfg.RepoDir)
	}
	if got := os.Getenv("HOME"); got != cfg.HomeDir {
		t.Errorf("$HOME = %q, want the resolved home %q: apply scripts expand ~ from it", got, cfg.HomeDir)
	}
}

// HOMEBASE_VAR names the variable holding the repo path, so one person can keep
// several repos. Whatever name that is, the process environment must carry it,
// and a "~" in its value must reach children expanded: a script cannot expand a
// tilde on its own.
func TestInitPublishesAnAlternateRepoVariable(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "dots")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("HOMEBASE_VAR", "MY_DOTS")
	t.Setenv("MY_DOTS", "~/dots")
	t.Setenv("DOTFILES", "/should/not/be/used")

	cfg := &Configuration{}
	if err := cfg.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	if got := os.Getenv("HOMEBASE_VAR"); got != "MY_DOTS" {
		t.Errorf("HOMEBASE_VAR = %q, want MY_DOTS", got)
	}
	got := os.Getenv("MY_DOTS")
	if got != cfg.RepoDir {
		t.Errorf("$MY_DOTS = %q, want the resolved repo dir %q", got, cfg.RepoDir)
	}
	if !filepath.IsAbs(got) || strings.HasPrefix(got, "~") {
		t.Errorf("$MY_DOTS = %q, want an absolute expanded path", got)
	}
}

// A repo path naming nothing is a normal user error (an unset DOTFILES falls
// back to ~/.dotfiles, which may not exist), and it must reach the caller as an
// error: an exit inside the constructor skips deferred cleanup, which is where
// the lock file and any t.TempDir teardown are held.
func TestInitReportsAMissingRepoDirAsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", missing)

	cfg := &Configuration{}
	err := cfg.Init()
	if err == nil {
		t.Fatalf("Init over %q = nil, want an error naming the variable and the path", missing)
	}
	msg := err.Error()
	for _, want := range []string{"DOTFILES", missing} {
		if !strings.Contains(msg, want) {
			t.Errorf("Init error %q does not mention %q", msg, want)
		}
	}
}

// The default is the same for every reader: one variable name, one fallback
// path. A struct tag cannot name a constant, so this test is what keeps the
// tags above and the resolver honest.
func TestEnvTagDefaultsMatchTheResolver(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", "")

	env := ResolveRepoEnv()
	if env.Var != HomebaseVarDefault {
		t.Errorf("resolved variable = %q, want the tag default %q", env.Var, HomebaseVarDefault)
	}
	want := filepath.Join(os.Getenv("HOME"), "dotfiles")
	if env.RepoDir != want {
		t.Errorf("resolved repo dir = %q, want the default expanded from HOME: %q", env.RepoDir, want)
	}

	// A struct tag cannot name a constant, so the tag list and the resolver are
	// kept honest here rather than by construction.
	field, ok := reflect.TypeOf(Configuration{}).FieldByName("HomebaseVar")
	if !ok {
		t.Fatal("Configuration has no HomebaseVar field to read its tag from")
	}
	if got := field.Tag.Get("envDefault"); got != HomebaseVarDefault {
		t.Errorf("`HOMEBASE_VAR` tag default = %q, want the resolver's %q", got, HomebaseVarDefault)
	}
}

// The pointer file is the source of truth: when it names a dir, it beats the
// environment variable, so a stale DOTFILES in a shell's rc cannot override the
// dir the user last chose with `homebase use`.
func TestPointerBeatsEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", "/from/env")
	if err := os.MkdirAll(filepath.Dir(PointerPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PointerPath(), []byte("/from/pointer"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := ResolveRepoEnv()
	if env.RepoDir != "/from/pointer" {
		t.Errorf("RepoDir = %q, want the pointer to beat the env", env.RepoDir)
	}
}
