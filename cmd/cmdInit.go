/*
Copyright © 2023 NAME HERE <EMAIL ADDRESS>
*/
package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/rwx7/homebase/internal/assets"
	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/util"
	"github.com/spf13/cobra"
)

func cmdInit(parent *cobra.Command, cfg *config.Configuration) error {
	var skeleton string

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize new .dotshell directory",
		RunE: func(cmd *cobra.Command, args []string) error {
			stat, err := os.Stat(cfg.RepoDir)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if stat != nil && stat.IsDir() {
				fmt.Printf("SKIP %s already exists.\n", cfg.RepoDir)
				return nil
			}
			embedPath := assets.Resolve("skeletons/" + skeleton)
			return util.CopyFS(assets.GetEmbeddedFS(), embedPath, cfg.RepoDir)
		},
	}

	cmd.Flags().StringVar(&skeleton, "shell", "zsh", "shell to use in {bash, zsh} (default zsh)")

	parent.AddCommand(cmd)
	return nil
}
