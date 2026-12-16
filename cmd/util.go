package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/google/shlex"
	"github.com/rwx7/homebase/internal/assets"
	"github.com/rwx7/homebase/pkg/config"
)

// metaFileName carries the render data to templates: profile renders write
// it to the generated dir (exposed to renderers as HB_GENERATED_DIR), and
// templates load it with
// {% set meta = "$HB_GENERATED_DIR/homebase_meta.json" | x_parse %}.
// Data-less renders (module _apply.toml tasks) only read it.
const metaFileName = "homebase_meta.json"

// renderTemplate renders a local or embedded template through the external
// renderer configured for its extension in homebase.toml
// template_renderers.
func renderTemplate(cfg *config.Configuration, genDir, path string, data any) (string, error) {
	command, ok := cfg.HomebaseTOML.TemplateRenderers[filepath.Ext(path)]
	if !ok {
		return "", fmt.Errorf("no renderer configured for template %s", path)
	}
	return renderExternal(cfg, genDir, command, path, data)
}

// renderExternal renders srcPath with an external renderer command from
// homebase.toml template_renderers. The command template may contain
// {{SOURCE}} (the template file) and {{TARGET}} (a temp file homebase reads
// the result back from), replaced with absolute paths. Renders with data
// write it to <generated_dir>/homebase_meta.json so templates can x_parse
// it; renders without data (module _apply.toml tasks) read the meta the
// running apply already wrote and never overwrite it. The generated dir
// (HB_GENERATED_DIR) and resolved repo dir (HB_REPO_DIR) are passed to the
// renderer. The command runs in the template's directory. Embedded
// ("@...") templates are materialized in a temp dir first.
func renderExternal(cfg *config.Configuration, genDir, command, srcPath string, data any) (string, error) {
	dir, src, cleanup, err := externalTemplateFile(cfg, srcPath)
	if err != nil {
		return "", err
	}
	defer cleanup()

	// Written before spawning the renderer: templates x_parse it during the
	// render. Data-less module renders run after the profile renders in a
	// full apply, so the meta already exists for them to read.
	// genDir is the directory this render's homebase_meta.json goes to, and the
	// dir HB_GENERATED_DIR carries: the shared generated dir for the apply
	// profile and module scripts, one shell's dir for that shell's loader.
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		return "", err
	}
	if data != nil {
		meta, err := json.MarshalIndent(data, "", "  ")
		if err != nil {
			return "", fmt.Errorf("marshaling render data for %s: %w", srcPath, err)
		}
		if err := os.WriteFile(filepath.Join(genDir, metaFileName), meta, 0o644); err != nil {
			return "", err
		}
	}

	out, err := os.CreateTemp("", "homebase-render-*")
	if err != nil {
		return "", err
	}
	_ = out.Close()
	defer os.Remove(out.Name())

	// Split first, substitute second. Substituting into the command string and
	// splitting afterwards makes an absolute path with a space two arguments -- the
	// renderer gets "/home/u/My" and blames a missing file -- and it lets a path
	// containing a quote character re-enter the parser. Splitting the template first
	// puts each path in exactly one argv word, so placeholders need no quoting; a
	// quoted placeholder still works, because the quotes are gone before the path
	// lands, and two placeholders glued in one word ({{TARGET}}={{SOURCE}}) stay
	// glued.
	args, err := shlex.Split(command)
	if err != nil {
		return "", err
	}
	for i, arg := range args {
		arg = strings.ReplaceAll(arg, "{{SOURCE}}", src)
		args[i] = strings.ReplaceAll(arg, "{{TARGET}}", out.Name())
	}
	if len(args) == 0 {
		return "", fmt.Errorf("empty template renderer command")
	}

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HB_GENERATED_DIR="+genDir, "HB_REPO_DIR="+cfg.RepoDir)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("running template renderer %q: %w", command, err)
	}

	b, err := os.ReadFile(out.Name())
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// externalTemplateFile resolves srcPath to a real file for an external
// renderer. Local templates are used in place; embedded ("@...") templates
// are copied to a temp dir since a renderer cannot read the embed.FS.
// cleanup removes any temp state.
func externalTemplateFile(cfg *config.Configuration, srcPath string) (dir, src string, cleanup func(), err error) {
	cleanup = func() {}

	if !strings.HasPrefix(srcPath, "@") {
		src = srcPath
		if !filepath.IsAbs(src) {
			src = filepath.Join(cfg.RepoDir, src)
		}
		if _, err = os.Stat(src); err != nil {
			return "", "", cleanup, err
		}
		return filepath.Dir(src), src, cleanup, nil
	}

	b, err := assets.ReadFile(cfg.RepoDir, srcPath)
	if err != nil {
		return "", "", cleanup, err
	}
	tmp, err := os.MkdirTemp("", "homebase-tpl-*")
	if err != nil {
		return "", "", cleanup, err
	}
	cleanup = func() { os.RemoveAll(tmp) }
	src = filepath.Join(tmp, filepath.Base(srcPath))
	if err := os.WriteFile(src, b, 0o644); err != nil {
		cleanup()
		return "", "", func() {}, err
	}
	return tmp, src, cleanup, nil
}

// stripRendererExt drops any configured renderer extension from a generated
// script name, so a template converted to .j2 keeps stable output names
// (load_profile.zsh.j2 renders to load_profile_linux.zsh, not .zsh.j2).
func stripRendererExt(name string, renderers map[string]string) string {
	for ext := range renderers {
		name = strings.TrimSuffix(name, ext)
	}
	return name
}

