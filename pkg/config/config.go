package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caarlos0/env/v10"
	"github.com/rwx7/homebase/internal/assets"
	"github.com/rwx7/homebase/pkg/util"
)

// FallbackShellName is the shell a run falls back to when --shell, the
// configured template dir, homebase.toml shells and homebase.toml default_shell
// all say nothing about which shell to use.
const FallbackShellName = "bash"

// The environment homebase reads to find the repo it works on. `HOMEBASE_VAR`
// names the variable that holds the repo path, so one person can keep several
// dotfile repos; that variable's value is the path. One pair of defaults, one
// reader (resolveRepoEnv): the run's configuration, the single-instance lock and
// the environment handed to every command homebase execs all ask it the same
// question. They used to answer it three ways, including from a package init()
// that snapshot-read the environment at import time -- which a Rust port has no
// equivalent of, and which is why a relative or unexpanded repo path could reach
// a child process while the run itself used an absolute one.
const (
	// HomebaseVarDefault is the variable read when HOMEBASE_VAR names nothing.
	// It must match the `env` tag default on Configuration.HomebaseVar;
	// TestEnvTagDefaultsMatchTheResolver is what enforces that, because a struct
	// tag cannot name a constant.
	HomebaseVarDefault = "DOTFILES"
	// RepoDirDefault is the repo path used when the pointer is absent and the
	// named variable is empty — the final fallback of the resolution ladder.
	RepoDirDefault = "~/dotfiles"
)

// RepoEnv is the pair read from the environment: the variable name holding the
// repo path, and the path itself with "~" expanded and made absolute.
type RepoEnv struct {
	Var     string
	RepoDir string
}

// ResolveRepoEnv resolves the repo dir pointer-first: the pointer file wins
// when present, else the variable HOMEBASE_VAR names, else the default above.
// Exported so callers that act before a Configuration exists (the
// single-instance lock) answer with the same reader instead of a second one.
func ResolveRepoEnv() RepoEnv {
	name := os.Getenv("HOMEBASE_VAR")
	if name == "" {
		name = HomebaseVarDefault
	}
	var dir string
	if p, ok := ReadPointer(); ok {
		dir = p
	} else {
		dir = os.Getenv(name)
		if dir == "" {
			dir = RepoDirDefault
		}
	}
	dir = util.Untildify(dir)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return RepoEnv{Var: name, RepoDir: dir}
}

// missingError reports a repo path that is not a directory, naming the variable
// to set. It is one sentence on purpose: the lock and the configuration resolve
// the repo independently, and an error that only one of them knows how to phrase
// is a contract one of them will eventually get wrong (SPEC §5 step 4).
func (env RepoEnv) missingError() error {
	return fmt.Errorf("repo directory does not exist: %s=%s (set %s to your dotfiles repo, or HOMEBASE_VAR to name a different variable that holds it)",
		env.Var, env.RepoDir, env.Var)
}

// Configuration is a struct that holds our application configuration.
type Configuration struct {
	HomebaseTOML *HomebaseTOML
	ShellTOML    *ShellTOML
	Profile      *Profile

	// HomebaseVar is the environment variable that points to the user's
	// repo.
	HomebaseVar string `env:"HOMEBASE_VAR" envDefault:"DOTFILES"`
	// TemplatesDir holds the per-shell template dirs, e.g. $DOTFILES/.homebase.
	// A relative value is resolved against RepoDir in Init.
	TemplatesDir string `env:"HOMEBASE_TEMPLATES_DIR" envDefault:".homebase"`
	// RepoDir is the directory where user's repo (dotfiles) is located
	RepoDir string
	// RunShell is the --shell flag: a per-run selection that narrows the run
	// to one shell. Set by the cli, never read from the environment.
	RunShell string
	// HomeDir is the user's HOME directory
	HomeDir string

	DEBUG bool `env:"DEBUG" envDefault:"false"`

	// The apply pass's IPC pipes and script environment are not configuration:
	// they live in cmd.applySession, opened by the apply run that needs them.

	// profiles caches one discovery result per shell template directory. Building
	// a Profile walks the repo: it re-globs every module, re-parses every
	// _apply.toml and re-forks every module's enable check. SelectShell used to
	// drop the profile on every re-selection, which made a single `homebase apply`
	// over two shells do that work eight times. Keyed by ShellTOML.Dir() rather
	// than by shell name, because the directory is what discovery actually reads
	// through. Only the goroutine that owns the run touches this map: the apply
	// pass's FD 3 listener answers _apply.toml requests by path and never builds a
	// profile.
	profiles map[string]*Profile

	// knownNames caches knownShells. SetTemplatesDir drops it, and no homebase
	// command writes into the templates container during a run, so the two walks
	// it replaces cannot disagree. knownLoaded says the walk happened: the answer
	// is a legitimately empty list on a repo with no template dirs, and nil cannot
	// tell "empty" from "not yet asked", which would re-walk both directories on
	// every call in exactly the case the cache exists to skip.
	knownNames  []string
	knownLoaded bool

	// ignoreModules are the modules --ignore switched off for this run. They live
	// on the configuration rather than on the command so that a profile built
	// later in the run still carries them; LoadProfile applies them at build time.
	ignoreModules []string
}

