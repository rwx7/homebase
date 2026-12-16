package cmd

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rwx7/homebase/pkg/config"
)

// newRowProfile builds the two rows the command has to format: one enabled
// module with a shadowed enable script and a warning, and one disabled by the
// caller. No repo needed: moduleRows reads the struct.
func newRowProfile() *config.Profile {
	return &config.Profile{
		RepoDir: "/home/u/.dotfiles",
		Modules: []*config.Module{
			{
				Name: "zsh",
				Path: "/home/u/.dotfiles/zsh",
				ApplyTOML: &config.ApplyTOML{
					EnabledScript: "_enabled.sh",
					ExplicitApply: true,
				},
				Enabled:        false,
				DisabledReason: "shadowed by the enabled key",
				ScriptShadowed: true,
				Scripts: config.Scripts{
					config.EnvRole: []config.Script{
						{Module: "zsh", Name: "_env-10.sh", Path: "/home/u/.dotfiles/zsh/_env-10.sh", Priority: 10},
						{Module: "zsh", Name: "_env.sh", Path: "/home/u/.dotfiles/zsh/_env.sh", Priority: 99},
					},
				},
			},
			{
				Name:    "bun",
				Path:    "/home/u/.dotfiles/bun",
				Enabled: true,
				Scripts: config.Scripts{
					config.ConfigRole: []config.Script{{Module: "bun", Name: "_config.sh", Path: "/home/u/.dotfiles/bun/_config.sh", Priority: 99}},
				},
			},
		},
	}
}

func TestModuleRows(t *testing.T) {
	body, err := json.Marshal(moduleRows(newRowProfile()))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(body)

	// A key rename here is a contract change: a jq filter over
	// homebase_meta.json depends on these names.
	for _, key := range []string{`"name":"zsh"`, `"path":"/home/u/.dotfiles/zsh"`,
		`"enabled":false`, `"disabled_reason":"shadowed by the enabled key"`,
		`"script_shadowed":true`, `"explicit_apply":true`, `"enabled_script":"_enabled.sh"`,
		`"apply":`, `"completion":`, `"config":`, `"env":`,
	} {
		if !strings.Contains(doc, key) {
			t.Errorf("document does not carry %s", key)
		}
	}

	// Every role key exists even when the module has none of that kind: a
	// reader indexes all four, and a missing key reads as a different thing
	// than an empty list.
	var got []struct {
		Name    string `json:"name"`
		Scripts map[string][]struct {
			Module string `json:"module"`
			Name   string `json:"name"`
			Slot   int    `json:"slot"`
		} `json:"scripts"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 {
		t.Fatalf("modules = %d rows, want 2 (a disabled module keeps its row)", len(got))
	}
	zsh := got[0]
	for _, role := range []string{"apply", "env", "config", "completion"} {
		if _, ok := zsh.Scripts[role]; !ok {
			t.Errorf("scripts.%s is missing, want an empty list rather than no key", role)
		}
	}

	env := zsh.Scripts["env"]
	if len(env) != 2 || env[0].Name != "_env-10.sh" || env[0].Slot != 10 || env[1].Slot != 99 {
		t.Errorf("env rows = %+v, want the 10 slot before the default", env)
	}
	if env[0].Module != "zsh" {
		t.Errorf("env row does not name its module: %+v", env[0])
	}
	if empty := zsh.Scripts["config"]; len(empty) != 0 {
		t.Errorf("config rows = %+v, want an empty list", empty)
	}
}

func TestModuleRowsOmitsEmptyFields(t *testing.T) {
	profile := newRowProfile()
	body, err := json.Marshal(moduleRows(profile))
	if err != nil {
		t.Fatal(err)
	}

	// Pointer fields tell an omitted key from an empty one. An empty reason
	// would say "disabled for no reason" to a reader that checks for the key.
	var rows []struct {
		EnabledScript  string  `json:"enabled_script"`
		DisabledReason *string `json:"disabled_reason"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].DisabledReason == nil {
		t.Error("a disabled module lost its reason key")
	}
	if rows[1].DisabledReason != nil {
		t.Errorf("an enabled module carries disabled_reason = %q", *rows[1].DisabledReason)
	}
	if rows[1].EnabledScript != "" {
		t.Errorf("a module with no enable script carries enabled_script = %q", rows[1].EnabledScript)
	}
}

