package config

import (
	"fmt"
	"strings"
)

// AllShells is the word a shells list uses to say every shell, in a module's
// _apply.toml and in homebase.toml alike, and the value --shell takes to say do
// not narrow. It is spelled in letters rather than as a glob on purpose: a bare
// * on a command line is expanded by the caller's shell, so homebase would never
// see it, and a * that survives in a config file cannot be told from a typo.
const AllShells = "ALL"

// IsAllShells reports whether a --shell value asks for every shell rather than
// naming one. The spelling is case-insensitive; anything else, a glob included,
// is a shell name and must name a shell homebase can find.
func IsAllShells(name string) bool {
	return strings.EqualFold(name, AllShells)
}

// NormalizeShells turns the shells a module declares into the single form every
// consumer reads: a non-empty list in which ["ALL"] means every shell and any
// other list means exactly those shells, in the order written, deduplicated.
// An absent list means every shell, and AllShells anywhere in a list makes the
// whole list every shell, so a reader may test the first element and a template
// may ask one question of it.
//
// What a person wrote is validated before this runs, in validateShells: a value
// that cannot mean what it says is an error there rather than something
// normalization quietly repairs.
func NormalizeShells(declared []string) []string {
	kept := make([]string, 0, len(declared))
	seen := make(map[string]struct{}, len(declared))

	for _, name := range declared {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if strings.EqualFold(name, AllShells) {
			return []string{AllShells}
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		kept = append(kept, name)
	}

	if len(kept) == 0 {
		return []string{AllShells}
	}
	return kept
}

// unknownShells lists the names of declared that homebase has no templates for,
// in declared order. With no known list there is no opinion to warn about, and
// AllShells is an intent rather than a missing install.
func unknownShells(known, declared []string) []string {
	if len(known) == 0 {
		return nil
	}

	have := make(map[string]struct{}, len(known))
	for _, name := range known {
		have[name] = struct{}{}
	}

	var unknown []string
	for _, name := range declared {
		if IsAllShells(name) {
			continue
		}
		if _, ok := have[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	return unknown
}

// validateShells rejects the shells declarations that cannot mean what they
// say. A shell homebase has no templates for is not one of them: it parses, it
// matches no shell this homebase can build, and the run says so in a warning,
// because a repo is synced onto machines that do have that shell.
func validateShells(moduleDir string, declared []string) error {
	if declared == nil {
		return nil
	}

	// An empty list is a question a module has no answer to. Disabling is the
	// enabled key's job, and reading "no entries" as "belongs nowhere" would
	// make a stray comma silently uninstall a module.
	if len(declared) == 0 {
		return fmt.Errorf("%s: shells is empty; drop the key for every shell, name the shells this module belongs to, or disable it with the enabled key", moduleDir)
	}

	for _, name := range declared {
		if defect, tail := moduleShellDefect(name); defect != "" {
			return fmt.Errorf("%s: shells entry %q %s%s", moduleDir, name, defect, tail)
		}
	}

	return nil
}

// moduleShellDefect is validateShells' answer for one entry, kept word-for-word
// with what owners read in their module's error today: the defect, and the tail
// that names the fix in module words.
func moduleShellDefect(name string) (defect, tail string) {
	switch d, fix := shellDefect(name); d {
	case "is a glob, not a shell":
		return d, "; " + fix + ", or name the shells this module belongs to"
	case "is blank":
		return d, ", every entry must name a shell"
	default:
		return d, "; " + fix
	}
}

// shellDefect is the shape check both shell vocabularies share: what is wrong
// with one name, and the fix to write in its place. "" means the entry is a
// well-formed shell name, known or not — knowledge is not shape, and a name
// homebase has no templates for stays legal in a repo synced onto machines that
// do.
func shellDefect(name string) (defect, fix string) {
	// A glob is not a shell word: the caller's shell expands it before homebase
	// sees it, and a * that does survive into a config file cannot be told from a
	// typo, so it is refused rather than guessed at.
	if name == "*" {
		return "is a glob, not a shell", fmt.Sprintf("write %q for every shell", AllShells)
	}

	if strings.TrimSpace(name) == "" {
		return "is blank", "every entry must name a shell"
	}

	// A name carrying a separator is a path, and a shell entry is a single shell
	// name, so this is a mis-typed key rather than a shell.
	if strings.ContainsAny(name, `/\`) {
		return "is not a shell name", fmt.Sprintf("entries are single names such as %q", "zsh")
	}

	return "", ""
}

// validateConfigShells applies the same shape rules to homebase.toml's own
// shells list. The repo key deserves them at least as much as a module's does:
// a blank entry here is not one module loading in the wrong shell, it is the
// name a whole run resolves its dialect from, and unchecked it reaches the
// filesystem as a path with nothing in it.
func validateConfigShells(path string, entries []string) error {
	for _, name := range entries {
		if defect, fix := shellDefect(name); defect != "" {
			return fmt.Errorf("%s: shells entry %q %s; name the shell dirs to build output for, or write %s for every shell homebase has templates for", path, name, defect, fix)
		}
	}
	return nil
}

// validateConfigShellName checks homebase.toml's default_shell. An empty value
// is the unset answer, not a blank entry, so it is not a shape problem: it is
// the code floor's turn.
func validateConfigShellName(path, key, name string) error {
	if name == "" {
		return nil
	}
	if problem, fix := shellDefect(name); problem != "" {
		return fmt.Errorf("%s: %s %q %s; %s", path, key, name, problem, fix)
	}
	return nil
}
