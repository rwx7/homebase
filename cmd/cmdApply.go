/*
Copyright © 2023 NAME HERE <EMAIL ADDRESS>
*/
package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/envmap"
	"github.com/rwx7/homebase/pkg/status"
	"github.com/rwx7/homebase/pkg/util"
)

var ErrNoModulesFound = fmt.Errorf("no modules found")

type (
	Message struct {
		Name string   `json:"name"`
		Wd   string   `json:"wd"`
		Args []string `json:"args"`
	}

	ModuleScript struct {
		Name string `json:"name"`
		// Enabled is the module's resolved answer, and DisabledReason says why
		// it is off. A disabled module keeps its row so the template can say so.
		Enabled        bool   `json:"enabled"`
		DisabledReason string `json:"disabled_reason"`
		ExplicitApply  bool   `json:"explicit_apply"`
		Script         string `json:"script"`
		// Shells is the module's own list as authored and normalized, so a module
		// that names nothing says ["ALL"]. It says what the module wants; the
		// script-level Shells says what this file serves, and a template needs both
		// to decide whether to include the module.
		Shells []string `json:"shells"`
		// Priority is the load slot this row sits at: the file's entry in its
		// module's _apply.toml [priority] table, or the configured
		// default_file_priority when that table names no entry for the file. It is the
		// number the profile sorted the rows by, so a reader of the meta file can see
		// why a row sits where it does -- including a disabled module, which never
		// reaches the generated script and so has no slot visible anywhere else.
		Priority int `json:"priority"`
	}

	ModuleGroup struct {
		Modules     []*ModuleScript `json:"modules"`
		Description string          `json:"description"`
	}

	TemplateParam struct {
		ModuleGroups []*ModuleGroup `json:"module_groups"`
		// EnvModules is the apply pass's env rows. The apply profile concatenates
		// them into the one env file every loader sources, and it filters them by
		// the same test it filters everything else with, so the list is decided in
		// one place rather than in two that can disagree. A loader leaves it empty:
		// a loader sources the file, it does not write it.
		EnvModules []*ModuleScript `json:"env_modules"`
		// Shells are the shells this one script stands for: the one shell a loader
		// is written for, or every shell the run builds for the module apply pass.
		// A row's own Shells says which shells a module wants; intersecting the two
		// is what a template does to decide inclusion. AllShells here says the script
		// stands for every shell, which is what naming modules explicitly means.
		Shells []string `json:"shells"`
		// DefaultFilePriority is the slot unprioritized module files load at,
		// so the generated scripts can name the number they actually used. No tag
		// carries omitempty: every key is written every time, which is what lets a
		// template default a row's shells instead of guarding every access.
		DefaultFilePriority int    `json:"default_file_priority"`
		// Prefix is the dialect's homebase file prefix (shell.toml), so a template
		// can match role file names without hardcoding one dialect's spelling.
		Prefix       string `json:"prefix"`
		HomebaseVar  string `json:"homebase_var"`
		RepoDir      string `json:"repo_dir"`
		GeneratedDir string `json:"generated_dir"`
	}

	// applyGroup is one module apply pass: one generated profile standing for
	// every shell whose shell.toml writes the same apply output name. The pass is
	// chosen by that output name rather than by the load dialect, because the body
	// that runs the module scripts is the same bash script either way, and two
	// passes would apply every module twice.
	applyGroup struct {
		// Output is the apply slot's file name, the dedup key.
		Output string
		// Shell is the first listed shell whose shell.toml produces that output.
		// Its templates and profile render the pass. "" means the run resolved its
		// dialect from the template dir homebase.toml names outright.
		Shell string
		// Shells are every shell the pass stands for, in run order: the shells a
		// template tests each module's declaration against.
		Shells []string
		// Dir is where the profile lands under generated_dir: "" for the flat path
		// every existing repo uses, otherwise the representing shell's own
		// directory, because two profiles cannot share one file name. applyGroups
		// fills it so the pass itself never has to re-walk the shells.
		Dir string
	}

	applyCmd struct {
		config *config.Configuration
		flags  struct {
			isDryRun        bool
			isTOML          bool
			explicitModules []string
			ignoreModules   []string
			env             []string
		}
		// env is the parsed -e/--env list. It is kept apart from the raw flag so
		// the KEY=VALUE parsing happens once, before any script runs, and a
		// malformed assignment fails the run instead of reaching exec.
		env envmap.EnvMap
	}
)

