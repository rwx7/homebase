package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Role is a module script kind: what homebase does with a module file.
type Role string

// The roles homebase knows. A role's file name comes from shell.toml's
// [module_templates], so a repo may rename them, but not add a kind.
const (
	ApplyRole      Role = "apply"
	EnvRole        Role = "env"
	ConfigRole     Role = "config"
	CompletionRole Role = "completion"
	// EnabledRole is the scaffold `add-to --scripts enabled` copies, and the name
	// it records in _apply.toml. It is not a discovered role.
	EnabledRole Role = "enabled_script"
)

// discoveryRoles is the order discovery walks roles in, and the set a module's
// Scripts map is keyed by. EnabledRole is intentionally absent from this list:
// see ShellTOML.Spec.
var discoveryRoles = []Role{ApplyRole, EnvRole, ConfigRole, CompletionRole}

type (
	// Script is one discovered module file and the load slot it claims.
	Script struct {
		Module   string
		Name     string
		Path     string
		Priority int
	}

	// Scripts is one module's own files, per role, each list sorted by
	// (slot, lowercased path). Keyed by role rather than by field, so a role is
	// data: no switch to update when one is added or renamed.
	Scripts map[Role][]Script

	// RoleScript is a discovered file plus the module's resolved state. Rows
	// are read fresh on every call, so a DisableModules override shows up.
	RoleScript struct {
		Script
		Enabled        bool
		DisabledReason string
		ExplicitApply  bool
		// Shells is the owning module's normalized shells, so a consumer reading
		// one row can ask the same question it asks of a module. It is the value a
		// generated script tests against the shells that script serves.
		Shells []string
	}

	Module struct {
		ApplyTOML *ApplyTOML
		Name      string
		Enabled   bool
		// Shells is the normalized list of shells this module belongs to: never
		// empty, [AllShells] for a module that named none, and otherwise the names
		// it wrote. It is the value the generated scripts decide from.
		Shells []string
		// DisabledReason is the explainable answer for a disabled module.
		DisabledReason string
		Path           string

		// ScriptShadowed says an enabled key sits above an enabled_script, so
		// the script is not running. Nothing else may derive it.
		ScriptShadowed bool

		// Scripts holds the module's own files per role, ordered by their
		// [priority] slots.
		Scripts Scripts
	}

	// Profile is a list of modules, plus what discovery has to say about the
	// shells they name.
	Profile struct {
		Modules []*Module
		RepoDir string
		// UnknownShells names the shells modules declared that homebase has no
		// templates for. They are legal and exclude nothing here, but a module
		// naming one is invisible in every run this homebase can build, so the
		// fact has to reach a person somewhere. Empty when homebase was given no
		// list of shells to work from: no list, no opinion.
		UnknownShells []string
	}
)

// sortBySlot orders rows in place by slot, tie-breaking on the lowercased path.
// It reads both row types through one key function, so a module's own files and
// a whole role's rows share one order.
func sortBySlot[T any](rows []T, slot func(T) (int, string)) []T {
	slices.SortFunc(rows, func(a, b T) int {
		aSlot, aPath := slot(a)
		bSlot, bPath := slot(b)
		if aSlot != bSlot {
			return aSlot - bSlot
		}
		return strings.Compare(strings.ToLower(aPath), strings.ToLower(bPath))
	})
	return rows
}

func scriptSlot(s Script) (int, string)   { return s.Priority, s.Path }
func roleSlot(r RoleScript) (int, string) { return r.Priority, r.Path }

// Files returns a module's discovered files for one role.
func (s Scripts) Files(role Role) []Script { return s[role] }

// all returns every discovered file, which is what a [priority] key is checked
// against.
func (s Scripts) all() []Script {
	var files []Script
	for _, role := range discoveryRoles {
		files = append(files, s[role]...)
	}
	return files
}

func (m *Module) files(role Role) []Script { return m.Scripts[role] }

// enableState is a module's resolved answer to "does it run", plus why not.
type enableState struct {
	Enabled        bool
	DisabledReason string
	ScriptShadowed bool
}

