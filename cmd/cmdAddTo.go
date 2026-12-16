/*
Copyright © 2023 NAME HERE <EMAIL ADDRESS>
*/
package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/util"
)

func cmdAddTo(parent *cobra.Command, cfg *config.Configuration) error {
	var loadScripts []string
	var as string

	cmd := &cobra.Command{
		Use:   "add-to [flags] MODULE FILE [file...]",
		Short: "Add file(s) to module. Creates module dir if needed.",
		Example: `  # add a file or dir under the module, named after the source
  homebase add-to foobar some-dir

  # add a single file or dir under an alias in the module
  homebase add-to foobar some-dir --as config

  # add a directory as the module root
  homebase add-to foobar some-dir --as .

  # a trailing slash adds the directory's contents at the module root
  homebase add-to umbriel umbriel/`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// The dialect's file names belong to the run, not to registration: cobra
			// has parsed no flags yet when cmdAddTo runs, so --shell and --templates-dir
			// (applied by PersistentPreRunE) have not chosen a dialect at that point.
			// Reading it here is what keeps the module's apply TOML and its scaffolded
			// scripts named by the same dialect.
			applyTOMLBase := cfg.ShellTOML.Spec(config.ApplyRole).TOML

			module, srcFiles, subPath, err := resolveAddTo(as, args)
			if err != nil {
				return err
			}

			if len(srcFiles) == 0 && len(loadScripts) == 0 {
				return fmt.Errorf("MODULE and FILE are required, unless you use --scripts")
			}

			// ensure all files exist
			for _, file := range srcFiles {
				file = util.Untildify(file)
				if _, err := os.Stat(file); os.IsNotExist(err) {
					return fmt.Errorf("file `%s` does not exist", file)
				}
			}

			// ensure the module dir exists
			moduleDir := filepath.Join(cfg.RepoDir, module)
			moduleCreated := false
			if !util.ExistsDir(moduleDir) {
				err = os.MkdirAll(moduleDir, 0o755)
				if err != nil {
					return err
				}
				moduleCreated = true
			}

			// trailing slash adds into the module root; refuse to clobber a non-empty module
			if subPath == "." && !moduleCreated && dirHasEntries(moduleDir) {
				fmt.Printf("WARN: module dir is not empty, skipping add: %s\n", util.Tildify(moduleDir))
				return nil
			}

			// create module.toml if it doesn't exist
			moduleTOML, err := config.NewApplyTOML(filepath.Join(moduleDir, applyTOMLBase))
			if err != nil {
				return err
			}

			filesAdded := false
			for _, file := range srcFiles {
				src := util.Untildify(file)

				absSrc, err := filepath.Abs(src)
				if err != nil {
					return err
				}

				sub := subPath
				if sub == "" {
					sub = filepath.Base(src)
				}

				dest := filepath.Join(moduleDir, sub)
				if sub != "." && util.Exists(dest) {
					fmt.Printf("SKIP already added: %s\n", util.Tildify(src))
					continue
				}

				if cfg.HomebaseTOML.FollowSymlinks {
					err = util.CopyL(src, dest)
				} else {
					err = util.Copy(src, dest)
				}
				if err != nil {
					return err
				}

				filesAdded = true
				moduleTOML.SetLink(util.Tildify(absSrc), sub)
			}

			// a newly created module gets apply.sh and apply.toml
			if len(loadScripts) == 0 && moduleCreated {
				loadScripts = []string{"apply"}
			}

			// A module that was just given an enable check also names it in its
			// metadata: the script decides from here on, and nothing reads the
			// file by name.
			var wiredEnableKey bool
			if slices.Contains(loadScripts, "enabled") && moduleTOML.EnabledScript == "" {
				moduleTOML.EnabledScript = cfg.ShellTOML.Spec(config.EnabledRole).Out
				wiredEnableKey = true
			}

			err = addScriptsFromTemplates(cfg, module, loadScripts)
			if err != nil {
				return err
			}

			if filesAdded || moduleCreated || wiredEnableKey {
				err = moduleTOML.Save()
				if err != nil {
					return err
				}
			}
			if filesAdded || moduleCreated {
				err = ensureDirectiveInApplyScript(cfg, moduleDir)
				if err != nil {
					return err
				}
				fmt.Printf("Files were added to: %s\n\n", util.Tildify(moduleDir))
				fmt.Printf("Verify the module's %s, then run `homebase apply` to apply the changes.\n", applyTOMLBase)
			}

			return nil
		},
	}

	cmd.Flags().StringSliceVarP(&loadScripts, "scripts", "s", nil, "scripts to add: apply, env, config, comp, or enabled (the enable check)")
	cmd.Flags().StringVar(&as, "as", "", "alias for the source under the module ('.' adds as the module root)")

	parent.AddCommand(cmd)
	return nil
}

// resolveAddTo determines the module, sources, and in-module subpath for an
// add-to invocation. A single source with a trailing slash is added at the
// module root (subPath "."), like rsync's "dir/" meaning the directory contents.
func resolveAddTo(as string, args []string) (module string, srcFiles []string, subPath string, err error) {
	if len(args) < 1 {
		return "", nil, "", fmt.Errorf("MODULE is required")
	}

	module = args[0]
	srcFiles = args[1:]

	if as != "" {
		if len(srcFiles) != 1 {
			return "", nil, "", fmt.Errorf("--as requires a single source")
		}
		if filepath.IsAbs(as) || strings.Contains(as, "..") {
			return "", nil, "", fmt.Errorf("--as must be a relative path within the module: %s", as)
		}
		if as == "." && !util.ExistsDir(util.Untildify(srcFiles[0])) {
			return "", nil, "", fmt.Errorf("--as . requires a directory: %s", srcFiles[0])
		}
		return module, srcFiles, as, nil
	}

	// a trailing slash means the directory's contents go into the module root
	if len(srcFiles) == 1 && hasTrailingSlash(srcFiles[0]) {
		if !util.ExistsDir(util.Untildify(srcFiles[0])) {
			return "", nil, "", fmt.Errorf("argument must be a directory: %s", srcFiles[0])
		}
		subPath = "."
	}

	return module, srcFiles, subPath, nil
}

// hasTrailingSlash reports whether path ends with a path separator.
func hasTrailingSlash(path string) bool {
	if path == "" {
		return false
	}
	last := path[len(path)-1]
	return last == '/' || last == filepath.Separator
}

// dirHasEntries reports whether dir contains at least one entry.
func dirHasEntries(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}

func addScriptsFromTemplates(cfg *config.Configuration, module string, loadScripts []string) error {
	if len(loadScripts) == 0 {
		return nil
	}

	shell := cfg.ShellTOML

	// the flag spells a role; the answer (template source and prefixed output
	// name) is the same one discovery and the apply pass read, from one Spec call
	rolesByFlag := map[string]config.Role{
		"apply":      config.ApplyRole,
		"env":        config.EnvRole,
		"config":     config.ConfigRole,
		"comp":       config.CompletionRole,
		"completion": config.CompletionRole,
		"enabled":    config.EnabledRole,
	}

	for _, script := range loadScripts {
		role, ok := rolesByFlag[script]
		if !ok {
			return fmt.Errorf("unknown script type: %s", script)
		}
		spec := shell.Spec(role)
		if spec.Src == "" {
			// the dialect declares no template for that role: say so rather than
			// copying an empty path
			return fmt.Errorf("the shell templates declare no %s module template", script)
		}
		if err := writeModuleScript(cfg, module, spec.Template, spec.Out); err != nil {
			return err
		}
	}

	return nil
}
