package assets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ReadFile's repo directory is a parameter, not a package-level snapshot of
// $DOTFILES. These are the four cases that decision is making: the caller's
// resolved repo is the only thing a relative template path can be read against,
// and a caller that has no repo must say so instead of silently reading whatever
// the working directory happens to hold.
func TestReadFileResolvesRelativeAgainstTheCallersRepo(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "tpl.sh"), []byte("from the repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A same-named file in the working directory is the trap: a read that fell
	// back to CWD would succeed with the wrong bytes.
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.WriteFile("tpl.sh", []byte("from the working directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	b, err := ReadFile(repo, "tpl.sh")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(b) != "from the repo\n" {
		t.Errorf("read %q, want the file under the caller's repo dir", b)
	}
}

func TestReadFileRefusesARelativePathWithNoRepo(t *testing.T) {
	_, err := ReadFile("", "tpl.sh")
	if err == nil {
		t.Fatal("ReadFile with no repo dir read a relative path; want an error naming the path")
	}
	if !strings.Contains(err.Error(), "tpl.sh") {
		t.Errorf("error %q does not name the path it refused", err)
	}
}

func TestReadFileEmbeddedAndAbsoluteIgnoreTheRepoDir(t *testing.T) {
	b, err := ReadFile("/no/such/repo", "@shell_templates/bash/shell.toml")
	if err != nil {
		t.Fatalf("embedded read: %v", err)
	}
	if !strings.Contains(string(b), "load_profile") {
		t.Errorf("embedded shell.toml does not declare load_profile, got:\n%s", b)
	}

	abs := filepath.Join(t.TempDir(), "abs.sh")
	if err := os.WriteFile(abs, []byte("abs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err = ReadFile("/no/such/repo", abs)
	if err != nil {
		t.Fatalf("absolute read: %v", err)
	}
	if string(b) != "abs\n" {
		t.Errorf("absolute read = %q, want the file at that path", b)
	}
}
