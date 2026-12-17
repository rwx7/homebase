package cmd

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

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

// applyRenames performs each rename, refusing to clobber: it errors when a
// target path already exists. It moves files with `git mv` so the rename stays
// tracked by git, falling back to a plain os.Rename when git cannot move the
// file (not a repo, or untracked).
func applyRenames(repoDir string, renames []renamePlan) error {
	for _, r := range renames {
		if _, err := os.Stat(r.newPath); err == nil {
			return fmt.Errorf("target already exists: %s", r.newPath)
		}
		if res, err := runGit(repoDir, "", "mv", r.oldPath, r.newPath); err == nil && res.rc == 0 {
			continue
		}
		if err := os.Rename(r.oldPath, r.newPath); err != nil {
			return err
		}
	}
	return nil
}

// renameTokens maps each renamed file's old base name to its new base name, for
// use as content-reference tokens.
func renameTokens(renames []renamePlan) map[string]string {
	tokens := make(map[string]string, len(renames))
	for _, r := range renames {
		tokens[filepath.Base(r.oldPath)] = filepath.Base(r.newPath)
	}
	return tokens
}

// replaceTokensInModules replaces each token in every regular text file directly
// inside a module dir. Tokens are applied longest-first and only where the
// surrounding characters are not filename characters, so a renamed name is never
// hit inside a longer one. Files containing a NUL byte are left untouched.
func replaceTokensInModules(repoDir string, tokens map[string]string) error {
	pairs := make([]tokenPair, 0, len(tokens))
	for from, to := range tokens {
		pairs = append(pairs, tokenPair{from, to})
	}
	sort.Slice(pairs, func(i, j int) bool { return len(pairs[i].from) > len(pairs[j].from) })

	for _, module := range moduleDirs(repoDir) {
		moduleDir := filepath.Join(repoDir, module)
		entries, err := os.ReadDir(moduleDir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			filePath := filepath.Join(moduleDir, e.Name())
			info, err := os.Stat(filePath)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				continue
			}
			data, err := os.ReadFile(filePath)
			if err != nil {
				return err
			}
			if bytes.IndexByte(data, 0) >= 0 {
				continue // binary
			}
			text := string(data)
			updated := text
			for _, p := range pairs {
				updated = replaceToken(updated, p.from, p.to)
			}
			if updated != text {
				if err := os.WriteFile(filePath, []byte(updated), info.Mode()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type tokenPair struct{ from, to string }

// replaceToken replaces every occurrence of from in text with to, but only where
// the characters immediately before and after the match are not filename
// characters ([A-Za-z0-9._-]) or are the start/end of the text.
func replaceToken(text, from, to string) string {
	if from == "" {
		return text
	}
	var b strings.Builder
	start := 0
	for {
		idx := strings.Index(text[start:], from)
		if idx < 0 {
			b.WriteString(text[start:])
			break
		}
		matchStart := start + idx
		matchEnd := matchStart + len(from)
		leftOK := matchStart == 0 || !isFilenameChar(text[matchStart-1])
		rightOK := matchEnd == len(text) || !isFilenameChar(text[matchEnd])
		b.WriteString(text[start:matchStart])
		if leftOK && rightOK {
			b.WriteString(to)
		} else {
			b.WriteString(from)
		}
		start = matchEnd
	}
	return b.String()
}

func isFilenameChar(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	case c == '.', c == '_', c == '-':
		return true
	}
	return false
}

// updateShellPrefixes rewrites the prefix line in each on-disk shell.toml to
// newPrefix, appending the key when absent. It edits textually so comments and
// formatting survive.
func updateShellPrefixes(dialects []*config.ShellTOML, newPrefix string) error {
	for _, d := range dialects {
		shellToml := filepath.Join(d.Dir(), "shell.toml")
		data, err := os.ReadFile(shellToml)
		if err != nil {
			return err
		}
		updated := setPrefix(string(data), newPrefix)
		if err := os.WriteFile(shellToml, []byte(updated), 0o644); err != nil {
			return err
		}
	}
	return nil
}

var prefixLineRe = regexp.MustCompile(`^(\s*prefix\s*=\s*)"[^"]*"(.*)$`)

// setPrefix replaces the value of the prefix line, or appends the key when no
// such line exists. All other lines are preserved.
func setPrefix(text, newPrefix string) string {
	trailing := ""
	body := text
	if strings.HasSuffix(body, "\n") {
		trailing = "\n"
		body = body[:len(body)-1]
	}
	lines := strings.Split(body, "\n")
	found := false
	for i, line := range lines {
		if sub := prefixLineRe.FindStringSubmatch(line); sub != nil {
			lines[i] = sub[1] + strconv.Quote(newPrefix) + sub[2]
			found = true
		}
	}
	if !found {
		lines = append(lines, "prefix = "+strconv.Quote(newPrefix))
	}
	return strings.Join(lines, "\n") + trailing
}

// changePrefixCmd renames every homebase-known file from the current prefix to
// a new one, keeping the repo working in one run.
type changePrefixCmd struct {
	*cobra.Command
	config *config.Configuration
	flags  struct {
		dryRun bool
	}
}

func newChangePrefixCmd(parent *cobra.Command, cfg *config.Configuration) error {
	c := &changePrefixCmd{config: cfg}
	cmd := &cobra.Command{
		Use:          "change-prefix <new-prefix>",
		Short:        "Rename every homebase-known file from the current prefix to a new one",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE:         c.runE,
	}
	cmd.Flags().BoolVar(&c.flags.dryRun, "dry-run", false, "print the plan and change nothing")
	parent.AddCommand(cmd)
	return nil
}

func (c *changePrefixCmd) runE(_ *cobra.Command, args []string) error {
	newPrefix := args[0]
	dialects, err := loadShellDialects(c.config.TemplatesDir)
	if err != nil {
		return err
	}
	current, err := currentPrefix(dialects)
	if err != nil {
		return err
	}
	if err := validateNewPrefix(newPrefix, current); err != nil {
		return err
	}
	renames, err := enumerateRenames(c.config.RepoDir, dialects, current, newPrefix)
	if err != nil {
		return err
	}
	tokens := renameTokens(renames)

	if c.flags.dryRun {
		for _, r := range renames {
			fmt.Printf("would rename %s -> %s\n", r.oldPath, r.newPath)
		}
		fmt.Printf("would set prefix %q -> %q\n", current, newPrefix)
		for _, w := range scanStaleRefs(c.config.RepoDir, tokens) {
			fmt.Printf("warning: %s\n", w)
		}
		return nil
	}

	if err := applyRenames(c.config.RepoDir, renames); err != nil {
		return err
	}
	if err := replaceTokensInModules(c.config.RepoDir, tokens); err != nil {
		return err
	}
	if err := updateShellPrefixes(dialects, newPrefix); err != nil {
		return err
	}

	for _, r := range renames {
		fmt.Printf("rename %s -> %s\n", r.oldPath, r.newPath)
	}
	fmt.Printf("prefix %q -> %q\n", current, newPrefix)
	fmt.Printf("%d file(s) renamed\n", len(renames))
	for _, w := range scanStaleRefs(c.config.RepoDir, tokens) {
		fmt.Printf("warning: %s still references an old name\n", w)
	}
	listRootLeftAlone(c.config.RepoDir, current)
	fmt.Println("run `homebase apply` to regenerate .generated/")
	return nil
}

// listRootLeftAlone names root-level entries whose name carries the old prefix.
// They are not module files, so the command leaves them alone and says so.
func listRootLeftAlone(repoDir, oldPrefix string) {
	entries, err := os.ReadDir(repoDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), oldPrefix) {
			fmt.Printf("left alone: %s (root-level, not a module file)\n", e.Name())
		}
	}
}

// scanStaleRefs reports files that still contain an old-prefix token but are not
// edited by the command: repo-root regular files and module files nested in
// subdirectories. Immediate module files are excluded because
// replaceTokensInModules rewrites them, so they are not stale. Paths with a
// .git, .generated or dot segment are skipped. Returns "path: token" lines.
func scanStaleRefs(repoDir string, tokens map[string]string) []string {
	var warnings []string
	if entries, err := os.ReadDir(repoDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				warnings = append(warnings, scanFileForTokens(filepath.Join(repoDir, e.Name()), tokens)...)
			}
		}
	}
	for _, module := range moduleDirs(repoDir) {
		moduleDir := filepath.Join(repoDir, module)
		filepath.WalkDir(moduleDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != moduleDir {
					name := d.Name()
					if name == ".git" || name == ".generated" || strings.HasPrefix(name, ".") {
						return fs.SkipDir
					}
				}
				return nil
			}
			if filepath.Dir(p) == moduleDir {
				return nil // immediate file: rewritten, not stale
			}
			warnings = append(warnings, scanFileForTokens(p, tokens)...)
			return nil
		})
	}
	sort.Strings(warnings)
	return warnings
}

// scanFileForTokens returns "path: token" for each token present in the file.
// Binary files (a NUL byte) are skipped.
func scanFileForTokens(path string, tokens map[string]string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil
	}
	text := string(data)
	var found []string
	for token := range tokens {
		if containsToken(text, token) {
			found = append(found, fmt.Sprintf("%s: %s", path, token))
		}
	}
	return found
}

// containsToken reports whether token occurs in text as a whole filename token,
// using the same boundary rule as replaceToken.
func containsToken(text, token string) bool {
	if token == "" {
		return false
	}
	start := 0
	for {
		idx := strings.Index(text[start:], token)
		if idx < 0 {
			return false
		}
		matchStart := start + idx
		matchEnd := matchStart + len(token)
		leftOK := matchStart == 0 || !isFilenameChar(text[matchStart-1])
		rightOK := matchEnd == len(text) || !isFilenameChar(text[matchEnd])
		if leftOK && rightOK {
			return true
		}
		start = matchEnd
	}
}
