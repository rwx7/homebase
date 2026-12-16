package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const testShellTOML = `load_profile = "load.sh"
apply_profile = "apply.sh"
apply_file_format = "/usr/bin/env bash %s"
prefix = "_"
[module_templates]
apply = "apply.sh=module/apply.sh"
env = "env.sh=module/env.sh"
config = "config.sh=module/config.sh"
completion = "completion.sh=module/completion.sh"
enabled_script = "enabled.sh=module/enabled.sh"
`

// writeTestRepo builds a repo whose module dirs hold the given files plus the
// given _apply.toml bodies, and returns it with the shell.toml to discover it.
func writeTestRepo(t *testing.T, modules map[string][]string, tomls map[string]string) (string, *ShellTOML) {
	t.Helper()
	return writeTestRepoShell(t, testShellTOML, modules, tomls)
}

// writeTestRepoShell is writeTestRepo with a caller's shell.toml body, for the
// cases that change apply_file_format.
func writeTestRepoShell(t *testing.T, shellBody string, modules map[string][]string, tomls map[string]string) (string, *ShellTOML) {
	t.Helper()

	repo := t.TempDir()
	for name, files := range modules {
		dir := filepath.Join(repo, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(""), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if body, ok := tomls[name]; ok {
			err := os.WriteFile(filepath.Join(dir, "_apply.toml"), []byte(body), 0o644)
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	shellDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(shellDir, "shell.toml"), []byte(shellBody), 0o644); err != nil {
		t.Fatal(err)
	}
	shell, err := NewShellTOML("", shellDir)
	if err != nil {
		t.Fatal(err)
	}

	return repo, shell
}

// discoverProfile discovers the fixture and hands back NewProfile's error, which
// the validation tests need to see.
func discoverProfile(t *testing.T, defaultPriority int, modules map[string][]string, tomls map[string]string) (*Profile, error) {
	t.Helper()
	repo, shell := writeTestRepo(t, modules, tomls)
	return NewProfile(shell, repo, defaultPriority, nil)
}

// discoverKnown discovers the fixture against the shell names homebase has
// templates for, which is the list a run's warnings are built from. A nil list
// means homebase has no template dirs at all, which is a list with no opinion in
// it.
func discoverKnown(t *testing.T, known []string, modules map[string][]string, tomls map[string]string) (*Profile, error) {
	t.Helper()
	repo, shell := writeTestRepo(t, modules, tomls)
	return NewProfile(shell, repo, 99, known)
}

// newTestProfile writes a repo whose module dirs hold the given files (empty,
// mode 0o755) and the given _apply.toml bodies, then discovers it.
func newTestProfile(t *testing.T, defaultPriority int, modules map[string][]string, tomls map[string]string) (*Profile, string) {
	t.Helper()

	repo, shell := writeTestRepo(t, modules, tomls)
	profile, err := NewProfile(shell, repo, defaultPriority, nil)
	if err != nil {
		t.Fatal(err)
	}
	return profile, repo
}

// enableFixture discovers one module named zsh whose _enabled.sh holds
// scriptBody (absent when empty) and whose _apply.toml holds tomlBody (absent
// when nil), with applyFileFormat replacing the shell.toml's apply dialect when
// it says to. noScripts asks for an otherwise empty module dir.
func enableFixture(t *testing.T, scriptBody string, tomlBody *string, applyFileFormat string, noScripts bool) (*Profile, string) {
	t.Helper()

	shellBody := testShellTOML
	if applyFileFormat != "" {
		shellBody = strings.Replace(shellBody,
			`apply_file_format = "/usr/bin/env bash %s"`,
			`apply_file_format = "`+applyFileFormat+`"`, 1)
	}

	repo := t.TempDir()
	moduleDir := filepath.Join(repo, "zsh")
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if !noScripts {
		if err := os.WriteFile(filepath.Join(moduleDir, "_env.sh"), []byte(""), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if scriptBody != "" {
		if err := os.WriteFile(filepath.Join(moduleDir, "_enabled.sh"), []byte(scriptBody), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if tomlBody != nil {
		if err := os.WriteFile(filepath.Join(moduleDir, "_apply.toml"), []byte(*tomlBody), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	_, shell := writeTestRepoShell(t, shellBody, nil, nil)
	profile, err := NewProfile(shell, repo, 99, nil)
	if err != nil {
		t.Fatal(err)
	}
	return profile, moduleDir
}

// ptr returns v as a value for the fixture's tomlBody pointer: nil means no
// _apply.toml at all, a pointer to "" means an empty one.
func ptr(v string) *string { return &v }

// names returns "<module>/<base>" rows, for readable want lists.
func names(steps []RoleScript) []string {
	out := make([]string, 0, len(steps))
	for _, s := range steps {
		out = append(out, s.Module+"/"+s.Name)
	}
	return out
}

func TestPrioritySlotsOrderAcrossModules(t *testing.T) {
	profile, _ := newTestProfile(t, 99,
		map[string][]string{"zsh": {"_env.sh", "_env-10.sh", "_env-a.sh", "_env-late.sh"}},
		map[string]string{"zsh": "[priority]\n\"_env-10.sh\" = 10\n\"_env-a.sh\" = 99\n\"_env-late.sh\" = 200\n"})

	// the two rows at the default slot 99 tiebreak on lowercased path, so
	// _env-a.sh ("-") sorts before _env.sh (".")
	want := []string{"zsh/_env-10.sh", "zsh/_env-a.sh", "zsh/_env.sh", "zsh/_env-late.sh"}
	if got := names(profile.RoleScripts(EnvRole, nil)); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("RoleScripts(env) = %v, want %v", got, want)
	}
}

func TestDefaultPriorityZeroIsEarliest(t *testing.T) {
	profile, _ := newTestProfile(t, 0,
		map[string][]string{"a": {"_env.sh"}, "b": {"_env.sh"}},
		map[string]string{"b": "[priority]\n\"_env.sh\" = 5\n"})

	// a[] has no [priority] entry and the configured default is 0, so it sorts
	// before b's explicit slot 5 — which the default 99 would not have done.
	want := []string{"a/_env.sh", "b/_env.sh"}
	if got := names(profile.RoleScripts(EnvRole, nil)); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("RoleScripts(env) = %v, want %v", got, want)
	}
}

func TestRoleScriptsHonoursTheDisableOverride(t *testing.T) {
	profile, _ := newTestProfile(t, 99, map[string][]string{"zsh": {"_env.sh"}}, nil)

	profile.DisableModules([]string{"zsh"}, "explicitly ignored by user")

	rows := profile.RoleScripts(EnvRole, nil)
	if len(rows) != 1 {
		t.Fatalf("RoleScripts(env) = %v, want one row", names(rows))
	}
	if rows[0].Enabled {
		t.Error("row Enabled = true, want false: a row that carried Enabled from discovery would hide the override")
	}
	if rows[0].DisabledReason != "explicitly ignored by user" {
		t.Errorf("DisabledReason = %q, want %q", rows[0].DisabledReason, "explicitly ignored by user")
	}
}

func TestPriorityValidation(t *testing.T) {
	cases := map[string]struct {
		key  string
		want string
	}{
		"missing file":       {`"_nope.sh" = 1`, "_nope.sh"},
		"not a role file":    {`"notes.md" = 5`, "notes.md"},
		"the toml itself":    {`"_apply.toml" = 10`, "_apply.toml"},
		"outside the module": {`"../x/_env.sh" = 1`, "../x/_env.sh"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// A typo must be reported before the module is switched on, so every
			// case also runs with the module disabled by its own metadata.
			for _, disabled := range []bool{false, true} {
				body := "[priority]\n" + tc.key + "\n"
				if disabled {
					body = "enabled = false\n" + body
				}
				_, err := discoverProfile(t, 99,
					map[string][]string{"zsh": {"_env.sh"}},
					map[string]string{"zsh": body})
				if err == nil {
					t.Errorf("disabled=%v: NewProfile = nil error, want one naming %q", disabled, tc.want)
					continue
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("disabled=%v: error %q does not name %q", disabled, err, tc.want)
				}
			}
		})
	}

	// A key that is not a plain file name is rejected whatever shape it has, so
	// a module can never read outside its own directory.
	for _, key := range []string{`"../x/_env.sh"`, `"_env.sh/../x"`, `"/abs/_env.sh"`} {
		_, err := discoverProfile(t, 99,
			map[string][]string{"zsh": {"_env.sh"}},
			map[string]string{"zsh": "[priority]\n" + key + " = 1\n"})
		if err == nil {
			t.Errorf("key %s: NewProfile = nil error, want one rejecting the path", key)
		} else if !strings.Contains(err.Error(), strings.Trim(key, `"`)) {
			t.Errorf("key %s: error %q does not name the key", key, err)
		}
	}
}

func TestNumberInFileNameIsInert(t *testing.T) {
	// The number in the name is inert now, and a file name never carries an
	// order again: it sorts at the repo default slot whatever the digits say.
	profile, _ := newTestProfile(t, 99, map[string][]string{"zsh": {"_env-10.sh"}}, nil)
	row := profile.RoleScripts(EnvRole, nil)[0]
	if row.Priority != 99 {
		t.Errorf("Priority = %d, want the default slot 99: the -10 in the name means nothing", row.Priority)
	}

	// A number is a fine character in a file name once [priority] owns the slot,
	// so the correct fix must not be punished.
	profile, _ = newTestProfile(t, 99,
		map[string][]string{"zsh": {"_env-10.sh"}},
		map[string]string{"zsh": "[priority]\n\"_env-10.sh\" = 4\n"})
	row = profile.RoleScripts(EnvRole, nil)[0]
	if row.Priority != 4 {
		t.Errorf("Priority = %d, want 4: the [priority] entry owns the slot", row.Priority)
	}
}

func TestEnableResolution(t *testing.T) {
	const enableScript = `enabled_script = "_enabled.sh"
`
	cases := map[string]struct {
		scriptBody   string
		tomlBody     *string
		fileFormat   string
		noScripts    bool
		wantEnabled  bool
		wantReason   string
		reasonPrefix bool
		wantShadowed bool
	}{
		"script says yes": {
			scriptBody:  "exit 0\n",
			tomlBody:    ptr(enableScript),
			wantEnabled: true,
		},
		"script says no": {
			scriptBody:  "exit 7\n",
			tomlBody:    ptr(enableScript),
			wantReason:  "enabled_script exited 7",
			wantEnabled: false,
		},
		// A missing interpreter is an exec failure, not an exit code, and the
		// text after the colon is Go's, not pinned, so only the prefix is checked.
		"interpreter cannot exec": {
			scriptBody:   "exit 0\n",
			tomlBody:     ptr(enableScript),
			fileFormat:   "hb-does-not-exist-interpreter %s",
			wantReason:   "enabled_script failed: ",
			reasonPrefix: true,
		},
		// /usr/bin/env keeps running and answers 127 for a missing program, so
		// this is the exit-code path, not an exec failure.
		"interpreter exits 127": {
			scriptBody: "exit 0\n",
			tomlBody:   ptr(enableScript),
			fileFormat: "/usr/bin/env hb-does-not-exist %s",
			wantReason: "enabled_script exited 127",
		},
		// The whole point of presence as the selector: the script answers no
		// and the key wins.
		"enabled key beats the script": {
			scriptBody:   "exit 1\n",
			tomlBody:     ptr(enableScript + "enabled = true\n"),
			wantEnabled:  true,
			wantShadowed: true,
		},
		"enabled key says no": {
			scriptBody:   "exit 0\n",
			tomlBody:     ptr(enableScript + "enabled = false\n"),
			wantReason:   "enabled = false in _apply.toml",
			wantShadowed: true,
		},
		"module with no scripts": {
			noScripts:  true,
			wantReason: "module does not contain any homebase scripts",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			profile, _ := enableFixture(t, tc.scriptBody, tc.tomlBody, tc.fileFormat, tc.noScripts)

			modules := profile.Modules
			if len(modules) != 1 {
				t.Fatalf("Modules = %v, want one module", names(nil))
			}
			module := modules[0]

			if module.Enabled != tc.wantEnabled {
				t.Errorf("Enabled = %v, want %v (reason: %q)", module.Enabled, tc.wantEnabled, module.DisabledReason)
			}
			if tc.reasonPrefix {
				if !strings.HasPrefix(module.DisabledReason, tc.wantReason) {
					t.Errorf("DisabledReason = %q, want prefix %q", module.DisabledReason, tc.wantReason)
				}
			} else if module.DisabledReason != tc.wantReason {
				t.Errorf("DisabledReason = %q, want %q", module.DisabledReason, tc.wantReason)
			}
			if module.ScriptShadowed != tc.wantShadowed {
				t.Errorf("ScriptShadowed = %v, want %v", module.ScriptShadowed, tc.wantShadowed)
			}
		})
	}
}

func TestEnabledKeyKeepsTheScriptFromRunning(t *testing.T) {
	repo := t.TempDir()
	marker := filepath.Join(repo, "marker")
	script := "touch " + marker + "\n"

	profile, _ := enableFixture(t, script, ptr(`enabled_script = "_enabled.sh"
enabled = false
`), "", false)

	// It is not enough to read the answer back: a subprocess per module startup
	// is the cost the design says it avoids.
	if _, err := os.Stat(marker); err == nil {
		t.Error("the enable script ran, want no run at all when enabled is present")
	}
	if profile.Modules[0].Enabled {
		t.Error("Enabled = true, want false")
	}
}

func TestEnabledScriptValidation(t *testing.T) {
	// A typo in the key is found before the module is switched on, so every case
	// also runs with enabled = false present.
	cases := map[string]string{
		"nope.sh":      `enabled_script = "nope.sh"`,
		"../x.sh":      `enabled_script = "../x.sh"`,
		"/tmp/x.sh":    `enabled_script = "/tmp/x.sh"`,
		"_env/../x.sh": `enabled_script = "_env/../x.sh"`,
	}

	for want, body := range cases {
		for _, forced := range []string{"", "enabled = false\n"} {
			repo, shell := writeTestRepoShell(t, testShellTOML,
				map[string][]string{"zsh": {"_env.sh", "_enabled.sh"}},
				map[string]string{"zsh": body + "\n" + forced})

			_, err := NewProfile(shell, repo, 99, nil)
			if err == nil {
				t.Errorf("%s (enabled forced=%v): NewProfile = nil error, want one naming the key", body, forced != "")
				continue
			}
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s (enabled forced=%v): error %q does not name %q", body, forced != "", err, want)
			}
		}
	}
}

func TestIgnoreOverrideBeatsEnabledTrue(t *testing.T) {
	profile, _ := enableFixture(t, "exit 0\n", ptr("enabled = true\n"), "", false)

	profile.DisableModules([]string{"zsh"}, "explicitly ignored by user")

	row := profile.RoleScripts(EnvRole, nil)[0]
	if row.Enabled {
		t.Error("Enabled = true after DisableModules, want false: --ignore only ever turns things off")
	}
	if row.DisabledReason != "explicitly ignored by user" {
		t.Errorf("DisabledReason = %q, want the override's reason", row.DisabledReason)
	}
}

func TestIgnoreNamesAreInert(t *testing.T) {
	// The files that used to switch a module off are now ordinary files: the
	// module keeps running and says nothing, because the name is not a role.
	for _, name := range []string{"_ignore", "_ignore.sh"} {
		profile, _ := newTestProfile(t, 99, map[string][]string{"zsh": {"_env.sh", name}}, nil)
		if !profile.Modules[0].Enabled {
			t.Errorf("%s switched the module off: %q", name, profile.Modules[0].DisabledReason)
		}
	}
}

const bashShellTOML = `load_profile = "load.bash"
apply_profile = "apply.sh"
apply_file_format = "/usr/bin/env bash %s"
prefix = "_"
[module_templates]
apply = "apply.sh=module/apply.sh"
env = "env.sh=module/env.sh"
config = "config.bash=module/config.bash"
completion = "completion.bash=module/completion.bash"
`

func TestBashShellDirNeverSeesZshScripts(t *testing.T) {
	repo, shell := writeTestRepoShell(t, bashShellTOML,
		map[string][]string{"m": {"_env.sh", "_config.zsh", "_config.bash", "_completion.zsh", "_completion.bash"}},
		nil)
	profile, err := NewProfile(shell, repo, DefaultFilePriority, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range profile.Modules {
		if m.Name != "m" {
			continue
		}
		for _, s := range m.Scripts.all() {
			names = append(names, s.Name)
		}
	}
	// Scripts.all() walks the roles in discovery order: apply, env, config,
	// completion.
	want := "_env.sh,_config.bash,_completion.bash"
	if got := strings.Join(names, ","); got != want {
		t.Errorf("bash discovery = %s, want %s", got, want)
	}
}

// A module has one [priority] table no matter how many shells the repo
// generates loaders for. atuin claims a slot for `_completion-100.zsh`; a bash
// profile never discovers that file, and must not fail because of it.
func TestPriorityKeyOfAnotherShellsFileStillDiscovers(t *testing.T) {
	repo, shell := writeTestRepoShell(t, bashShellTOML,
		map[string][]string{"atuin": {"_completion-100.zsh", "_completion.bash"}},
		map[string]string{"atuin": "[priority]\n\"_completion-100.zsh\" = 100\n"})

	profile, err := NewProfile(shell, repo, DefaultFilePriority, nil)
	if err != nil {
		t.Fatalf("bash discovery over a zsh priority key: %v", err)
	}

	rows := profile.RoleScripts(CompletionRole, nil)
	if len(rows) != 1 || rows[0].Name != "_completion.bash" {
		t.Errorf("bash completion rows = %v, want only _completion.bash", rows)
	}
}

func TestModuleMetadataIsValidatedWhateverItsShellsSay(t *testing.T) {
	// A typo must be reported whatever a module's shells say and whatever the run
	// builds, so a module cannot come back broken the day its shell joins a run.
	_, err := discoverKnown(t, []string{"bash", "zsh"},
		map[string][]string{"bash": {"_env.sh"}},
		map[string]string{"bash": "shells = [\"bash\"]\n[priority]\n\"_nope.sh\" = 1\n"})
	if err == nil || !strings.Contains(err.Error(), "_nope.sh") {
		t.Errorf("a [priority] typo went unreported: %v", err)
	}

	_, err = discoverKnown(t, []string{"bash", "zsh"},
		map[string][]string{"bash": {"_env.sh"}},
		map[string]string{"bash": "shells = []\n"})
	if err == nil {
		t.Error("shells = [] discovered clean, want it rejected whatever the run builds")
	}
}

func TestTomlOnlyModuleKeepsItsApplyRow(t *testing.T) {
	// A module applied only through its toml has that toml as its apply row, so
	// the apply pass has a row to print whatever the module's shells are. Nothing
	// about discovery depends on which shells the run happens to build.
	profile, err := discoverKnown(t, []string{"zsh", "bash"},
		map[string][]string{"bash": {}},
		map[string]string{"bash": "shells = [\"bash\"]\n"})
	if err != nil {
		t.Fatal(err)
	}

	rows := profile.RoleScripts(ApplyRole, nil)
	if len(rows) != 1 || rows[0].Name != "_apply.toml" {
		t.Fatalf("apply rows = %v, want the module toml to keep its row", names(rows))
	}
	if !rows[0].Enabled {
		t.Errorf("apply row = %+v, want an enabled row: nothing marks a row out any more", rows[0])
	}
	if !reflect.DeepEqual(rows[0].Shells, []string{"bash"}) {
		t.Errorf("apply row Shells = %v, want [bash]: the row carries the module's own list", rows[0].Shells)
	}
}

// TestModuleRowsCarryNormalizedShells pins the value every downstream consumer
// reads: a module that named no shell belongs to every shell, and ALL written
// alongside other names still means every shell, so a reader may test one element
// of the list rather than search it.
func TestModuleRowsCarryNormalizedShells(t *testing.T) {
	profile, _ := newTestProfile(t, 99,
		map[string][]string{"plain": {"_env.sh"}, "tagged": {"_env.sh"}, "wide": {"_env.sh"}},
		map[string]string{
			"tagged": "shells = [\"zsh\"]\n",
			"wide":   "shells = [\"ALL\",\"zsh\"]\n",
		})

	want := map[string][]string{
		"plain":  {AllShells},
		"tagged": {"zsh"},
		"wide":   {AllShells},
	}

	for name, wantShells := range want {
		module := profile.GetModule(name)
		if module == nil {
			t.Fatalf("module %s was never discovered", name)
		}
		if !reflect.DeepEqual(module.Shells, wantShells) {
			t.Errorf("%s: Shells = %v, want %v", name, module.Shells, wantShells)
		}
	}

	// A row repeats its module's list rather than the raw declaration, so the
	// generated scripts ask one question of it.
	for _, row := range profile.RoleScripts(EnvRole, nil) {
		if got, wantRow := row.Shells, want[row.Module]; !reflect.DeepEqual(got, wantRow) {
			t.Errorf("%s/%s: row Shells = %v, want %v", row.Module, row.Name, got, wantRow)
		}
	}
}

// TestUnmatchedShells is the once-per-run warning's computation: a module whose
// shells match none of the shells this run builds lands in no output homebase can
// generate, which is the typo case the deleted exclusion reason used to cover.
// ALL matches everything, and every other name matches exactly.
func TestUnmatchedShells(t *testing.T) {
	profile, err := discoverKnown(t, []string{"bash", "fish", "zsh"},
		map[string][]string{
			"allmod": {"_env.sh"},
			"wide":   {"_env.sh"},
			"zmod":   {"_env.sh"},
			"bmod":   {"_env.sh"},
			"fmod":   {"_env.sh"},
		},
		map[string]string{
			"wide": "shells = [\"ALL\"]\n",
			"zmod": "shells = [\"zsh\"]\n",
			"bmod": "shells = [\"bash\"]\n",
			"fmod": "shells = [\"fish\"]\n",
		})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name  string
		built []string
		want  []string
	}{
		{"every shell this run builds", []string{"bash", "fish", "zsh"}, nil},
		{"ALL and an untagged module are never unmatched", []string{"zsh"}, []string{"bmod=bash", "fmod=fish"}},
		{"a shell the run does not build leaves its module out", []string{"bash", "zsh"}, []string{"fmod=fish"}},
		{"a run building nothing serves only ALL modules", nil, []string{"bmod=bash", "fmod=fish", "zmod=zsh"}},
	} {
		if got := profile.UnmatchedShells(tc.built); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: UnmatchedShells(%v) = %v, want %v", tc.name, tc.built, got, tc.want)
		}
	}

	// A name differing only in case is not the shell it looks like. This profile
	// was given no list of known shells, so UnknownShells holds no opinion and
	// nothing but the exact comparison decides.
	caps, err := discoverKnown(t, nil,
		map[string][]string{"caps": {"_env.sh"}},
		map[string]string{"caps": "shells = [\"Zsh\"]\n"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := caps.UnmatchedShells([]string{"zsh", "bash"}), []string{"caps=Zsh"}; !reflect.DeepEqual(got, want) {
		t.Errorf("shells = [\"Zsh\"] against a [zsh bash] run: UnmatchedShells = %v, want %v", got, want)
	}
}
