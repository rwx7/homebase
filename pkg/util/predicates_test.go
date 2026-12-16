package util

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPathPredicates pins the three predicates that survive the collapse of the
// duplicated helpers in file.go and link.go. The contract, per kind of path:
//
//	path            Exists  ExistsFile  ExistsDir
//	regular file      t         t          f
//	directory         t         f          t
//	symlink to file   t         t          f   (stat follows the link)
//	dangling symlink  f         f          f   (stat fails)
//	missing           f         f          f
//
// ExistsFile means "exists and is not a directory", so a symlink to a file counts:
// the callers are "can I read/replace this?" checks, and following the link is the
// answer they want. Note this is NOT the same as "is a regular file" -- a device or
// a fifo would also pass. No caller in this repo depends on that distinction today.
func TestPathPredicates(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(regular, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "nope"), dangling); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")

	for _, tc := range []struct {
		name                  string
		path                  string
		exists, file, dirOnly bool
	}{
		{"regular file", regular, true, true, false},
		{"directory", sub, true, false, true},
		{"symlink to file", link, true, true, false},
		{"dangling symlink", dangling, false, false, false},
		{"missing", missing, false, false, false},
	} {
		if got := Exists(tc.path); got != tc.exists {
			t.Errorf("Exists(%s) = %v, want %v", tc.name, got, tc.exists)
		}
		if got := ExistsFile(tc.path); got != tc.file {
			t.Errorf("ExistsFile(%s) = %v, want %v", tc.name, got, tc.file)
		}
		if got := ExistsDir(tc.path); got != tc.dirOnly {
			t.Errorf("ExistsDir(%s) = %v, want %v", tc.name, got, tc.dirOnly)
		}
		// one spelling per question: IsDir and the link.go helpers were aliases
		// that could drift, and have been deleted rather than kept in step
	}
}