func newApplyCmd(parent *cobra.Command, cfg *config.Configuration) error {
	ac := &applyCmd{config: cfg}

	// Registration only declares the command and its flags. The IPC pipes are
	// opened by an apply run (startSession), never here: building the command tree
	// has no business leaving fds behind for `homebase info`, `tidy` or `modules`,
	// nor handing FD 3/FD 4 to every git and renderer subprocess they spawn.
	cmd := &cobra.Command{
		Use:   "apply [module...]",
		Short: "Apply runs apply.sh in specific or all modules",
		RunE:  ac.runE,
	}

	cmd.Flags().BoolVar(&ac.flags.isDryRun, "dry-run", false, "dry run")
	cmd.Flags().BoolVar(&ac.flags.isTOML, "toml", false, "applies the apply.toml file")
	cmd.Flags().StringSliceVar(&ac.flags.ignoreModules, "ignore", []string{}, "modules to explicitly ignore")
	cmd.Flags().StringArrayVarP(&ac.flags.env, "env", "e", nil, "set an environment variable for apply scripts (KEY=VALUE, repeatable)")
	parent.AddCommand(cmd)
	return nil
}

// runApply runs the full apply pass against cfg — the apply `homebase apply`
// ends in once the pointer resolves the repo, reused by `homebase use` after it
// writes the pointer. There is no flag surface: a plain apply, no explicit
// modules, no --env, no dry run.
func runApply(cfg *config.Configuration) error {
	ac := &applyCmd{config: cfg}
	return ac.applyPass()
}

// parseEnvAssignments turns repeated -e/--env values into the environment
// overrides an apply script gets. Each value is KEY=VALUE and the last assignment
// for a key wins, which is what makes `-e MODE=a -e MODE=b` predictable. An empty
// value is allowed; an empty or missing key is not, because it would reach
// exec.Cmd as an unnamed variable.
func parseEnvAssignments(values []string) (envmap.EnvMap, error) {
	if len(values) == 0 {
		return nil, nil
	}

	env := make(envmap.EnvMap, len(values))
	for _, value := range values {
		key, val, ok := strings.Cut(value, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("invalid --env %q: want KEY=VALUE", value)
		}
		env[key] = val
	}
	return env, nil
}

func (ac *applyCmd) runE(cmd *cobra.Command, args []string) error {
	flags := &ac.flags

	env, envErr := parseEnvAssignments(flags.env)
	if envErr != nil {
		return envErr
	}
	ac.env = env

	if len(args) > 0 {
		flags.explicitModules = args
	}

	if flags.isTOML {
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		return ac.tomlIPC(dir, args)
	}

	return ac.applyPass()
}

