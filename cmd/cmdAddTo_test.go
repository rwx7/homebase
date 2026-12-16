package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveAddToDefault(t *testing.T) {
	module, srcFiles, subPath, err := resolveAddTo("", []string{"foobar", "some-dir"})
	if err != nil {
		t.Fatal(err)
	}
	if module != "foobar" || subPath != "" || len(srcFiles) != 1 || srcFiles[0] != "some-dir" {
		t.Fatalf("got (%q, %v, %q), want (foobar, [some-dir], \"\")", module, srcFiles, subPath)
	}
}

func TestResolveAddToAsAlias(t *testing.T) {
	module, _, subPath, err := resolveAddTo("config", []string{"foobar", "some-dir"})
	if err != nil {
		t.Fatal(err)
	}
	if module != "foobar" || subPath != "config" {
		t.Fatalf("got (%q, %q), want (foobar, config)", module, subPath)
	}
}

func TestResolveAddToAsSingleSource(t *testing.T) {
	if _, _, _, err := resolveAddTo("config", []string{"foobar", "a", "b"}); err == nil {
		t.Fatal("expected error for --as with multiple sources")
	}
}

func TestResolveAddToAsRejectsEscape(t *testing.T) {
	if _, _, _, err := resolveAddTo("../evil", []string{"foobar", "a"}); err == nil {
		t.Fatal("expected error for --as escaping the module")
	}
}

func TestResolveAddToAsDotRequiresDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "some-file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := resolveAddTo(".", []string{"foobar", file}); err == nil {
		t.Fatal("expected error for --as . with a file")
	}
}

func TestResolveAddToTrailingSlashIsModuleRoot(t *testing.T) {
	src := filepath.Join(t.TempDir(), "umbriel")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}

	module, srcFiles, subPath, err := resolveAddTo("", []string{"foobar", src + "/"})
	if err != nil {
		t.Fatal(err)
	}
	if module != "foobar" || subPath != "." || len(srcFiles) != 1 {
		t.Fatalf("got (%q, %v, %q), want (foobar, [%s/], .)", module, srcFiles, subPath, src)
	}
}

func TestResolveAddToNoTrailingSlashIsSubdir(t *testing.T) {
	// same-name directory without a slash keeps the default subdir behavior
	src := filepath.Join(t.TempDir(), "umbriel")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}

	_, _, subPath, err := resolveAddTo("", []string{"umbriel", src})
	if err != nil {
		t.Fatal(err)
	}
	if subPath != "" {
		t.Fatalf("subPath = %q, want \"\" without a trailing slash", subPath)
	}
}

func TestResolveAddToTrailingSlashRequiresDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "some-file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, _, err := resolveAddTo("", []string{"foobar", file + "/"}); err == nil {
		t.Fatal("expected error for a file with a trailing slash")
	}
}