// resolveEnable answers whether a module runs, from _apply.toml. Presence
// decides who answers: a present enabled key is the whole answer and the enable
// script is not run at all, because a subprocess per module per startup is the
// cost the metadata is there to avoid.
func resolveEnable(moduleDir, applyFileFormat string, at *ApplyTOML) (enableState, error) {
	state := enableState{Enabled: true}
	if at == nil {
		return state, nil
	}

	// The metadata is validated before the short-circuit, so a typo is an error
	// on a disabled module too.
	if at.EnabledScript != "" {
		if filepath.Base(at.EnabledScript) != at.EnabledScript {
			return state, fmt.Errorf("module %s: enabled_script %q must be a plain file name inside the module directory", moduleDir, at.EnabledScript)
		}
		info, err := os.Stat(filepath.Join(moduleDir, at.EnabledScript))
		if err != nil {
			return state, fmt.Errorf("module %s: enabled_script %q: %w", moduleDir, at.EnabledScript, err)
		}
		if info.IsDir() {
			return state, fmt.Errorf("module %s: enabled_script %q is a directory", moduleDir, at.EnabledScript)
		}
	}

	if at.Enabled != nil {
		state.Enabled = *at.Enabled
		state.ScriptShadowed = at.EnabledScript != ""
		if !*at.Enabled {
			state.DisabledReason = fmt.Sprintf("enabled = %v in _apply.toml", *at.Enabled)
		}
		return state, nil
	}

	if at.EnabledScript == "" {
		return state, nil
	}

	// The enable script runs through the apply dialect (D3): a fish/pwsh module dir still
	// has a bash _enabled.sh, and a pwsh dir on Windows has _enabled.ps1.
	command := SplitFormatArg(applyFileFormat, filepath.Join(moduleDir, at.EnabledScript))
	switch err := runCommand(moduleDir, command); {
	case err == nil:
		return state, nil
	default:
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			state.DisabledReason = fmt.Sprintf("enabled_script exited %d", exit.ExitCode())
		} else {
			// A script that cannot run at all is never silently "on".
			state.DisabledReason = fmt.Sprintf("enabled_script failed: %v", err)
		}
		state.Enabled = false
		return state, nil
	}
}