// applyPass is the full apply: shell selection, module validation, shell loaders
// and each group's apply.sh. runE drives it after the flags are parsed; runApply
// drives it for callers with no flag surface, like `homebase use`.
func (ac *applyCmd) applyPass() error {
	flags := &ac.flags

	// Full apply needs the module profile (scan + ignore scripts); the
	// --toml fast path above deliberately skips it. The dialect the pass runs in
	// is DialectShell (--shell, else the configured template dir, else the first
	// shell of the run's list), so module-name validation and --ignore resolve
	// against the same profile the module apply pass will use.
	if err := ac.config.SelectShell(ac.config.DialectShell()); err != nil {
		return err
	}

	// fail fast on a mistyped module name instead of silently applying nothing
	for _, name := range flags.explicitModules {
		if ac.config.Profile.GetModule(name) == nil {
			return fmt.Errorf("module not found: %s", name)
		}
	}

	if unknown := ac.config.Profile.UnknownShells; len(unknown) > 0 {
		// Named with the modules that named them, because "fish" alone does not
		// tell a person which directory to look in.
		status.Warn(fmt.Sprintf("no shell templates for %s: modules declaring it load in no run this homebase can build: %s",
			strings.Join(unknown, " "), unknownShellModules(ac.config.Profile, unknown)))
	}

	// A module tagged for a shell this run does not build appears in no output
	// homebase can generate, which is how a mis-typed shell name would otherwise
	// uninstall a module in silence.
	if unmatched := ac.config.Profile.UnmatchedShells(ac.config.SelectedShells()); len(unmatched) > 0 {
		status.Warn(fmt.Sprintf("no shell this run builds serves these modules, so they are in no generated file: %s. "+
			"Write %q in a module's shells to mean every shell, or name a shell this run builds (shells = [%s]).",
			strings.Join(unmatched, " "), config.AllShells, strings.Join(ac.config.SelectedShells(), ", ")))
	}

	// stated once for the whole run: a profile built later (one per shell) picks
	// the list up in LoadProfile rather than needing it re-applied
	ac.config.SetIgnoredModules(ac.flags.ignoreModules)

	// shell loader should always be ALL modules
	// NOTE: we build the shell loader here, cuz the apply script zcompiles all *.zsh files
	_, err := ac.buildShellLoaders()
	if err != nil {
		return err
	}

	// One apply pass per apply output name: zsh and bash both write _apply.sh, so
	// a run building both applies its modules once, and the pass speaks for both
	// shells. A shell whose apply slot writes a different name (a future
	// apply.fish) cannot share it, because the body that runs the scripts is what
	// the pass is.
	groups, err := ac.applyGroups()
	if err != nil {
		return err
	}

	// The apply pass is the only thing that talks to module scripts, so its pipes
	// and listener start here and die with the run. The write end of the request
	// pipe goes to the script as FD 3 and the ack pipe's read end as FD 4, so each
	// `apply --toml` completes in sequence during its module's apply instead of
	// racing ahead fire-and-forget. They open on the first pass that will actually
	// execute, so a dry run -- which executes nothing -- never opens a pipe.
	var sess *applySession
	// In a closure, not `defer sess.close()`: a deferred method call binds its
	// receiver when the defer runs, which here is while sess is still nil, so the
	// session the loop opens would never be closed.
	defer func() { sess.close() }() // nil-safe, for a run that never reached a pass

	for _, group := range groups {
		// SelectShell pairs a shell's templates with the profile discovered
		// through them, which is what the pass renders and discovers rows with.
		if err := ac.config.SelectShell(group.Shell); err != nil {
			return err
		}
		filename, err := ac.buildModulesApplyer(group)
		if err != nil {
			return err
		}
		// A dry run writes nothing, so there is nothing to execute.
		if filename == "" {
			continue
		}
		if sess == nil {
			if sess, err = ac.startSession(); err != nil {
				return err
			}
		}
		if err := RunApplyProfile(ac.config, sess, filename); err != nil {
			return err
		}
	}

	return nil
}

// The apply profile talks to the parent over FD 3 so `apply --toml` does not
// spawn a Go process per module. The parent applies each request and writes one
// ack line back over FD 4, which keeps `apply --toml` calls in module order.
// unknownShellModules names the modules that declared a shell homebase has no
// templates for, as "module=shell", so a warning points at a directory.
func unknownShellModules(p *config.Profile, unknown []string) string {
	wanted := make(map[string]bool, len(unknown))
	for _, name := range unknown {
		wanted[name] = true
	}

	var modules []string
	for _, m := range p.Modules {
		for _, declared := range m.Shells {
			if wanted[declared] {
				modules = append(modules, m.Name+"="+declared)
				break
			}
		}
	}
	return strings.Join(modules, " ")
}

