package config

import (
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/rwx7/homebase/internal/assets"
	"github.com/rwx7/homebase/pkg/util"
)

// ModuleTemplates maps each script slot to a spec: "output=source", or just
// "source" where the output name is then the source's base name. A source
// with a configured renderer extension is rendered, any other is copied
// verbatim.
type ModuleTemplates struct {
	// Apply is the path to the module apply template
	Apply string `toml:"apply"`
	// Completion is the path to the module completion template
	Completion string `toml:"completion"`
	// Config is the path to the module config template
	Config string `toml:"config"`
	// Env is the path to the module env template
	Env string `toml:"env"`
	// EnabledScript is the path to the template add-to copies when a module
	// needs to decide whether it runs. Discovery never reads it; it is only
	// the file to scaffold, named after the enabled_script key a module sets.
	EnabledScript string `toml:"enabled_script"`
}

type ShellTOML struct {
	// root directory of the shell templates
	shellDir string

	// LoadProfile is the path to the shell load template
	LoadProfile string `toml:"load_profile"`

	// ApplyProfile is the path to the shell apply template
	ApplyProfile string `toml:"apply_profile"`

	ModuleTemplates `toml:"module_templates"`

	// ApplyFileFormat is the printf-style command used to run the apply
	// profile and per-module apply/ignore scripts: the apply dialect. It is
	// declared by the shell template dir (D3) and is independent of the
	// interactive/load dialect in ExecFileFormat.
	ApplyFileFormat string `toml:"apply_file_format"`

	ExecFileFormat string `toml:"exec_file_format" default:"/usr/bin/env bash %s"`

	ExecStringFormat string `toml:"exec_string_format" default:"/usr/bin/env bash -c %s"`

	// Prefix differentiates the shell script filenames from regular modular files
	Prefix string `toml:"prefix" default:""`
}

// NewShellTOML reads the shell.toml file in the shell template directory and
// returns an instance of ShellTemplates. shellDir is embedded ("@..."), absolute,
// or relative to repoDir -- which the caller passes, rather than this reading
// $DOTFILES from a package-level snapshot, so a template directory cannot be read
// out of a different repo than the run is working on (audit item 8). A caller
// with no repo to resolve against passes "", and a relative shellDir then errors
// rather than landing in the working directory.
func NewShellTOML(repoDir, shellDir string) (*ShellTOML, error) {
	var shell ShellTOML
	var b []byte
	var err error

	b, err = assets.ReadFile(repoDir, filepath.Join(shellDir, "shell.toml"))
	if err != nil {
		return nil, err
	}

	err = toml.Unmarshal(b, &shell)
	if err != nil {
		return nil, err
	}

	if shell.LoadProfile == "" {
		panic("load_profile template not found")
	}

	if shell.ApplyProfile == "" {
		panic("apply_profile template not found")
	}

	// Same deal as homebase.toml: a stale key here renames nothing and fails nothing,
	// so say which keys this dialect file sets that homebase will not read.
	warnUnknownKeys(filepath.Join(shellDir, "shell.toml"), b, shapeOf(shell))

	if shell.ApplyFileFormat == "" {
		shell.ApplyFileFormat = "/usr/bin/env bash %s"
	}

	shell.shellDir = shellDir
	return &shell, err
}

func (st *ShellTOML) Resolve(path string) string {
	return filepath.Join(st.shellDir, path)
}

// Dir returns the shell template directory this config was read from.
func (st *ShellTOML) Dir() string {
	return st.shellDir
}

// splitModuleSpec splits a module_templates value, either "output=source"
// or just "source" (the source's base name is then the output name).
func splitModuleSpec(spec string) (out, src string) {
	if o, s, ok := strings.Cut(spec, "="); ok {
		return o, s
	}
	return filepath.Base(spec), spec
}

// RoleSpec is one role's identity in a dialect, answered in a single call: the
// file name modules ship for that role, the template it is scaffolded from, and
// (apply only) the toml a module applies through. Before this, every role had a
// Path getter and a Base getter, so one fact was spelled twice and a new role cost
// six methods.
type RoleSpec struct {
	// Out is the prefixed file name a module uses for this role, e.g. "_apply.sh".
	Out string
	// Src is the template source as shell.toml wrote it, unresolved.
	Src string
	// Template is Src resolved against this dialect's template directory.
	Template string
	// TOML is the toml slot derived from the apply output name ("_apply.toml");
	// empty for every other role, which has no toml.
	TOML string
}

// Spec answers one role, in the order Roles() reports them. A dialect may rename
// the output ("apply = \"apply.sh=module/apply.sh\"") or point it at another
// dialect's body, and both halves of the answer come from that same line.
//
// EnabledScript is scaffold-only: `add-to --scripts enabled` copies it and records
// the name in the module's _apply.toml, and it is deliberately absent from
// Roles(), so discovery never looks for it -- the enable check answers through the
// enabled_script key, not through a name homebase globs for.
func (st *ShellTOML) Spec(role Role) RoleSpec {
	var spec string
	switch role {
	case ApplyRole:
		spec = st.ModuleTemplates.Apply
	case EnvRole:
		spec = st.ModuleTemplates.Env
	case ConfigRole:
		spec = st.ModuleTemplates.Config
	case CompletionRole:
		spec = st.ModuleTemplates.Completion
	case EnabledRole:
		spec = st.ModuleTemplates.EnabledScript
	default:
		return RoleSpec{}
	}
	if spec == "" {
		return RoleSpec{}
	}

	out, src := splitModuleSpec(spec)
	rs := RoleSpec{
		Out:      st.Prefix + out,
		Src:      src,
		Template: st.Resolve(src),
	}
	if role == ApplyRole {
		rs.TOML = st.Prefix + util.BaseNoExt(out) + ".toml"
	}
	return rs
}

// Roles are the roles discovery looks for, in the order discovery, reporting and
// any [priority] walk them. The scaffold-only enable script is not one. The
// package slice is returned as-is: NewProfile asks once per module, and copying it
// per module bought 30 allocations per profile for nothing. Callers must not
// modify it.
func (st *ShellTOML) Roles() []Role {
	return discoveryRoles
}