// NewConfiguration returns a configuration. It loads everything except the
// module profile, which is expensive (stats, TOML parses and any module's
// enabled_script runs per module). Commands that need it call LoadProfile.
func New() (*Configuration, error) {
	var cfg Configuration

	err := env.Parse(&cfg)
	if err != nil {
		return nil, err
	}

	err = cfg.Init()
	if err != nil {
		return nil, err
	}

	cfg.HomebaseTOML, err = NewHomebaseTOML(cfg.RepoDir)
	if err != nil {
		return nil, err
	}

	// Shell selection precedence: an explicit shellName (--shell flag, per-run
	// override) selects $TemplatesDir/<shell> with an embedded fallback;
	// otherwise homebase.toml shell_templates_dir is the repo source of truth
	// (back-compat, '@' prefix means embedded); otherwise DialectShell's ladder:
	// the --shell flag, then the first shell of the run's resolved shells list,
	// then FallbackShellName, each read from $TemplatesDir/<shell> and falling
	// back to the embedded templates so bare repos keep working.
	if err := cfg.LoadShell(""); err != nil {
		return nil, err
	}

	return &cfg, err
}

// NewBootstrap returns a configuration for the commands that run before the
// repo dir exists (fresh install, `homebase use`). It parses the environment
// and runs InitBootstrap, which resolves and publishes the repo dir without
// requiring it to exist and without loading homebase.toml or the shell.
func NewBootstrap() (*Configuration, error) {
	var cfg Configuration

	if err := env.Parse(&cfg); err != nil {
		return nil, err
	}

	if err := cfg.InitBootstrap(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// SetTemplatesDir resolves and sets cfg.TemplatesDir. A relative value is
// resolved against RepoDir, so Init must absolutize RepoDir first.
func (cfg *Configuration) SetTemplatesDir(dir string) {
	dir = util.Untildify(dir)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cfg.RepoDir, dir)
	}
	cfg.TemplatesDir = dir
	cfg.knownNames, cfg.knownLoaded = nil, false // the list of known shells is about to change
}

// existsShellTOML reports whether dir is a shell template directory.
func existsShellTOML(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "shell.toml"))
	return err == nil
}

// hasShellTOML reports whether homebase has a shell.toml for shellName, either
// in the repo's template container or in the embedded shell_templates tree.
func (cfg *Configuration) hasShellTOML(shellName string) bool {
	if existsShellTOML(filepath.Join(cfg.TemplatesDir, shellName)) {
		return true
	}
	_, err := fs.Stat(assets.GetEmbeddedFS(), assets.Resolve("shell_templates/"+shellName+"/shell.toml"))
	return err == nil
}

