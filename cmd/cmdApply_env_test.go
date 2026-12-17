package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/rwx7/homebase/pkg/envmap"
)

func TestParseEnvAssignments(t *testing.T) {
	tests := []struct {
		name    string
		values  []string
		want    envmap.EnvMap
		wantErr string
	}{
		{
			name: "empty flag list is no overrides",
		},
		{
			name:   "key value pairs, empty values and equals in the value",
			values: []string{"HB_MODE=bootstrap", "EMPTY=", "A=1=2"},
			want:   envmap.EnvMap{"HB_MODE": "bootstrap", "EMPTY": "", "A": "1=2"},
		},
		{
			name:   "a later assignment wins",
			values: []string{"HB_MODE=regular", "HB_MODE=bootstrap"},
			want:   envmap.EnvMap{"HB_MODE": "bootstrap"},
		},
		{
			name:    "missing equals",
			values:  []string{"HB_MODE"},
			wantErr: `invalid --env "HB_MODE": want KEY=VALUE`,
		},
		{
			name:    "empty key",
			values:  []string{"=bootstrap"},
			wantErr: `invalid --env "=bootstrap": want KEY=VALUE`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseEnvAssignments(tt.values)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("parseEnvAssignments(%q) error = %v, want %q", tt.values, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseEnvAssignments(%q): %v", tt.values, err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("parseEnvAssignments(%q) = %#v, want %#v", tt.values, got, tt.want)
			}
			for key, want := range tt.want {
				if got[key] != want {
					t.Errorf("parseEnvAssignments(%q)[%q] = %q, want %q", tt.values, key, got[key], want)
				}
			}
		})
	}
}

func TestApplyEnvFlagIsRegistered(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)

	parent := &cobra.Command{}
	if err := newApplyCmd(parent, cfg); err != nil {
		t.Fatal(err)
	}
	if len(parent.Commands()) != 1 {
		t.Fatalf("newApplyCmd registered %d commands, want 1", len(parent.Commands()))
	}

	flag := parent.Commands()[0].Flags().Lookup("env")
	if flag == nil {
		t.Fatal("apply has no --env flag")
	}
	if flag.Shorthand != "e" {
		t.Errorf("--env shorthand = %q, want %q", flag.Shorthand, "e")
	}
	if flag.Value.Type() != "stringArray" {
		t.Errorf("--env type = %q, want stringArray", flag.Value.Type())
	}
}

// TestApplyEnvReachesApplyScript: the profile is the shell runner, so a value
// passed with -e must be visible to it (and therefore to the module scripts it
// runs). It is set on the session rather than in the parent process, so the flag
// cannot leak into anything else this homebase run does.
func TestApplyEnvReachesApplyScript(t *testing.T) {
	// Keep a developer's BASH_ENV from changing the environment under test.
	t.Setenv("BASH_ENV", "")

	cfg, repo := newApplyTestConfig(t)

	script := filepath.Join(repo, ".generated", "env-probe.sh")
	writeFile(t, script, "#!/usr/bin/env bash\nprintf '%s|%s' \"$HB_MODE\" \"$HB_EMPTY\" > \"$PWD/env.txt\"\n")
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}

	ac := &applyCmd{
		config: cfg,
		env:    envmap.EnvMap{"HB_MODE": "bootstrap", "HB_EMPTY": ""},
	}
	sess, err := ac.startSession()
	if err != nil {
		t.Fatalf("startSession: %v", err)
	}
	defer sess.close()

	if err := RunApplyProfile(cfg, sess, script); err != nil {
		t.Fatalf("RunApplyProfile: %v", err)
	}

	body, err := os.ReadFile(filepath.Join(repo, "env.txt"))
	if err != nil {
		t.Fatalf("the probe never ran: %v", err)
	}
	if got, want := string(body), "bootstrap|"; got != want {
		t.Errorf("script environment = %q, want %q", got, want)
	}
}

// TestApplyEnvOverridesPinnedDefaults: -e is the user naming a value outright, so
// it is applied after the pinned PATH and repo variables rather than silently
// losing to them. A key the flag does not name keeps its pinned value.
func TestApplyEnvOverridesPinnedDefaults(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)

	got := applyScriptEnv(cfg, envmap.EnvMap{
		"PATH":         "/custom/bin",
		"HOMEBASE_VAR": "CUSTOM_VAR",
	})
	joined := strings.Join(got, "\n")

	for _, want := range []string{"PATH=/custom/bin", "HOMEBASE_VAR=CUSTOM_VAR"} {
		if !slices.Contains(got, want) {
			t.Errorf("environment is missing %q:\n%s", want, joined)
		}
	}
	if slices.Contains(got, "PATH=/usr/local/bin:/usr/local/sbin:/usr/bin:/usr/sbin:/bin:/sbin") {
		t.Errorf("the pinned PATH survived an explicit override:\n%s", joined)
	}
}

// TestApplyScriptEnvPinsApplyMode: a shell that sourced the loader exports
// HB_MODE=load, and the apply profile now preserves an inherited HB_MODE so -e
// can set it. The environment must therefore replace that inherited value with
// apply, or a normal `homebase apply` from such a shell would run in load mode.
func TestApplyScriptEnvPinsApplyMode(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)
	t.Setenv("HB_MODE", "load")

	if got := applyScriptEnv(cfg); !slices.Contains(got, "HB_MODE=apply") {
		t.Errorf("HB_MODE was not pinned to apply:\n%s", strings.Join(got, "\n"))
	}
}

// TestApplyEnvHB_MODEThroughShippedProfile: the shipped apply profile exports
// HB_MODE=apply, which used to overwrite an inherited value. -e HB_MODE=bootstrap
// is the flag's motivating case, so it must reach the module apply scripts and
// not be reset by the runner on the way.
func TestApplyEnvHB_MODEThroughShippedProfile(t *testing.T) {
	// A developer's BASH_ENV is sourced by every non-interactive bash, including
	// the generated profile, and would put the ambient DOTFILES/HB_MODE back.
	t.Setenv("BASH_ENV", "")

	cfg, repo := shippedTemplateConfig(t, "zsh")

	writeTestModule(t, repo, "m", map[string]string{
		"+apply.sh": "#!/usr/bin/env bash\nprintf '%s' \"$HB_MODE\" > \"$PWD/hb_mode.txt\"\n",
	})
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")

	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}
	script, err := (&applyCmd{config: cfg}).buildModulesApplyer(applyGroupCase(cfg))
	if err != nil {
		t.Fatal(err)
	}

	ac := &applyCmd{config: cfg, env: envmap.EnvMap{"HB_MODE": "bootstrap"}}
	sess, err := ac.startSession()
	if err != nil {
		t.Fatalf("startSession: %v", err)
	}
	defer sess.close()

	if err := RunApplyProfile(cfg, sess, script); err != nil {
		t.Fatalf("RunApplyProfile: %v", err)
	}

	body, err := os.ReadFile(filepath.Join(repo, "m", "hb_mode.txt"))
	if err != nil {
		t.Fatalf("the module apply script never ran: %v", err)
	}
	if got, want := string(body), "bootstrap"; got != want {
		t.Errorf("module saw HB_MODE=%q, want %q", got, want)
	}
}
