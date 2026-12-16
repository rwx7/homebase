/*
Copyright © 2023 NAME HERE <EMAIL ADDRESS>
*/
package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/spf13/cobra"
)

type modulesCmd struct {
	*cobra.Command
	config *config.Configuration
	flags  struct {
		isJSON bool
	}
}

// scriptRow is one module file and the load slot it claims. These keys are this
// document's own (§9.11): the template payload of §16.1/§16.2 uses the Go field
// names (`Name`, `Script`), so a jq filter comparing the two has to line the
// cases up itself.
type scriptRow struct {
	Module string `json:"module"`
	Name   string `json:"name"`
	Slot   int    `json:"slot"`
}

type moduleRow struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	Enabled        bool   `json:"enabled"`
	DisabledReason string `json:"disabled_reason,omitempty"`
	ExplicitApply  bool   `json:"explicit_apply"`
	EnabledScript  string `json:"enabled_script,omitempty"`
	ScriptShadowed bool   `json:"script_shadowed"`
	// Shells is the module's normalized list, never empty and always present: the
	// same value the generated scripts decide from, so a reader testing one element
	// of it asks the question a template asks. An absent key would leave "every
	// shell" and "belongs nowhere" looking identical to a jq filter.
	Shells   []string               `json:"shells"`
	Warnings []string               `json:"warnings,omitempty"`
	Scripts  map[string][]scriptRow `json:"scripts"`
}

// moduleRoles are the keys of the scripts object, in the order the roles load.
// All four are always present, so a reader never has to tell apart an empty
// role and no role.
var moduleRoles = []struct {
	Name string
	Role config.Role
}{
	{"apply", config.ApplyRole},
	{"env", config.EnvRole},
	{"config", config.ConfigRole},
	{"completion", config.CompletionRole},
}

// moduleRows is the whole formatting surface: the command marshals it, and the
// test checks it without a repo.
func moduleRows(p *config.Profile) []moduleRow {
	// One lookup per role; the rows keep their load order, so grouping them
	// back by module gives each module the same order it claims.
	byRole := make(map[config.Role][]config.RoleScript, len(moduleRoles))
	for _, role := range moduleRoles {
		byRole[role.Role] = p.RoleScripts(role.Role, nil)
	}

	rows := make([]moduleRow, 0, len(p.Modules))
	for _, m := range p.Modules {
		row := moduleRow{
			Name:           m.Name,
			Path:           m.Path,
			Enabled:        m.Enabled,
			DisabledReason: m.DisabledReason,
			ScriptShadowed: m.ScriptShadowed,
			Scripts:        make(map[string][]scriptRow, len(moduleRoles)),
		}
		if m.ApplyTOML != nil {
			row.ExplicitApply = m.ApplyTOML.ExplicitApply
			row.EnabledScript = m.ApplyTOML.EnabledScript
		}
		// The normalized list, not what the module wrote: reporting the declared
		// form would make every reader repeat the [ALL] collapse, and discovery
		// already did it once. Writing the module's toml back keeps using the
		// declared value, so this document never invents a key the owner did not.
		row.Shells = config.NormalizeShells(m.Shells)

		for _, role := range moduleRoles {
			scripts := []scriptRow{}
			for _, entry := range byRole[role.Role] {
				if entry.Module != m.Name {
					continue
				}
				scripts = append(scripts, scriptRow{
					Module: entry.Module,
					Name:   entry.Name,
					Slot:   entry.Priority,
				})
			}
			row.Scripts[role.Name] = scripts
		}

		rows = append(rows, row)
	}

	return rows
}

func newCmdModules(parent *cobra.Command, cfg *config.Configuration) error {
	mc := &modulesCmd{config: cfg}

	cmd := &cobra.Command{
		Use:   "modules",
		Short: "Print the module profile as JSON",
		Example: `  # the rows a TUI or a CI job reads
  homebase modules --json | jq '.modules[] | select(not .enabled)'`,
		RunE: mc.runE,
	}

	// JSON is the only output format, and the flag names the surface instead
	// of selecting it: no table mode exists yet, and the machine view is the
	// reason the command exists.
	cmd.Flags().BoolVar(&mc.flags.isJSON, "json", true, "print the machine-readable profile")

	mc.Command = cmd
	parent.AddCommand(cmd)
	return nil
}

func (mc *modulesCmd) runE(cmd *cobra.Command, args []string) error {
	if err := mc.config.LoadProfile(); err != nil {
		return err
	}
	profile := mc.config.Profile

	// The document names the shells this run builds output for, so a reader can
	// tell which loaders these rows feed. It is the resolved list: --shell narrows
	// it, and a run that named none gets every shell homebase has templates for.
	// An empty list would be a run that builds nothing, which NewHomebaseTOML
	// refuses, and null would leave the whole thing unreadable to a jq filter.
	names := mc.config.SelectedShells()
	if names == nil {
		names = []string{}
	}

	body, err := json.MarshalIndent(map[string]any{"modules": moduleRows(profile), "shells": names}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(body))

	return nil
}
