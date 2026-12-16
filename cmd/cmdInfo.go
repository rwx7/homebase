/*
Copyright © 2023 NAME HERE <EMAIL ADDRESS>
*/
package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/spf13/cobra"
)

type infoCmd struct {
	*cobra.Command
	config *config.Configuration
}

func newCmdInfo(parent *cobra.Command, cfg *config.Configuration) error {
	ic := &infoCmd{config: cfg}
	cmd := &cobra.Command{
		Use:   "info",
		Short: "Print homebase information",
		RunE:  ic.runE,
	}

	ic.Command = cmd
	parent.AddCommand(cmd)
	return nil
}

func (ic *infoCmd) runE(cmd *cobra.Command, args []string) error {
	homebaseVar := ic.config.HomebaseVar
	fmt.Println("Version")
	fmt.Printf("  %s\n", version)
	fmt.Println()
	fmt.Println("Environment")
	fmt.Printf("  HOMEBASE_VAR=\"%s\"\n", homebaseVar)
	fmt.Printf("  %s=\"%s\"\n", homebaseVar, os.Getenv(homebaseVar))

	fmt.Println()
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	fmt.Printf("Working Directory: %s\n", wd)

	fmt.Println()
	fmt.Println("Configuration")
	// printed with the stdlib directly: the old util.ToJSON wrapper took a
	// caller-chosen error string that no call site ever passed
	b, err := json.MarshalIndent(ic.config.Redacted(), "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	fmt.Println()

	return nil
}