func TestModulesCommandRuns(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	writeTestModule(t, repo, "bun", map[string]string{"_env.sh": ""})

	out, err := captureStdout(t, func() error {
		return cliCommand([]string{"modules", "--json"}, cfg)
	})
	if err != nil {
		t.Errorf("the machine view failed: %v", err)
	}

	if !strings.Contains(out, `"modules"`) || !strings.Contains(out, `"name": "bun"`) {
		t.Errorf("stdout does not look like the document: %s", out)
	}
}

func TestModulesCommandReportsDiscoveryErrors(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	writeTestModule(t, repo, "bad", map[string]string{
		"_env.sh":     "",
		"_apply.toml": "[priority]\n\"_not_there.sh\" = 5\n",
	})

	err := cliCommand([]string{"modules", "--json"}, cfg)
	if err == nil || !strings.Contains(err.Error(), "_not_there.sh") {
		t.Errorf("a broken [priority] key went unreported: %v", err)
	}
}

func TestModuleRowsCarryNormalizedShells(t *testing.T) {
	profile := newRowProfile()
	profile.Modules[0].Shells = []string{"zsh"}
	profile.Modules[1].Shells = []string{config.AllShells}

	body, err := json.Marshal(moduleRows(profile))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(body)

	// The document reports the same normalized list the generated scripts decide
	// from, so a person reading it asks one question of it: a module that named no
	// shell says ["ALL"] rather than leaving the key out and letting a jq filter
	// guess what an absent list means.
	for _, key := range []string{`"shells":["zsh"]`, `"shells":["ALL"]`} {
		if !strings.Contains(doc, key) {
			t.Errorf("row document lacks %s, got %s", key, doc)
		}
	}

	// The run no longer hands down a verdict about who belongs: the shells are the
	// data and the templates decide, so there is no exclusion to report.
	if strings.Contains(doc, "excluded") {
		t.Errorf("a module row still reports an exclusion verdict, got %s", doc)
	}
}

// TestModulesCommandNamesItsRunShells: the top-level shells array is the list this
// run builds output for, so a reader can tell which loaders a row's shells feed.
// It is the resolved list, not the raw key: --shell narrows it, and a run that
// named nothing leaves it as every shell homebase has templates for.
func TestModulesCommandNamesItsRunShells(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	cfg.HomebaseTOML.Shells = []string{"zsh", "bash"}
	writeTestModule(t, repo, "bun", map[string]string{"_env.sh": ""})
	writeTestModule(t, repo, "bashy", map[string]string{
		"_env.sh":     "",
		"_apply.toml": "shells = [\"bash\"]\n",
	})

	out, err := captureStdout(t, func() error {
		return cliCommand([]string{"modules", "--json"}, cfg)
	})
	if err != nil {
		t.Fatal(err)
	}

	var doc struct {
		Modules []map[string]any `json:"modules"`
		Shells  []string         `json:"shells"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("modules output is not the document: %v\n%s", err, out)
	}

	if !slices.Equal(doc.Shells, []string{"zsh", "bash"}) {
		t.Errorf("shells = %q, want the run's resolved list [zsh bash]", doc.Shells)
	}

	rows := map[string][]string{}
	for _, row := range doc.Modules {
		rows[fmt.Sprint(row["name"])] = stringList(t, row["shells"])
	}
	if got := rows["bun"]; !slices.Equal(got, []string{config.AllShells}) {
		t.Errorf("bun row shells = %q, want [%s]: an untagged module belongs to every shell", got, config.AllShells)
	}
	if got := rows["bashy"]; !slices.Equal(got, []string{"bash"}) {
		t.Errorf("bashy row shells = %q, want [bash]", got)
	}

	// Nothing in the document claims a module was excluded, and no disabled_reason
	// borrows the shell question: that answer belongs to the generated scripts.
	if strings.Contains(out, "excluded") {
		t.Errorf("the document still reports an exclusion, got %s", out)
	}
	for _, row := range doc.Modules {
		if reason, _ := row["disabled_reason"].(string); strings.Contains(reason, "shells") {
			t.Errorf("%v carries a shells verdict in disabled_reason: %q", row["name"], reason)
		}
	}

	// --shell narrows the run, and the document names the narrowed list.
	out, err = captureStdout(t, func() error {
		return cliCommand([]string{"modules", "--shell", "zsh", "--json"}, cfg)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("modules output is not the document: %v\n%s", err, out)
	}
	if !slices.Equal(doc.Shells, []string{"zsh"}) {
		t.Errorf("shells with --shell zsh = %q, want [zsh]", doc.Shells)
	}
}
