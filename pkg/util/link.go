package util

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BackupFile backs up a file or directory. If dest exists as a file or dir, a backup is made.
func BackupFile(dest string, suffix string) error {
	// single Lstat covers: missing, symlink, real file/dir
	fi, err := os.Lstat(dest)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		// fall back to Stat-based check for odd errors (e.g. broken symlink
		// reports NotExist via Stat but exists via Lstat)
		if _, statErr := os.Stat(dest); os.IsNotExist(statErr) {
			return nil
		}
		return err
	}

	// symlink target exists so just remove it, no AbsPath/Glob needed
	if fi.Mode()&os.ModeSymlink != 0 {
		return os.Remove(dest)
	}

	var absErr error
	dest, absErr = AbsPath(dest)
	if absErr != nil {
		return absErr
	}

	// keep at most 6 backups
	backupFiles, err := filepath.Glob(dest + ".*" + suffix)
	if err != nil {
		return fmt.Errorf("error globbing backup files: %w", err)
	}
	const maxBackups = 6
	if len(backupFiles) >= maxBackups {
		// sort backup files  in descending order
		sort.Slice(backupFiles, func(i, j int) bool {
			return backupFiles[i] > backupFiles[j]
		})

		// remove the oldest backup files
		for _, file := range backupFiles[maxBackups-1:] {
			// remove the file
			// we ignore the error here, because it may not exist anymore
			// or it may be a directory, which we don't want to remove
			// we also ignore the error if the entry is not a file
			if !ExistsFile(file) {
				continue
			}

			if err := os.Remove(file); err != nil {
				return fmt.Errorf("error removing old backup file %s: %w", file, err)
			}
		}
	}

	// backup a real file
	backupFilename := filepath.Join(filepath.Dir(dest), filepath.Base(dest)+"."+time.Now().Format("20060102150405")+suffix)
	return os.Rename(dest, backupFilename)
}

// Symlink symlinks src as dest. This does not make a backup.
func Symlink(src, dest string) error {
	var err error

	if !Exists(src) {
		return fmt.Errorf("symlink src does not exist: %s", src)
	}

	dest = Untildify(dest)

	// nested sub directories
	err = os.MkdirAll(filepath.Dir(dest), 0o755)
	if err != nil {
		return err
	}

	return os.Symlink(src, dest)
}

type SrcDest struct {
	Src  string
	Dest string
}

// NormalizeSrcAndDest normalizes the src and dest paths.
//
// Note on wd: dest existence is judged against the process working directory, while
// relative src/dest are resolved against `wd` afterwards. Callers pass repo paths
// through Untildify, so in practice they arrive absolute; a relative dest means
// process-relative, not wd-relative. That is what the current callers do, so it is
// kept as-is rather than silently changed -- but a port has to know it.
func NormalizeSrcAndDest(wd, src, dest string) ([]*SrcDest, error) {
	src = os.ExpandEnv(Untildify(src))
	dest = Untildify(dest)

	// SPEC 10.5 rule 3: a dest ending in "/." means "put the file in that directory
	// under its own name". The suffix has to be tested on the pre-Clean string, because
	// filepath.Clean drops the "/.": checking the cleaned path made the rule
	// unreachable and a dotted dest fell through to the "dest must be a file, not a
	// directory" error. A bare "." dest is NOT this form -- it stays rule 5 (pair as-is),
	// which is what the repo's existing `key = "."` link entries rely on.
	isDestDotted := strings.HasSuffix(dest, string(os.PathSeparator)+".")
	dest = filepath.Clean(dest)

	var result []*SrcDest
	isDestDir := ExistsDir(dest)
	before, _, ok := strings.Cut(src, "*")

	if ok {

		if !isDestDir {
			return nil, fmt.Errorf("src uses wildcard '%s', dest must be a directory", src)
		}

		wildcardPrefix := filepath.Join(wd, before)
		matches, err := filepath.Glob(filepath.Join(wd, src))
		if err != nil {
			return nil, fmt.Errorf("globbing '%s': %w", src, err)
		}

		for _, match := range matches {
			suffix := match[len(wildcardPrefix):]
			result = append(result, &SrcDest{Src: match, Dest: filepath.Join(dest, suffix)})
		}
	} else if isDestDotted {
		result = append(result, &SrcDest{Src: filepath.Join(wd, src), Dest: filepath.Join(dest, filepath.Base(src))})
	} else if ExistsFile(filepath.Join(wd, src)) && ExistsDir(dest) {
		return nil, fmt.Errorf("src is a file, dest '%s' must be a file and not a directory; append '/.' to dest to use the src basename", dest)
	} else {
		result = append(result, &SrcDest{Src: src, Dest: dest})
	}

	for _, r := range result {

		src := r.Src
		if !filepath.IsAbs(src) {
			src = filepath.Join(wd, src)
		}
		dest := r.Dest
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(wd, dest)
		}

		r.Src = src
		r.Dest = dest
	}

	return result, nil
}
