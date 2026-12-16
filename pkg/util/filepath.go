package util

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Home returns the home directory "~" expands against: $HOME as it is right
// now, falling back to the OS-specific lookup. It reads the environment per call
// rather than snapshotting it at package init, which is what made a run disagree
// with itself: Configuration.Init resolves $HOME and publishes it for every
// command homebase execs, and an import-time snapshot could then expand "~"
// against a different home than the child would see. It returns "" when there is
// no home to expand against; that is a reportable condition, not a panic in a
// package init (a crontab or systemd session can start with no HOME at all).
func Home() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// Untildify replaces leading "~" with the home directory. A "~" with no home to
// expand against leaves the path alone: substituting an empty string would turn
// "~/x" into "/x", which is a different file in a different directory.
func Untildify(path string) string {
	if !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, "~\\") {
		return path
	}
	home := Home()
	if home == "" {
		return path
	}
	return home + path[1:]
}

// Tildify replaces a leading home directory with "~", for display.
func Tildify(p string) string {
	home := Home()
	if home == "" || !strings.HasPrefix(p, home) {
		return p
	}
	return "~" + p[len(home):]
}

// BaseNoExt returns the base without its extension from the last path segment.
func BaseNoExt(path string) string {
	if path == "" {
		return ""
	}

	base := filepath.Base(path)
	ext := filepath.Ext(path)
	return base[0 : len(base)-len(ext)]
}

func AbsPath(path string) (string, error) {
	return filepath.Abs(Untildify(path))
}

// InsertOSName inserts the name of the OS before extension.
func InsertOSName(path string) string {
	ext := filepath.Ext(path)
	return path[0:len(path)-len(ext)] + "_" + runtime.GOOS + ext
}