// applyGroups groups the shells this run builds into one module apply pass per
// distinct apply output name, in the order the shells are listed. A repo that
// names its template dir outright (DialectShell "") declared one dialect and one
// body for the whole run, so it is one pass whatever its shells list says.
//
// Walking the shells swaps the loaded shell and profile, so the run's own dialect
// is restored on the way out: the loaders were already built, and what follows is
// the apply pass.
func (ac *applyCmd) applyGroups() ([]applyGroup, error) {
	if ac.config.DialectShell() == "" {
		output := ac.config.ShellTOML.Spec(config.ApplyRole).Out
		return []applyGroup{{Output: output, Shell: "", Shells: ac.config.SelectedShells()}}, nil
	}

	var groups []applyGroup
	index := map[string]int{}
	for _, name := range ac.config.SelectedShells() {
		if err := ac.config.SelectShell(name); err != nil {
			return nil, err
		}
		output := ac.config.ShellTOML.Spec(config.ApplyRole).Out
		if i, ok := index[output]; ok {
			groups[i].Shells = append(groups[i].Shells, name)
			continue
		}
		// The first pass keeps the flat path every existing repo already has; a
		// second one cannot share that file name, so it lands under its own
		// shell's directory.
		dir := ""
		if len(groups) > 0 {
			dir = name
		}
		index[output] = len(groups)
		groups = append(groups, applyGroup{Output: output, Shell: name, Shells: []string{name}, Dir: dir})
	}

	if err := ac.config.SelectShell(ac.config.DialectShell()); err != nil {
		return nil, err
	}
	return groups, nil
}

// buildModulesApplyer renders one apply pass: the group's templates and profile,
// already loaded by the caller's SelectShell(group.Shell), and the group's shells
// in meta, which is what the template tests each module's declaration against.
func (ac *applyCmd) buildModulesApplyer(group applyGroup) (string, error) {
	shell := ac.config.ShellTOML
	flags := &ac.flags

	// The profile resolves the apply rows, in the order [priority] gives them
	// across modules; a module's toml is already its own row when it has no
	// apply script, and never a row when it has one.
	scriptRows := ac.config.Profile.RoleScripts(config.ApplyRole, flags.explicitModules)

	// The env rows travel with the apply pass because that pass writes the one
	// env file every loader sources. They travel as rows, not as a pre-filtered
	// list of paths, so the filter is the template's and there is only one.
	envRows := []*ModuleScript{}
	for _, row := range ac.config.Profile.RoleScripts(config.EnvRole, nil) {
		envRows = append(envRows, &ModuleScript{
			Name:           row.Module,
			Script:         row.Name,
			Enabled:        row.Enabled,
			DisabledReason: row.DisabledReason,
			Shells:         row.Shells,
			Priority:       row.Priority,
		})
	}

	modules := ModuleGroup{
		Description: "module apply scripts discovered by 'homebase apply'",
		Modules:     []*ModuleScript{},
	}

	for _, row := range scriptRows {
		modules.Modules = append(modules.Modules, &ModuleScript{
			Name:   row.Module,
			Script: row.Name,
			// Naming a module is the user asking for it, so ExplicitApply only
			// means "this one waits" when homebase picked the modules itself.
			Enabled:        row.Enabled,
			DisabledReason: row.DisabledReason,
			ExplicitApply:  row.ExplicitApply && flags.explicitModules == nil,
			Shells:         row.Shells,
			Priority:       row.Priority,
		})
	}

	template := shell.Resolve(shell.ApplyProfile)
	filename := stripRendererExt(filepath.Base(template), ac.config.HomebaseTOML.TemplateRenderers)

	// write single module into its own file for diagnostics
	if len(flags.explicitModules) > 1 {
		filename = strings.Replace(filename, "_profile", "_adhoc", 1)
	}

	// The shells this one script stands for. Naming modules is the user asking
	// for those modules whatever their tags say, so that pass stands for every
	// shell; otherwise it stands for the shells this group deduped, which are the
	// shells the run builds output for.
	served := group.Shells
	if flags.explicitModules != nil {
		served = []string{config.AllShells}
	}

	// One group means today's flat path; a second and later group writes under its
	// representing shell's own directory.
	genDir := filepath.Join(ac.config.RepoDir, ac.config.GeneratedDir())
	if group.Dir != "" {
		genDir = filepath.Join(genDir, group.Dir)
	}

	data := &TemplateParam{
		ModuleGroups:        []*ModuleGroup{&modules},
		EnvModules:          envRows,
		Shells:              served,
		DefaultFilePriority: ac.config.HomebaseTOML.DefaultFilePriority,
		Prefix:              ac.config.ShellTOML.Prefix,
		HomebaseVar:         ac.config.HomebaseVar,
		RepoDir:             ac.config.RepoDir,
		GeneratedDir:        ac.config.GeneratedDir(),
	}
	wsp := &writeScriptParams{
		Config:   ac.config,
		GenDir:   genDir,
		IsDryRun: flags.isDryRun,
		Template: template,
		Base:     util.InsertOSName(filename),
		Data:     data,
	}
	return writeDotshellScript(wsp)
}