// NewProfile discovers every module of repoDir, whatever shells they name.
// Discovery holds no shell decision at all: `known` is the list of shell names
// homebase has templates for, used only to report UnknownShells. A module tagged
// for a shell this run does not build still gets its rows, with its Shells on
// them, because the generated scripts are what decide whether to include it.
func NewProfile(shell *ShellTOML, repoDir string, defaultPriority int, known []string) (*Profile, error) {
	profile := Profile{RepoDir: repoDir}

	applyTOMLBase := shell.Spec(ApplyRole).TOML

	// find immediate sub directory of dotfilesDir
	dirs, err := os.ReadDir(repoDir)
	if err != nil {
		return nil, err
	}

	var modules []string
	for _, dir := range dirs {
		if dir.IsDir() {
			modules = append(modules, dir.Name())
		}
	}

	for _, module := range modules {
		moduleDir := filepath.Join(repoDir, module)

		// module is not considered if it starts with an underscore or dot
		if module[0] == '_' || module[0] == '.' {
			continue
		}

		// check if apply.toml file exist in module dir, before the scripts: the
		// metadata says which slot each file claims and whether to run at all.
		var applyTOML *ApplyTOML
		if _, err := os.Stat(filepath.Join(moduleDir, applyTOMLBase)); err == nil {
			applyTOML, err = NewApplyTOML(filepath.Join(moduleDir, applyTOMLBase))
			if err != nil {
				return nil, err
			}
		}

		// The shells declaration was validated when this module's _apply.toml was
		// parsed, on every machine that parses it, not only on the one whose shell
		// reads it today. What is left here is the run's warning list, built from
		// every module in the tree, foreign ones included.
		var declared []string
		if applyTOML != nil {
			declared = applyTOML.Shells()
		}
		profile.UnknownShells = append(profile.UnknownShells, unknownShells(known, declared)...)

		state, err := resolveEnable(moduleDir, shell.ApplyFileFormat, applyTOML)
		if err != nil {
			return nil, err
		}
		enabled := state.Enabled
		disabledReason := state.DisabledReason

		var priority map[string]int
		if applyTOML != nil {
			priority = applyTOML.Priority
		}

		// The four roles are discovered by the same rule: one glob, every file
		// taking its slot from [priority] or from the repo default.
		//
		// The module directory is listed once for all four roles. Four globs is four
		// reads of the same directory, which measured 1.17ms of the 1.75ms a
		// 30-module profile cost without enable scripts; one listing plus a name match
		// measured 0.195ms. os.ReadDir returns names sorted, which is what Glob
		// returns, so the load order is unchanged.
		var entries []string
		if listed, err := os.ReadDir(moduleDir); err == nil {
			for _, entry := range listed {
				entries = append(entries, entry.Name())
			}
		}

		scripts := Scripts{}
		for _, role := range shell.Roles() {
			// A dialect that declares no template for a role writes no such file, so
			// the role is simply absent. Skipping it is not decoration: with an empty
			// base name the discovery glob degrades to "<moduleDir>/*<ext>", which
			// matches every module file and files it under a role that has no output.
			base := shell.Spec(role).Out
			scripts[role] = nil
			if base == "" {
				continue
			}

			files, err := resolveRoleScripts(moduleDir, entries, module, base, priority, defaultPriority)
			if err != nil {
				return nil, err
			}

			// A module applied only through its toml has that toml as its single
			// apply row at the default slot. A [priority] entry naming the toml
			// is rejected below: the way to a slot is an apply script that runs
			// `homebase apply --toml .`.
			if role == ApplyRole && len(files) == 0 && applyTOML != nil {
				files = []Script{{
					Module:   module,
					Name:     applyTOMLBase,
					Path:     filepath.Join(moduleDir, applyTOMLBase),
					Priority: defaultPriority,
				}}
			}

			scripts[role] = files
		}

		// The metadata is validated even on a disabled module, so a typo shows
		// up before the module is ever switched on.
		if err := validatePriority(moduleDir, applyTOMLBase, scripts.all(), priority); err != nil {
			return nil, err
		}

		// A module with nothing to load is switched off with its reason said, and
		// the generated script prints that reason instead of leaving a hole.
		if len(scripts.all()) == 0 && applyTOML == nil {
			enabled = false
			disabledReason = "module does not contain any homebase scripts"
		}

		profile.Modules = append(profile.Modules, &Module{
			ApplyTOML:      applyTOML,
			Name:           module,
			Shells:         NormalizeShells(declared),
			Enabled:        enabled,
			DisabledReason: disabledReason,
			Path:           moduleDir,
			ScriptShadowed: state.ScriptShadowed,
			Scripts:        scripts,
		})
	}

	// One name however many modules declared it, so whoever prints this does not
	// repeat "fish" once per module.
	slices.Sort(profile.UnknownShells)
	profile.UnknownShells = slices.Compact(profile.UnknownShells)

	return &profile, nil
}

// resolveRoleScripts returns a module's files for one role's base name, each
// with the slot it claims in [priority] or the repo default, in load order. Any
// number of files is legal: one role script and ten of them use the same rule.
// names is the module directory's listing, which one caller makes once and hands
// to every role; the match is the single-segment pattern the glob used.
func resolveRoleScripts(moduleDir string, names []string, module, base string, priority map[string]int, defaultPriority int) ([]Script, error) {
	ext := filepath.Ext(base)
	baseNoExt := strings.TrimSuffix(base, ext)
	pattern := baseNoExt + "*" + ext

	var files []Script
	for _, name := range names {
		ok, err := path.Match(pattern, name)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}

		match := filepath.Join(moduleDir, name)
		// A directory that looks like a role script is not one.
		if info, err := os.Stat(match); err == nil && info.IsDir() {
			continue
		}

		slot, ok := priority[name]
		if !ok {
			slot = defaultPriority
		}

		files = append(files, Script{
			Module:   module,
			Name:     name,
			Path:     match,
			Priority: slot,
		})
	}

	return sortBySlot(files, scriptSlot), nil
}

