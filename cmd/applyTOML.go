/*
Copyright © 2023 mgutz <rwx7@proton.me>
*/
package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/status"
	"github.com/rwx7/homebase/pkg/util"
)

func Symlink(src, dest string) error {
	err := os.RemoveAll(dest)
	if err != nil {
		return err
	}

	err = util.Symlink(src, dest)
	return err
}

// exeName is suffixed to backup files
var exeName string = "apply"

func init() {
	// compute the executable name
	exe, err := os.Executable()
	if err == nil {
		exeName = util.BaseNoExt(exe)
	}
}

func Backup(dest string) error {
	return util.BackupFile(dest, "_"+exeName+"_bak")
}

// isSameSymlink reports whether dest is already a symlink to src. Fast path
// is Lstat+Readlink with a string compare; full EvalSymlinks is only used as
// a fallback for chains/relative targets. Unlike sameRegularFile it never errors
// on a missing dest, so the link loop doesn't abort.
func isSameSymlink(src string, dest string) bool {
	target, err := os.Readlink(dest)
	if err != nil {
		// not a symlink: missing dest means "not same"; a real file/dir
		// falls back to resolved comparison (usually false, cheap enough
		// since it only happens when a backup/overwrite is due anyway)
		if _, statErr := os.Lstat(dest); os.IsNotExist(statErr) {
			return false
		}
		s1, e1 := filepath.EvalSymlinks(src)
		s2, e2 := filepath.EvalSymlinks(dest)
		return e1 == nil && e2 == nil && s1 == s2
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(dest), target)
	}
	if filepath.Clean(target) == filepath.Clean(src) {
		return true
	}
	s1, e1 := filepath.EvalSymlinks(src)
	s2, e2 := filepath.EvalSymlinks(dest)
	return e1 == nil && e2 == nil && s1 == s2
}

// sameRegularFile reports whether src and dest are identical regular files.
// Dirs/symlinks always return false so copy proceeds as before.
func sameRegularFile(src, dest string) bool {
	si, err := os.Stat(src)
	if err != nil || !si.Mode().IsRegular() {
		return false
	}
	di, err := os.Stat(dest)
	if err != nil || !di.Mode().IsRegular() {
		return false
	}
	if si.Size() != di.Size() {
		return false
	}
	sb, err := os.ReadFile(src)
	if err != nil {
		return false
	}
	db, err := os.ReadFile(dest)
	if err != nil {
		return false
	}
	return bytes.Equal(sb, db)
}

func applyLink(moduleTOML *config.ApplyTOML, moduleDir string) error {
	srcDestPairs, err := makePairs(moduleTOML.Links, moduleDir)
	if err != nil {
		return err
	}

	skipped := 0
	for _, sd := range srcDestPairs {
		if isSameSymlink(sd.Src, sd.Dest) {
			skipped++
			continue
		}

		if err := Backup(sd.Dest); err != nil {
			return err
		}
		if err := Symlink(sd.Src, sd.Dest); err != nil {
			return err
		}
	}
	if skipped > 0 {
		status.Debugf("%d links up-to-date, skipping", skipped)
	}

	return nil
}

// makePairs turns one _apply.toml section into src/dest pairs. The values are
// already strings -- config.NewApplyTOML rejected anything else when it read the
// file -- so there is no per-value type decision left to make here, and no way
// for a bad value to reach `apply` only to be skipped by `tidy`.
func makePairs(kv map[string]string, moduleDir string) ([]*util.SrcDest, error) {
	var srcDestPairs []*util.SrcDest

	for dest, src := range kv {
		pairs, err := util.NormalizeSrcAndDest(moduleDir, src, dest)
		if err != nil {
			return nil, err
		}
		srcDestPairs = append(srcDestPairs, pairs...)
	}
	return srcDestPairs, nil
}

func applyCopy(moduleTOML *config.ApplyTOML, moduleDir string) error {
	// build list of files
	srcDestPairs, err := makePairs(moduleTOML.Copies, moduleDir)
	if err != nil {
		return err
	}

	skipped := 0
	for _, sd := range srcDestPairs {
		if sameRegularFile(sd.Src, sd.Dest) {
			skipped++
			continue
		}
		if err := Backup(sd.Dest); err != nil {
			return err
		}
		if err := util.Copy(sd.Src, sd.Dest); err != nil {
			return err
		}
	}
	if skipped > 0 {
		status.Debugf("%d copies up-to-date, skipping", skipped)
	}

	return nil
}

func applyRender(cfg *config.Configuration, moduleTOML *config.ApplyTOML, moduleDir string) error {
	srcDestPairs, err := makePairs(moduleTOML.Renders, moduleDir)
	if err != nil {
		return err
	}

	for _, sd := range srcDestPairs {
		template := util.Untildify(sd.Src)

		text, err := renderTemplate(cfg, filepath.Join(cfg.RepoDir, cfg.GeneratedDir()), template, nil)
		if err != nil {
			return err
		}

		// write to dest
		err = os.WriteFile(sd.Dest, []byte(text), 0o644)
		if err != nil {
			return err
		}
	}

	return nil
}

func applyTOML(cfg *config.Configuration, moduleDir string) error {
	applyTOMLBase := cfg.ShellTOML.Spec(config.ApplyRole).TOML

	applyTOMLPath := filepath.Join(moduleDir, applyTOMLBase)
	// do not error when it doesn't exist
	if _, err := os.Stat(applyTOMLPath); os.IsNotExist(err) {
		fmt.Printf("SKIP `apply --toml`, %s does not exist\n", applyTOMLBase)
		return nil
	}

	// create apply.toml if it doesn't exist
	var err error

	moduleTOML, err := config.NewApplyTOML(applyTOMLPath)
	if err != nil {
		return err
	}

	err = applyRender(cfg, moduleTOML, moduleDir)
	if err != nil {
		return err
	}

	err = applyCopy(moduleTOML, moduleDir)
	if err != nil {
		return err
	}

	err = applyLink(moduleTOML, moduleDir)
	if err != nil {
		return err
	}

	return nil
}