// knownShells lists the shell names homebase has templates for, in either tree:
// the embedded shell_templates directories, and the subdirectories of the
// templates container that hold a shell.toml. Sorted and deduped, so whatever a
// caller builds from it names each shell once. An unreadable container adds
// nothing: not knowing the list means having no opinion, which is what an empty
// known list already says.
func (cfg *Configuration) knownShells() []string {
	// The list only changes with TemplatesDir (see SetTemplatesDir), and callers
	// used to ask for it repeatedly: SelectedShells and DialectShell each walk two
	// directories per call. Callers get a copy, so nobody can sort the cached list
	// out from under the next caller.
	if cfg.knownLoaded {
		return slices.Clone(cfg.knownNames)
	}

	var names []string

	if entries, err := fs.ReadDir(assets.GetEmbeddedFS(), assets.Resolve("shell_templates")); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				names = append(names, entry.Name())
			}
		}
	}
	if entries, err := os.ReadDir(cfg.TemplatesDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() && existsShellTOML(filepath.Join(cfg.TemplatesDir, entry.Name())) {
				names = append(names, entry.Name())
			}
		}
	}

	slices.Sort(names)
	cfg.knownNames = slices.Compact(names)
	cfg.knownLoaded = true
	return slices.Clone(cfg.knownNames)
}

// selectShellDir resolves the shell template directory for shellName
// ("" selects by config precedence; "--shell" passes an explicit name).
// See DialectShell for the precedence.
func (cfg *Configuration) selectShellDir(shellName string) string {
	if shellName == "" {
		// repo source of truth; '@' means embedded and passes through
		if d := cfg.HomebaseTOML.ShellTemplatesDir; d != "" {
			return d
		}
		shellName = cfg.DialectShell()
	}

	// explicit selection: $TemplatesDir/<shell>, embedded fallback
	dir := filepath.Join(cfg.TemplatesDir, shellName)
	if !existsShellTOML(dir) {
		return "@shell_templates/" + shellName
	}
	return dir
}

// LoadShell selects and loads cfg.ShellTOML, applying the ladder in §5.2.
func (cfg *Configuration) LoadShell(shellName string) error {
	// A caller that named nothing still ends up with a name: the run resolves its
	// own dialect, and that answer is checked like one the user typed. A typo in
	// homebase.toml should meet the message that names the shells which do exist,
	// not a path into the embedded tree. A repo that named its template dir
	// outright owns its dialect with no name in it, so nothing is checked there.
	if shellName == "" && (cfg.HomebaseTOML == nil || cfg.HomebaseTOML.ShellTemplatesDir == "") {
		shellName = cfg.DialectShell()
	}

	// A name homebase has no templates for is a mistake worth saying out loud:
	// the list of what does exist is the answer to a typo, and a bare
	// "no such file" from the template directory names nothing useful.
	if shellName != "" && !IsAllShells(shellName) && !cfg.hasShellTOML(shellName) {
		return fmt.Errorf("no shell templates for %q; homebase has templates for %s, and %s means every one of them",
			shellName, strings.Join(cfg.knownShells(), ", "), AllShells)
	}

	shell, err := NewShellTOML(cfg.RepoDir, cfg.selectShellDir(shellName))
	if err != nil {
		return err
	}
	cfg.ShellTOML = shell
	return nil
}

// SelectedShells lists the shells this run builds apply and load output for, in
// generation order: --shell narrows the run to one shell, else homebase.toml's
// shells list, else default_shell, else every shell homebase has templates for,
// else FallbackShellName. An ALL entry expands in place to the known shells, and
// a shell named twice is generated once.
//
// It never returns an empty list and never returns an unnamed entry: the shells a
// run builds for are a fact a template can be written against, not a maybe.
func (cfg *Configuration) SelectedShells() []string {
	if cfg.RunShell != "" && !IsAllShells(cfg.RunShell) {
		return []string{cfg.RunShell}
	}
	if cfg.HomebaseTOML == nil {
		return []string{FallbackShellName}
	}

	listed := cfg.HomebaseTOML.Shells
	if len(listed) == 0 {
		if def := strings.TrimSpace(cfg.HomebaseTOML.DefaultShell); def != "" {
			return []string{def}
		}
		if known := cfg.knownShells(); len(known) > 0 {
			return known
		}
		return []string{FallbackShellName}
	}

	var shells []string
	seen := map[string]struct{}{}
	for _, name := range listed {
		candidates := []string{name}
		if IsAllShells(name) {
			candidates = cfg.knownShells()
		}
		for _, shell := range candidates {
			if _, ok := seen[shell]; ok {
				continue
			}
			seen[shell] = struct{}{}
			shells = append(shells, shell)
		}
	}
	return shells
}

