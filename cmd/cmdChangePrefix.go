package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rwx7/homebase/pkg/config"
)

// loadShellDialects returns one ShellTOML per subdirectory of templatesDir that
// holds a shell.toml. It errors when none exist: a repo with no on-disk
// shell.toml has no prefix homebase can read or change.
func loadShellDialects(templatesDir string) ([]*config.ShellTOML, error) {
	entries, err := os.ReadDir(templatesDir)
	if err != nil {
		return nil, err
	}
	var dialects []*config.ShellTOML
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(templatesDir, entry.Name())
		if _, err := os.Stat(filepath.Join(dir, "shell.toml")); err != nil {
			continue
		}
		shell, err := config.NewShellTOML("", dir)
		if err != nil {
			return nil, err
		}
		dialects = append(dialects, shell)
	}
	if len(dialects) == 0 {
		return nil, fmt.Errorf("no shell.toml found under %s; a prefix lives in .homebase/<shell>/shell.toml", templatesDir)
	}
	return dialects, nil
}

// currentPrefix returns the prefix every dialect agrees on. When they disagree
// "the current prefix" is undefined, so it errors naming the shells.
func currentPrefix(dialects []*config.ShellTOML) (string, error) {
	if len(dialects) == 0 {
		return "", fmt.Errorf("no shell dialects to read a prefix from")
	}
	shared := dialects[0].Prefix
	for _, d := range dialects[1:] {
		if d.Prefix != shared {
			return "", fmt.Errorf("shells disagree on the prefix: %s uses %q, %s uses %q; set them all to the same prefix first",
				filepath.Base(dialects[0].Dir()), shared, filepath.Base(d.Dir()), d.Prefix)
		}
	}
	return shared, nil
}

// validateNewPrefix rejects a prefix that is empty, contains a glob
// metacharacter or a slash (the prefix is matched in file names), or is already
// the current one.
func validateNewPrefix(newPrefix, currentPrefix string) error {
	if newPrefix == "" {
		return fmt.Errorf("the new prefix is empty")
	}
	if strings.ContainsAny(newPrefix, "*?[") {
		return fmt.Errorf("new prefix %q contains a glob metacharacter (*, ?, [); the prefix is matched in file names", newPrefix)
	}
	if strings.Contains(newPrefix, "/") {
		return fmt.Errorf("new prefix %q contains a slash", newPrefix)
	}
	if newPrefix == currentPrefix {
		return fmt.Errorf("new prefix %q is the current prefix", newPrefix)
	}
	return nil
}