// validatePriority rejects the [priority] keys that name nothing real, so a typo
// cannot sit in a module unnoticed. Keys stay inside the module directory. A key
// naming a file that exists but is not a script of *this* shell is fine: one
// module table serves every shell the repo generates loaders for, and atuin's
// `_completion-100.zsh` slot is simply unused by a bash profile.
func validatePriority(moduleDir, applyTOMLBase string, files []Script, priority map[string]int) error {
	if len(priority) == 0 {
		return nil
	}

	known := make(map[string]struct{}, len(files))
	for _, file := range files {
		known[file.Name] = struct{}{}
	}

	// Map iteration is random, so the keys are sorted to give the same error on
	// every run for a module holding two typos.
	keys := make([]string, 0, len(priority))
	for key := range priority {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	for _, key := range keys {
		if filepath.Base(key) != key {
			return fmt.Errorf("%s: [priority] key %q is not a plain file name, keys must stay inside the module directory", moduleDir, key)
		}
		if key == applyTOMLBase {
			return fmt.Errorf("%s: [priority] key %q names the module toml, give it a slot with an apply script running `homebase apply --toml .`", moduleDir, key)
		}
		if _, ok := known[key]; !ok {
			if _, err := os.Stat(filepath.Join(moduleDir, key)); err != nil {
				return fmt.Errorf("%s: [priority] key %q matches no module script of this module", moduleDir, key)
			}
		}
	}

	return nil
}

// RoleScripts returns every module's files for one role, ordered across
// modules. only restricts the result to those module names (nil means all).
func (p *Profile) RoleScripts(role Role, only []string) []RoleScript {
	var rows []RoleScript

	for _, module := range p.Modules {
		if only != nil && !slices.Contains(only, module.Name) {
			continue
		}
		for _, file := range module.files(role) {
			rows = append(rows, RoleScript{
				Script:         file,
				Enabled:        module.Enabled,
				DisabledReason: module.DisabledReason,
				ExplicitApply:  module.ApplyTOML != nil && module.ApplyTOML.ExplicitApply,
				Shells:         module.Shells,
			})
		}
	}

	return sortBySlot(rows, roleSlot)
}

// UnmatchedShells names the modules this run can generate nothing for: one whose
// shells match none of the shells it builds. ALL matches everything, and every
// other name matches exactly, so "Zsh" is not zsh and a module tagged for it
// belongs to no shell. Each entry reads "module=shell,shell", because a warning
// that cannot point at a directory is a puzzle. nil means nothing is unmatched.
//
// A module naming a shell homebase has no templates for anywhere is left out of
// that list: Profile.UnknownShells already reports it, and that is the bigger
// fact, so a mis-typed shell name costs one warning rather than two.
func (p *Profile) UnmatchedShells(built []string) []string {
	if p == nil {
		return nil
	}

	have := make(map[string]struct{}, len(built))
	for _, name := range built {
		have[name] = struct{}{}
	}

	reported := make(map[string]struct{}, len(p.UnknownShells))
	for _, name := range p.UnknownShells {
		reported[name] = struct{}{}
	}

	var unmatched []string
	for _, module := range p.Modules {
		// An empty list is the documented default spelled wrong: it means every
		// shell, the same as [ALL].
		matched := len(module.Shells) == 0
		for _, want := range module.Shells {
			if _, ok := reported[want]; ok {
				// UnknownShells already names this module: one warning per module
				matched = true
				break
			}
			if _, ok := have[want]; ok || IsAllShells(want) {
				matched = true
				break
			}
		}
		if !matched {
			unmatched = append(unmatched, module.Name+"="+strings.Join(module.Shells, ","))
		}
	}
	return unmatched
}

// DisableModules switches modules off after discovery, outranking whatever a
// module's own metadata answered.
func (p *Profile) DisableModules(modules []string, reason string) {
	for _, name := range modules {
		for _, module := range p.Modules {
			if module.Name == name {
				module.Enabled = false
				module.DisabledReason = reason
			}
		}
	}
}

func (p *Profile) GetModule(name string) *Module {
	if p == nil {
		return nil
	}
	for _, module := range p.Modules {
		if module.Name == name {
			return module
		}
	}
	return nil
}

// runCommand runs an argv built by SplitFormatArg, so a path holding a space is
// one argument rather than two words of a command line.
func runCommand(wd string, argv []string) error {
	if len(argv) == 0 {
		return fmt.Errorf("empty command")
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = wd

	// Run returns 0 on success, else error
	return cmd.Run()
}