// DialectShell names the shell whose templates and profile drive module discovery
// and the module apply pass: the --shell flag first, then the template dir
// homebase.toml names outright (that dir owns the dialect, so there is no name to
// select and the answer is ""), then the first shell of SelectedShells, then
// FallbackShellName.
//
// $SHELL decides nothing here on purpose. The same command has to generate the
// same output from a zsh session, a bash session and a cron job, and a login
// shell cannot be configured from a repo the way shells and default_shell are.
func (cfg *Configuration) DialectShell() string {
	if cfg.RunShell != "" && !IsAllShells(cfg.RunShell) {
		return cfg.RunShell
	}
	if cfg.HomebaseTOML != nil && cfg.HomebaseTOML.ShellTemplatesDir != "" {
		return ""
	}
	if shells := cfg.SelectedShells(); len(shells) > 0 {
		return shells[0]
	}
	return FallbackShellName
}

// SelectShell loads one shell's ShellTOML and its profile together, replacing
// whatever pair was loaded before. Discovery is dialect-dependent — _config.zsh
// and _config.bash are different roles — so each shell's loader gets its own
// profile, and that profile carries every module whatever its shells say.
func (cfg *Configuration) SelectShell(shellName string) error {
	if err := cfg.LoadShell(shellName); err != nil {
		return err
	}
	cfg.Profile = nil
	return cfg.LoadProfile()
}

// LoaderSubdir names the directory under generated_dir that holds one shell's
// loader. An unnamed selection (no shells list, no --shell) takes the name from
// the resolved template dir, so .homebase/zsh generates into .generated/zsh/.
func (cfg *Configuration) LoaderSubdir(shellName string) string {
	if shellName != "" {
		return shellName
	}
	// No fallback to the flat generated dir: that file is the module apply
	// pass's, and a loader written there would overwrite it.
	return filepath.Base(cfg.ShellTOML.Dir())
}

// SetIgnoredModules records the modules this run switched off with --ignore and
// applies them to the profile that is loaded now. Every profile this run builds
// afterwards gets the same treatment inside LoadProfile, so the command states the
// list once instead of re-applying it after each re-selection.
func (cfg *Configuration) SetIgnoredModules(modules []string) {
	cfg.ignoreModules = slices.Clone(modules)
	if cfg.Profile != nil {
		cfg.Profile.DisableModules(cfg.ignoreModules, ignoredByUser)
	}
}

// ignoredByUser is the reason an --ignore module reports, spelled once here.
const ignoredByUser = "explicitly ignored by user"

// LoadProfile discovers the run's modules on demand, once per shell template
// directory. Discovery reads every module whatever its shells say, because the
// templates decide inclusion. It is idempotent twice over: it returns the loaded
// profile when one is already current, and it reuses the profile this run already
// built for the same directory rather than scanning the repo again.
func (cfg *Configuration) LoadProfile() error {
	if cfg.Profile != nil {
		return nil
	}

	key := ""
	if cfg.ShellTOML != nil {
		key = cfg.ShellTOML.Dir()
	}
	if cached, ok := cfg.profiles[key]; ok {
		cfg.Profile = cached
		return nil
	}

	profile, err := NewProfile(cfg.ShellTOML, cfg.RepoDir, cfg.HomebaseTOML.DefaultFilePriority, cfg.knownShells())
	if err != nil {
		return err
	}
	// a profile built after the run named its --ignore list must not forget it
	profile.DisableModules(cfg.ignoreModules, ignoredByUser)

	if cfg.profiles == nil {
		cfg.profiles = map[string]*Profile{}
	}
	cfg.profiles[key] = profile
	cfg.Profile = profile
	return nil
}

// GeneratedDir returns where generated scripts and render metadata live,
// defaulting to DefaultGeneratedDir when generated_dir is unset.
func (cfg *Configuration) GeneratedDir() string {
	if cfg.HomebaseTOML.GeneratedDir == "" {
		return DefaultGeneratedDir
	}
	return cfg.HomebaseTOML.GeneratedDir
}