// buildShellLoaders writes one loader per selected shell. Discovery is
// dialect-dependent (_config.zsh and _config.bash are different roles), so each
// shell gets its own profile; afterwards the config is left on DialectShell,
// which is the shell the module apply pass runs under. The shells list only
// chooses which loaders get written, so that shell may be outside the list.
func (ac *applyCmd) buildShellLoaders() ([]string, error) {
	var written []string

	for _, name := range ac.config.SelectedShells() {
		// One loader, one shell. The profile hands over every module whatever its
		// shells say, and the loader's template leaves out the ones this shell does
		// not serve, naming each in a comment.
		if err := ac.config.SelectShell(name); err != nil {
			return nil, err
		}
		script, err := ac.buildShellLoader(name)
		if err != nil {
			return nil, err
		}
		written = append(written, script)
	}

	if err := ac.config.SelectShell(ac.config.DialectShell()); err != nil {
		return nil, err
	}
	return written, nil
}

func (ac *applyCmd) buildShellLoader(shellName string) (string, error) {
	flags := &ac.flags

	// A loader serves the one shell it is named for. The single unnamed caller is
	// `apply --toml`: one module's script, no loader name of its own, and an empty
	// name in meta would be a shell no template can match, so it reports the
	// shells the run stands for instead.
	served := []string{shellName}
	if shellName == "" {
		served = ac.config.SelectedShells()
	}

	param := TemplateParam{
		ModuleGroups:        make([]*ModuleGroup, 3),
		EnvModules:          nil, // a loader sources the env file, it never writes it
		Shells:              served,
		DefaultFilePriority: ac.config.HomebaseTOML.DefaultFilePriority,
		Prefix:              ac.config.ShellTOML.Prefix,
		HomebaseVar:         ac.config.HomebaseVar,
		RepoDir:             ac.config.RepoDir,
		GeneratedDir:        ac.config.GeneratedDir(),
	}

	shell := ac.config.ShellTOML

	scriptRoles := []config.Role{config.EnvRole, config.ConfigRole, config.CompletionRole}

	descriptions := []string{"set environment variables", "configure", "auto-completion"}

	for i, role := range scriptRoles {
		// The profile resolves the order across modules; the loader never
		// re-globs the repo, so it can never disagree with discovery.
		modules := ModuleGroup{
			Description: descriptions[i],
			Modules:     []*ModuleScript{},
		}

		for _, row := range ac.config.Profile.RoleScripts(role, nil) {
			if !row.Enabled {
				continue
			}
			modules.Modules = append(modules.Modules, &ModuleScript{
				Name:     row.Module,
				Script:   row.Name,
				Enabled:  row.Enabled,
				Shells:   row.Shells,
				Priority: row.Priority,
			})
		}

		param.ModuleGroups[i] = &modules
	}

	template := shell.Resolve(shell.LoadProfile)
	filename := stripRendererExt(filepath.Base(template), ac.config.HomebaseTOML.TemplateRenderers)

	// one dir per loader: a repo that generates loaders for several shells
	// must not have them overwrite each other
	genDir := filepath.Join(ac.config.RepoDir, ac.config.GeneratedDir(), ac.config.LoaderSubdir(shellName))
	wsp := &writeScriptParams{
		Config:   ac.config,
		GenDir:   genDir,
		IsDryRun: flags.isDryRun,
		Template: template,
		Base:     util.InsertOSName(filename),
		Data:     param,
	}
	return writeDotshellScript(wsp)
}

// listenFD3 handles IPC via file descriptor 3 (read-only, receives signal to run apply)
