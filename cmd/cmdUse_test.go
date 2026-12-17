package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rwx7/homebase/internal/assets"
	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/util"
)

// seedRepo copies the bash skeleton into dir so homebase can read it as a repo:
// the skeleton carries homebase.toml and selects the embedded bash templates.
func seedRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := util.CopyFS(assets.GetEmbeddedFS(), assets.Resolve("skeletons/bash"), dir); err != nil {
		t.Fatal(err)
	}
}

func TestUseWritesAbsolutePointer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "lab", "dots")
	seedRepo(t, dir)
	if err := Run([]string{"use", "~/lab/dots"}); err != nil {
		t.Fatalf("use: %v", err)
	}
	got, ok := config.ReadPointer()
	if !ok || got != dir {
		t.Errorf("pointer = %q,%v; want absolute %q,true", got, ok, dir)
	}
}

func TestUseMissingDirErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	missing := filepath.Join(os.Getenv("HOME"), "nope")
	err := Run([]string{"use", missing})
	if err == nil {
		t.Fatal("use over a missing dir = nil; want an error, nothing written")
	}
	if _, ok := config.ReadPointer(); ok {
		t.Error("use over a missing dir wrote a pointer; want nothing written")
	}
}

// TestUseDirWithoutHomebaseTomlWritesNothing: a dir that exists but carries no
// homebase.toml is not a repo. use must reject it before the pointer is written,
// so a bad dir never strands the pointer at itself.
func TestUseDirWithoutHomebaseTomlWritesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "notarepo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"use", dir}); err == nil {
		t.Fatal("use over a dir with no homebase.toml = nil; want an error")
	}
	if _, ok := config.ReadPointer(); ok {
		t.Error("use over a non-repo wrote a pointer; want nothing written")
	}
}
