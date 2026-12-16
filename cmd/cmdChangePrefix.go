package cmd

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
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

// renamePlan is one file rename: oldPath -> newPath.
type renamePlan struct {
	oldPath string
	newPath string
}

// moduleDirs returns the immediate subdirectories of repoDir that discovery
// treats as modules: names not starting with "_" or ".". Sorted for determinism.
func moduleDirs(repoDir string) []string {
	entries, err := os.ReadDir(repoDir)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		dirs = append(dirs, name)
	}
	return dirs
}

// enumerateRenames lists every homebase-known file under every module that would
// change from oldPrefix to newPrefix: role scripts matched per dialect, each
// module's apply toml, and any enabled_script whose name carries the old prefix.
// It mirrors discovery's matching rules without running enable checks.
func enumerateRenames(repoDir string, dialects []*config.ShellTOML, oldPrefix, newPrefix string) ([]renamePlan, error) {
	roleBases := sortedKeys(roleBaseSet(dialects))
	tomlBases := sortedKeys(tomlBaseSet(dialects))

	var renames []renamePlan
	seen := map[string]bool{}
	add := func(oldPath, newPath string) {
		if seen[oldPath] {
			return
		}
		seen[oldPath] = true
		renames = append(renames, renamePlan{oldPath: oldPath, newPath: newPath})
	}

	for _, module := range moduleDirs(repoDir) {
		moduleDir := filepath.Join(repoDir, module)
		entries, err := os.ReadDir(moduleDir)
		if err != nil {
			return nil, err
		}

		for _, base := range roleBases {
			ext := filepath.Ext(base)
			pattern := strings.TrimSuffix(base, ext) + "*" + ext
			for _, e := range entries {
				name := e.Name()
				ok, err := path.Match(pattern, name)
				if err != nil {
					return nil, err
				}
				if !ok || e.IsDir() || !strings.HasPrefix(name, oldPrefix) {
					continue
				}
				add(filepath.Join(moduleDir, name), filepath.Join(moduleDir, newPrefix+name[len(oldPrefix):]))
			}
		}

		for _, tomlBase := range tomlBases {
			tomlPath := filepath.Join(moduleDir, tomlBase)
			if _, err := os.Stat(tomlPath); err != nil {
				continue
			}
			if strings.HasPrefix(tomlBase, oldPrefix) {
				add(tomlPath, filepath.Join(moduleDir, newPrefix+tomlBase[len(oldPrefix):]))
			}
			at, err := config.NewApplyTOML(tomlPath)
			if err != nil {
				return nil, err
			}
			if es := at.EnabledScript; es != "" && strings.HasPrefix(es, oldPrefix) {
				esPath := filepath.Join(moduleDir, es)
				if info, err := os.Stat(esPath); err == nil && !info.IsDir() {
					add(esPath, filepath.Join(moduleDir, newPrefix+es[len(oldPrefix):]))
				}
			}
		}
	}
	return renames, nil
}

// roleBaseSet collects the prefixed role output names every dialect declares.
func roleBaseSet(dialects []*config.ShellTOML) map[string]bool {
	bases := map[string]bool{}
	for _, d := range dialects {
		for _, role := range d.Roles() {
			if out := d.Spec(role).Out; out != "" {
				bases[out] = true
			}
		}
	}
	return bases
}

// tomlBaseSet collects the apply-toml file names every dialect declares.
func tomlBaseSet(dialects []*config.ShellTOML) map[string]bool {
	bases := map[string]bool{}
	for _, d := range dialects {
		if toml := d.Spec(config.ApplyRole).TOML; toml != "" {
			bases[toml] = true
		}
	}
	return bases
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
