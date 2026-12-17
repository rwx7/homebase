package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPointerPath(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	want := "/home/u/.config/homebase/dotfiles"
	if got := PointerPath(); got != want {
		t.Errorf("PointerPath = %q, want %q", got, want)
	}
}

func TestWriteThenReadPointer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(os.Getenv("HOME"), "dots")
	if err := WritePointer(dir); err != nil {
		t.Fatalf("WritePointer: %v", err)
	}
	got, ok := ReadPointer()
	if !ok || got != dir {
		t.Errorf("ReadPointer = %q,%v; want %q,true", got, ok, dir)
	}
}

func TestReadPointerTrimsNewline(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Dir(PointerPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PointerPath(), []byte("/lab/dots\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadPointer()
	if !ok || got != "/lab/dots" {
		t.Errorf("ReadPointer = %q,%v; want %q,true (newline trimmed)", got, ok, "/lab/dots")
	}
}

func TestReadPointerMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if got, ok := ReadPointer(); ok || got != "" {
		t.Errorf("ReadPointer on missing = %q,%v; want %q,false", got, ok, "")
	}
}

func TestReadPointerEmpty(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Dir(PointerPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PointerPath(), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadPointer(); ok || got != "" {
		t.Errorf("ReadPointer on zero-byte = %q,%v; want %q,false", got, ok, "")
	}
}
