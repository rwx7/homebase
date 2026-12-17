package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/rwx7/homebase/pkg/util"
)

// PointerPath is the pointer file: the single source of truth for the active
// dotfiles dir. It holds one absolute path.
func PointerPath() string {
	return filepath.Join(util.Home(), ".config", "homebase", "dotfiles")
}

// ReadPointer returns the active dotfiles dir recorded in the pointer file.
// It reports false when the pointer is missing or zero-byte, so callers fall
// back instead of resolving an empty dir. The stored path is trimmed of
// surrounding whitespace, including a trailing newline.
func ReadPointer() (string, bool) {
	b, err := os.ReadFile(PointerPath())
	if err != nil {
		return "", false
	}
	dir := strings.TrimSpace(string(b))
	if dir == "" {
		return "", false
	}
	return dir, true
}

// WritePointer records dir as the active dotfiles dir, creating the pointer's
// parent directories. dir must already be absolute.
func WritePointer(dir string) error {
	if err := os.MkdirAll(filepath.Dir(PointerPath()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(PointerPath(), []byte(dir), 0o644)
}
