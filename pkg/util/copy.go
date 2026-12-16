package util

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Copy copies a file, dir tree, or symlink from src to dest.
// Dirs merge into an existing dest; files overwrite; symlinks are
// replicated shallow (as symlinks). Identical regular files are skipped.
func Copy(src, dest string) error {
	return copyPath(src, dest, false, 0)
}

// CopyL is like Copy but follows symlinks (copies contents).
func CopyL(src, dest string) error {
	return copyPath(src, dest, true, 0)
}

// CopyFS copies a file or dir tree from FS src to dest on disk,
// adding 0644 to every mode (used for embedded skeletons).
func CopyFS(fsys fs.FS, src, dest string) error {
	return copyFromFS(fsys, src, dest)
}

func copyPath(src, dest string, deep bool, addPerm os.FileMode) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}

	if fi.Mode()&os.ModeSymlink != 0 {
		if !deep {
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			target, err := os.Readlink(src)
			if err != nil {
				return err
			}
			return os.Symlink(target, dest)
		}
		resolved := src
		if target, err := os.Readlink(src); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(src), target)
			}
			resolved = target
		}
		return copyPath(resolved, dest, deep, addPerm)
	}

	if fi.IsDir() {
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(dest, fi.Mode()|addPerm); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyPath(
				filepath.Join(src, e.Name()),
				filepath.Join(dest, e.Name()),
				deep, addPerm,
			); err != nil {
				return err
			}
		}
		return nil
	}

	if fi.Mode().IsRegular() {
		return copyFile(src, dest, fi, addPerm)
	}

	return fmt.Errorf("unsupported file type: %s", src)
}

func copyFile(src, dest string, srcInfo os.FileInfo, addPerm os.FileMode) error {
	if di, err := os.Stat(dest); err == nil && di.Mode().IsRegular() &&
		di.Size() == srcInfo.Size() {
		sb, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		db, err := os.ReadFile(dest)
		if err == nil && bytes.Equal(sb, db) {
			return nil // shortcut: identical, keep dest mtime
		}
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}

	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()

	w, err := os.Create(dest)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}

	return os.Chmod(dest, srcInfo.Mode()|addPerm)
}

func copyFromFS(fsys fs.FS, src, dest string) error {
	const addPerm = 0o644

	info, err := fs.Stat(fsys, src)
	if err != nil {
		return err
	}

	if info.IsDir() {
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(dest, info.Mode()|addPerm); err != nil {
			return err
		}
		entries, err := fs.ReadDir(fsys, src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyFromFS(fsys,
				filepath.Join(src, e.Name()),
				filepath.Join(dest, e.Name()),
			); err != nil {
				return err
			}
		}
		return nil
	}

	r, err := fsys.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()

	if di, err := os.Stat(dest); err == nil && di.Mode().IsRegular() &&
		di.Size() == info.Size() {
		sb, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		db, err := os.ReadFile(dest)
		if err == nil && bytes.Equal(sb, db) {
			return nil
		}
		return writeStream(bytes.NewReader(sb), dest, info.Mode()|addPerm)
	}

	return writeStream(r, dest, info.Mode()|addPerm)
}

func writeStream(r io.Reader, dest string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	w, err := os.Create(dest)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return os.Chmod(dest, mode)
}