// Redacted returns a copy of the configuration safe to print: the repo secret is
// zeroed in both its forms. HomebaseTOML.Secret is the age-encrypted passphrase that
// `homebase crypt` uses to encrypt module files, and plainRepoSecret is its decrypted
// form after a crypt call. Neither carries a `json:"-"` tag -- only `toml:"-"`, which
// encoding/json ignores -- so marshaling the configuration directly ships key
// material next to the ciphertext it unlocks. See cmdInfo_test.go.
func (cfg *Configuration) Redacted() *Configuration {
	out := *cfg
	if cfg.HomebaseTOML != nil {
		masked := *cfg.HomebaseTOML
		masked.Secret = ""
		masked.plainRepoSecret = ""
		out.HomebaseTOML = &masked
	}
	return &out
}

// Init resolves the repo this run works on and publishes the environment every
// command homebase execs depends on.
//
// The publishes are load-bearing, not tidiness. The generated loader, every
// module's apply script and any configured template renderer are separate
// processes, and this process's environment is the only channel to them: they
// read the variable HOMEBASE_VAR names (`DOTFILES` unless told otherwise) for the
// repo and `$HOME` for the tilde. A crontab or systemd session starts with
// neither set, so a run that skipped these writes hands every script an empty
// repo path and each module then looks missing -- the same failure as an unset
// variable, and the reason `Configuration.Setenv` used to exist.
//
// They publish the *resolved* values on purpose: children must see the same
// absolute repo path the run is working on, not the string the user typed,
// because a child resolves a relative path against its own working directory.
//
// It returns an error rather than exiting. An exit inside the constructor skipped
// deferred cleanup, which is where the repo lock is released and where a test's
// temp directories are removed (SPEC §4, audit item 8).
func (cfg *Configuration) Init() error {
	env := ResolveRepoEnv()
	cfg.RepoDir = env.RepoDir

	if !util.ExistsDir(cfg.RepoDir) {
		return env.missingError()
	}

	cfg.HomeDir = util.Home()
	if cfg.HomeDir == "" {
		return fmt.Errorf("cannot determine your home directory: set HOME in the environment")
	}

	pProps := []*string{&cfg.RepoDir, &cfg.HomeDir}
	for _, pProp := range pProps {
		if *pProp == "" {
			continue
		}
		dir, err := filepath.Abs(util.Untildify(*pProp))
		if err != nil {
			return err
		}
		*pProp = dir
	}

	os.Setenv(env.Var, cfg.RepoDir)
	os.Setenv("HOMEBASE_VAR", env.Var)
	os.Setenv("HOME", cfg.HomeDir)

	// after RepoDir is absolute: resolve the templates container (e.g.
	// $DOTFILES/.homebase). Relative values resolve against RepoDir, not CWD.
	cfg.SetTemplatesDir(cfg.TemplatesDir)

	return nil
}

// InitBootstrap is Init for the commands that run before the repo dir exists.
// It resolves the repo dir pointer-first and publishes it to the environment,
// but does not require the dir to exist and does not load homebase.toml or the
// shell. That is what lets `homebase use` write the pointer on a fresh install.
func (cfg *Configuration) InitBootstrap() error {
	env := ResolveRepoEnv()
	cfg.RepoDir = env.RepoDir

	cfg.HomeDir = util.Home()
	if cfg.HomeDir == "" {
		return fmt.Errorf("cannot determine your home directory: set HOME in the environment")
	}

	pProps := []*string{&cfg.RepoDir, &cfg.HomeDir}
	for _, pProp := range pProps {
		if *pProp == "" {
			continue
		}
		dir, err := filepath.Abs(util.Untildify(*pProp))
		if err != nil {
			return err
		}
		*pProp = dir
	}

	os.Setenv(env.Var, cfg.RepoDir)
	os.Setenv("HOMEBASE_VAR", env.Var)
	os.Setenv("HOME", cfg.HomeDir)

	cfg.SetTemplatesDir(cfg.TemplatesDir)

	return nil
}
