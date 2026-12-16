package assets

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed all:_assets
var assets embed.FS

// GetEmbeddedFS returns the embedded filesystem. Paths are prefixed by "_assets/".
func GetEmbeddedFS() embed.FS {
	return assets
}

// Resolve resolves the path within the embedded filesystem.
func Resolve(path string) string {
	return "_assets/" + path
}

// ReadFile reads a file from the embedded filesystem or the local filesystem.
// A path beginning with "@" is embedded; an absolute path is read as given;
// anything else is relative to repoDir, which the caller already resolved
// (tilde-expanded and absolute). The repo dir is a parameter rather than a
// package-level snapshot of $DOTFILES, so a read cannot land on a different repo
// than the run is working on (audit item 8).
//
// An empty repoDir closes the relative branch: a relative path there is a caller
// mistake, and resolving it against the working directory would silently read a
// different file, which is how a template path went wrong once already.
func ReadFile(repoDir, path string) ([]byte, error) {
	// @ indicates embedded FS
	if strings.HasPrefix(path, "@") {
		return assets.ReadFile(Resolve(path[1:]))
	}

	if filepath.IsAbs(path) {
		return os.ReadFile(path)
	}

	if repoDir == "" {
		return nil, fmt.Errorf("reading %q: not an embedded (@...) path, not absolute, and no repo directory given to resolve it against", path)
	}

	return os.ReadFile(filepath.Join(repoDir, path))
}

// ReadEmbeddedOrAbsolute reads a template path that must be either "@"-embedded
// or absolute, which is what shell.toml files name. A relative path is refused
// rather than resolved against CWD.
func ReadEmbeddedOrAbsolute(path string) ([]byte, error) {
	return ReadFile("", path)
}
