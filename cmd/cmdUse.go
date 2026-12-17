package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/util"
	"github.com/spf13/cobra"
)

// cmdUse registers `homebase use DIR`: record DIR as the active dotfiles dir and
// apply it. It is the fresh-install entry point, so Run dispatches it on a
// bootstrap config with no pre-existing repo. The pointer is written before the
// repo is resolved, and the apply runs against a strict config rebuilt from it.
func cmdUse(parent *cobra.Command, cfg *config.Configuration) error {
	cmd := &cobra.Command{
		Use:   "use DIR",
		Short: "Point the dotfiles dir at DIR and apply it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Expand "~" and make the path absolute before it is written: the
			// pointer holds one absolute path, and children must not expand "~"
			// against their own working directory later.
			dir, err := util.AbsPath(args[0])
			if err != nil {
				return err
			}
			if !util.ExistsDir(dir) {
				return fmt.Errorf("dotfiles dir %s does not exist", dir)
			}
			// Reject a non-repo before the pointer is written: config.New() opens
			// homebase.toml in the dir, so writing the pointer first would strand it
			// at a dir that cannot load.
			if !util.ExistsFile(filepath.Join(dir, config.HomebaseTOMLBase)) {
				return fmt.Errorf("%s is not a homebase repo: no %s", dir, config.HomebaseTOMLBase)
			}
			if err := config.WritePointer(dir); err != nil {
				return err
			}
			// The pointer now names the repo. The bootstrap config resolved before
			// the pointer existed, so rebuild a strict config against it and apply.
			fresh, err := config.New()
			if err != nil {
				return err
			}
			return runApply(fresh)
		},
	}
	parent.AddCommand(cmd)
	return nil
}
