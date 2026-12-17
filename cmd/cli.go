package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/core"
	"github.com/rwx7/homebase/pkg/status"
)

type registerFunc func(*cobra.Command, *config.Configuration) error

// Exec executes the cli command. The subcommand decides how the configuration
// is built: use/init run on a fresh install before the repo dir exists, so they
// get a bootstrap config; everything else needs the repo and gets the full one.
func Run(args []string) error {
	core.InitSlog(os.Stdout)

	sub := firstSubcommand(args)

	// apply needs a resolved repo: the pointer decides it. With no pointer there
	// is nothing to apply against, so say so directly instead of failing deep in
	// config with a message about a repo the person never named.
	if sub == "apply" {
		if _, ok := config.ReadPointer(); !ok {
			return fmt.Errorf("run `homebase use` first")
		}
	}

	var cfg *config.Configuration
	var err error
	switch sub {
	case "use", "init":
		cfg, err = config.NewBootstrap()
	default:
		cfg, err = config.New()
	}
	if err != nil {
		return fmt.Errorf("loading configuration: %w", err)
	}

	return cliCommand(args, cfg)
}

// firstSubcommand returns the first non-flag argument — the subcommand name.
// A token starting with "-" is a flag; --shell and --templates-dir take a
// value, so a bare form skips the next token too. A --flag=value form is one
// token and is skipped as a unit.
func firstSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			return a
		}
		if (a == "--shell" || a == "--templates-dir") && i+1 < len(args) {
			i++
		}
	}
	return ""
}

func cliCommand(args []string, cfg *config.Configuration) error {
	// per-run selection overrides (D10)
	var shellFlag string
	var templatesDirFlag string

	cmd := &cobra.Command{
		Use:          "homebase",
		Short:        "Modularize your dotfiles and shell",
		Version:      version,
		SilenceUsage: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			status.SetDebug(cfg.DEBUG)
			if templatesDirFlag != "" {
				cfg.SetTemplatesDir(templatesDirFlag)
			}
			// A bare * is expanded by the caller's shell before homebase is even
			// started, so a * that reached this far came from a quoted argument or a
			// config file, and guessing which shell it was meant to name is not this
			// run's job.
			if shellFlag == "*" {
				return fmt.Errorf("--shell %q is a glob, not a shell: use --shell %s for every shell", shellFlag, config.AllShells)
			}
			// ALL is not a shell to load templates for: it says do not narrow the
			// run, so the configured selection stands. Normalizing it to "" here is
			// what keeps RunShell either empty or a real shell name, so no reader
			// downstream has to know the sentinel exists.
			if config.IsAllShells(shellFlag) {
				shellFlag = ""
			}
			cfg.RunShell = shellFlag
			if shellFlag != "" || templatesDirFlag != "" {
				if err := cfg.LoadShell(shellFlag); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.SetArgs(args)
	cmd.PersistentFlags().BoolVar(&cfg.DEBUG, "debug", false, "run in debug mode")
	cmd.PersistentFlags().StringVar(&shellFlag, "shell", "", "shell name (zsh, bash, ...): per-run override of the configured shell")
	cmd.PersistentFlags().StringVar(&templatesDirFlag, "templates-dir", "", "templates container dir: per-run override of HOMEBASE_TEMPLATES_DIR")

	if err := registerSubCommands(cmd, cfg,
		cmdAddTo,
		cmdInit,
		cmdUse,
		cmdTemplatize,
		newApplyCmd,
		newChangePrefixCmd,
		newCmdInfo,
		newCmdModules,
		newCryptCmd,
		newSetCmd,
		newTidyCmd,
	); err != nil {
		return err
	}

	if err := cmd.Execute(); err != nil {
		return err
	}

	return nil
}

func registerSubCommands(cmd *cobra.Command, cfg *config.Configuration, commands ...registerFunc) error {
	for _, register := range commands {
		if err := register(cmd, cfg); err != nil {
			return err
		}
	}

	return nil
}
