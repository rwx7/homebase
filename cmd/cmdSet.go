package cmd

import (
	"fmt"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/spf13/cobra"
)

type setCmd struct {
	*cobra.Command
	config *config.Configuration
}

const setExample = `
	# Set your passphrase or change it, you will be prompted to enter it twice
	homebase set passphrase
`

func newSetCmd(parent *cobra.Command, cfg *config.Configuration) error {
	sc := &setCmd{config: cfg}

	cmd := &cobra.Command{
		Use:     "set",
		Short:   "Sets a key in homebase.toml",
		Example: setExample,
		Args:    cobra.MinimumNArgs(1),
		RunE:    sc.runE,
	}

	parent.AddCommand(cmd)
	return nil
}

func (sc *setCmd) runE(cmd *cobra.Command, args []string) error {
	key := args[0]
	switch key {
	case "passphrase", "password":
		return sc.config.HomebaseTOML.SetSecretInteractive()
	default: // unknown key
		return fmt.Errorf("unknown key: %s", key)
	}
}