// writeModuleScript writes a module script into the module directory. The
// source comes from shell.toml module_templates; it is rendered through the
// configured renderer when its extension has one, copied verbatim otherwise.
// out is the already-prefixed output script name.
func writeModuleScript(cfg *config.Configuration, module string, src string, out string) error {
	// write to $DOTFILES/$MODULE/apply.sh
	script := filepath.Join(cfg.RepoDir, module, out)

	// ensure other scripts, which may have priorities, do not already exist
	// the guard pattern: any sibling file the same role could have produced
	extname := filepath.Ext(script)
	pattern := strings.TrimSuffix(script, extname) + "*" + extname
	others, err := filepath.Glob(pattern)
	if err != nil {
		return err
	}

	if len(others) > 0 {
		file := filepath.Base(others[0])
		baseNoExt := filepath.Base(file)[:len(file)-len(filepath.Ext(file))]
		fmt.Printf("SKIP: %s script exists: %s/%s\n", baseNoExt, module, file)
		return nil
	}

	var rendered []byte
	if _, ok := cfg.HomebaseTOML.TemplateRenderers[filepath.Ext(src)]; ok {
		s, err := renderTemplate(cfg, filepath.Join(cfg.RepoDir, cfg.GeneratedDir()), src, map[string]any{"module": module, "homebase_var": cfg.HomebaseVar})
		if err != nil {
			return err
		}
		rendered = []byte(s)
	} else {
		// no renderer configured: identity template, copy it verbatim
		rendered, err = assets.ReadFile(cfg.RepoDir, src)
		if err != nil {
			return err
		}
	}

	return os.WriteFile(script, rendered, 0o755)
}

// writeDotshellScript writes a script to args.GenDir, a directory under the
// repo's generated dir (see homebase.toml `generated_dir`, default
// `.generated`): the generated dir itself for the apply profile, or
// `<generated_dir>/<shell>/` for one shell's loader. The name of the
// file is based on the template name. The output file is returned.
func writeDotshellScript(args *writeScriptParams) (string, error) {
	generatedDir := args.GenDir
	// make generated dir if it does not exist
	if err := os.MkdirAll(generatedDir, 0o755); err != nil {
		return "", err
	}

	script := filepath.Join(generatedDir, args.Base)

	s, err := renderTemplate(args.Config, generatedDir, args.Template, args.Data)
	if err != nil {
		return "", err
	}

	if args.IsDryRun {
		fmt.Println("No changes made")
		fmt.Printf("\n==== File to be written: %s  =====\n", script)
		fmt.Println(s)
		return "", nil
	}

	err = os.WriteFile(script, []byte(s), 0o755)
	if err != nil {
		return "", err
	}

	return script, nil
}

type writeScriptParams struct {
	Config   *config.Configuration
	GenDir   string
	IsDryRun bool
	Template string
	Base     string
	Data     any
}

// RunApplyProfile runs the apply profile through the apply dialect declared by
// the shell template (cfg.ShellTOML.ApplyFileFormat). sess carries the IPC pipes;
// a nil sess runs the script with no IPC, which is what a hand-run or a test
// does. Either way the script gets the constrained environment (applyScriptEnv),
// because SPEC §10.2 is a property of the profile run and not of the pipes.
//
// The FD order is the contract the generated profile's `homebase()` function
// reads: sess.w first (the script's FD 3, apply requests), sess.ackR second
// (FD 4, the ack that keeps module applies in order).
func RunApplyProfile(cfg *config.Configuration, sess *applySession, scriptFilename string) error {
	absScript, err := filepath.Abs(scriptFilename)
	if err != nil {
		return err
	}

	// execute script directly if the file is executable, otherwise fall back
	// to the shell template's apply dialect
	var isExecutable bool
	if info, err := os.Stat(absScript); err == nil {
		isExecutable = info.Mode()&0o111 != 0
	}

	var cmd *exec.Cmd
	if isExecutable {
		cmd = exec.Command(absScript)
	} else {
		fmt.Printf("WARNING: running with %q since it is not executable. Make it directly executable with `chmod +x`.\n", cfg.ShellTOML.ApplyFileFormat)
		argv := config.SplitFormatArg(cfg.ShellTOML.ApplyFileFormat, absScript)
		// exec.Command, not a hand-filled exec.Cmd: with Path set and Args filled
		// by hand, Go treats Args[0] as the program name and never runs the
		// fallback argv at all — the exec then dies on the script's own mode.
		cmd = exec.Command(argv[0], argv[1:]...)
	}

	// The constrained environment either way; a session caches it across the one
	// pass's apply dialects.
	if sess != nil {
		cmd.Env = sess.scriptEnv()
		// FD 3 = apply requests, FD 4 = acks. Order is load-bearing.
		for _, fd := range []*os.File{sess.w, sess.ackR} {
			if fd != nil {
				cmd.ExtraFiles = append(cmd.ExtraFiles, fd)
			}
		}
	} else {
		cmd.Env = applyScriptEnv(cfg)
	}
	cmd.Dir = cfg.RepoDir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	fmt.Printf("Running script: %s\n", scriptFilename)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("running %s: %w", scriptFilename, err)
	}

	return nil
}

// RunShellStringInteractive runs a command string through the shell template's
// exec dialect. The script is passed as one argv word, so quoting inside it (a
// diff command carrying file names, say) is the shell's problem, not ours.
func RunShellStringInteractive(cfg *config.Configuration, script string) error {
	argv := config.SplitFormatArg(cfg.ShellTOML.ExecStringFormat, script)

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout

	return cmd.Run()
}
