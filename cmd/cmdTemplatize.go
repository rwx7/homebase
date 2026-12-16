/*
Copyright © 2023 NAME HERE <EMAIL ADDRESS>
*/
package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/util"
	"github.com/spf13/cobra"
)

const (
	cmdTemplatizeExample = `  # convert hypr/config/colors.conf to a template → colors.conf.j2
  templatize hypr/config/colors.conf

  # with custom extension → colors.conf.tt
  templatize hypr/config/colors.conf --ext .tt`
)

func cmdTemplatize(parent *cobra.Command, cfg *config.Configuration) error {
	var extFlag string

	cmd := &cobra.Command{
		Use:     "templatize FILE",
		Short:   "Converts a module file to a template, and adds entry to apply.toml",
		Args:    cobra.ExactArgs(1),
		Example: cmdTemplatizeExample,

		RunE: func(cmd *cobra.Command, args []string) error {
			fileInfo, err := newModuleFileInfo(cfg, args[0])
			if err != nil {
				return err
			}

			src := fileInfo.AbsPath
			dest := fileInfo.AbsPath + extFlag

			// ensure template does not exist
			if _, err := os.Stat(dest); err == nil {
				return fmt.Errorf("modulate template already exists: %s", filepath.Join(fileInfo.Name, fileInfo.RestPath+extFlag))
			}

			err = util.Copy(src, dest)
			if err != nil {
				return err
			}

			applyTOMLBase := cfg.ShellTOML.Spec(config.ApplyRole).TOML

			applyTOML, err := config.NewApplyTOML(filepath.Join(cfg.RepoDir, fileInfo.Name, applyTOMLBase))
			if err != nil {
				return err
			}
			applyTOML.SetTemplate(fileInfo.RestPath, fileInfo.RestPath+extFlag)
			err = applyTOML.Save()
			if err != nil {
				return err
			}

			return ensureDirectiveInApplyScript(cfg, fileInfo.Dir)
		},
	}

	// A bootstrap config (use/init dispatch) carries no HomebaseTOML yet, and
	// templatize only runs against a resolved repo, so the default stays empty
	// there rather than dereferencing nil while the command tree is built.
	if cfg.HomebaseTOML != nil {
		extFlag = cfg.HomebaseTOML.TemplatizeExt
	}
	cmd.PersistentFlags().StringVar(&extFlag, "ext", extFlag, "template extension")
	parent.AddCommand(cmd)
	return nil
}
