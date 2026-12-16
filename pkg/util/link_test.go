package util

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNormalizeSrcAndDestBranches pins every branch of NormalizeSrcAndDest,
// the one place where the collapsed path predicates decide user-visible behaviour:
// which source goes to which destination, and when a link is refused outright.
// Nothing else exercises this function, so a predicate that changed meaning under
// the merge would have been silently invisible.
func TestNormalizeSrcAndDestBranches(t *testing.T) {
	wd := t.TempDir()
	// NormalizeSrcAndDest resolves its own dest existence checks against the process
	// working directory, while src/dest paths are treated as relative to `wd` only
	// later. They have to be the same directory for the branches below to mean what
	// they say -- hence t.Chdir. See RUST-PORT-AUDIT.md, side findings.
	t.Chdir(wd) // Go 1.24+
	srcFile := filepath.Join(wd, "config.zsh")
	if err := os.WriteFile(srcFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wd, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "dir", "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "dir", "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	destDir := filepath.Join(wd, "dest-dir")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("file into a directory is refused", func(t *testing.T) {
		// the branch that used to read isFile(src) && isDirectory(dest)
		_, err := NormalizeSrcAndDest(wd, "config.zsh", "dest-dir")
		if err == nil {
			t.Fatal("want an error when a file src is linked into a directory dest")
		}
		if !strings.Contains(err.Error(), "must be a file and not a directory") {
			t.Errorf("unexpected error: %v", err)
		}
		// the hint must name the form that actually works. It used to say "use '.'",
		// which is rule 5 (pair as-is) and can never trigger rule 3.
		if !strings.Contains(err.Error(), "append '/.' to dest") {
			t.Errorf("error hint does not name the /. form: %v", err)
		}
	})

	t.Run("file to an explicit file dest", func(t *testing.T) {
		got, err := NormalizeSrcAndDest(wd, "config.zsh", filepath.Join(wd, "out.zsh"))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Src != srcFile || got[0].Dest != filepath.Join(wd, "out.zsh") {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("a /. dest means src basename in that dir (SPEC 10.5 rule 3)", func(t *testing.T) {
		// The check ran on the filepath.Clean'd dest, which drops the "/.", so this
		// branch could never fire and a dotted dest fell through to the file-into-dir
		// error instead. Fixed by testing the suffix before Clean.
		got, err := NormalizeSrcAndDest(wd, "config.zsh", "dest-dir/.")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Src != srcFile ||
			got[0].Dest != filepath.Join(wd, "dest-dir", "config.zsh") {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("a bare . dest pairs as-is (SPEC 10.5 rule 5)", func(t *testing.T) {
		// The repo's live link entries use `key = "."` (e.g. mango). Rule 3 is only
		// the "/." form, so a bare "." must keep meaning the dest itself -- expanding
		// it to ./basename would break those entries.
		got, err := NormalizeSrcAndDest(wd, "dir", ".")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Src != filepath.Join(wd, "dir") || got[0].Dest != wd {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("wildcard expands into dest dir", func(t *testing.T) {
		got, err := NormalizeSrcAndDest(wd, "dir/*", "dest-dir")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("want 2 matches, got %d: %+v", len(got), got)
		}
		for i, name := range []string{"a.txt", "b.txt"} {
			want := filepath.Join(wd, "dest-dir", name)
			if got[i].Dest != want {
				t.Errorf("match %d: dest = %q, want %q", i, got[i].Dest, want)
			}
		}
	})

	t.Run("wildcard into a non-directory dest is refused", func(t *testing.T) {
		if _, err := NormalizeSrcAndDest(wd, "dir/*", filepath.Join(wd, "out.txt")); err == nil {
			t.Fatal("want an error for wildcard src with a non-directory dest")
		}
	})
}

// TestSymlinkFollowsPredicates pins what Symlink accepts as a source. The old
// isFileOrDir helper meant "regular file or directory"; it is now Exists, which also
// passes for other non-directory stat results. A symlink to a real file must stay
// accepted -- that is the case the two spellings agreed on, and the one add-to relies
// on when a repo entry is itself a link.
func TestSymlinkFollowsPredicates(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if err := Symlink(link, filepath.Join(dir, "in-repo.txt")); err != nil {
		t.Errorf("Symlink refused a symlink source: %v", err)
	}
	fi, err := os.Lstat(filepath.Join(dir, "in-repo.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("want a symlink in the repo, got mode %v", fi.Mode())
	}

	if err := Symlink(filepath.Join(dir, "missing.txt"), filepath.Join(dir, "never.txt")); err == nil {
		t.Error("Symlink accepted a source that does not exist")
	}
}
