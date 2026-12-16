package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSplitFormatArgKeepsPathWhole: apply_file_format and exec_string_format are
// printf-ish command templates. The path substituted into %s must arrive as one
// argv word, so a repo under a directory with a space still runs the script
// instead of exec'ing the first half of the path.
func TestSplitFormatArgKeepsPathWhole(t *testing.T) {
	cases := []struct {
		name   string
		format string
		arg    string
		want   []string
	}{
		{
			name:   "path with a space stays one argument",
			format: "/usr/bin/env bash %s",
			arg:    "/tmp/space repo/m/_enabled.sh",
			want:   []string{"/usr/bin/env", "bash", "/tmp/space repo/m/_enabled.sh"},
		},
		{
			name:   "argument after the placeholder",
			format: "/usr/bin/env bash -c %s run",
			arg:    "/tmp/space repo/loader",
			want:   []string{"/usr/bin/env", "bash", "-c", "/tmp/space repo/loader", "run"},
		},
		{
			name:   "format with no placeholder passes the argument through",
			format: "/usr/bin/env bash",
			arg:    "/tmp/plain",
			want:   []string{"/usr/bin/env", "bash", "/tmp/plain"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SplitFormatArg(tc.format, tc.arg)
			if len(got) != len(tc.want) {
				t.Fatalf("SplitFormatArg(%q, %q) = %q, want %q", tc.format, tc.arg, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("SplitFormatArg(%q, %q) = %q, want %q", tc.format, tc.arg, got, tc.want)
				}
			}
		})
	}
}

// TestProfileRunsEnableScriptUnderAPathWithASpace: discovery asks a module's
// enabled_script through apply_file_format. A repo path holding a space used to
// split into two argv words, so bash reported "command not found" and the module
// came back disabled with reason "enabled_script exited 127" — the module was
// switched off by its own path.
func TestProfileRunsEnableScriptUnderAPathWithASpace(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "space repo")
	if err := os.MkdirAll(filepath.Join(repo, "m"), 0o755); err != nil {
		t.Fatal(err)
	}

	marker := filepath.Join(repo, "m", "ran.marker")
	enabled := "#!/usr/bin/env bash\ntouch \"" + marker + "\"\nexit 0\n"
	write := func(path, body string, mode os.FileMode) {
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(repo, "m", "_enabled.sh"), enabled, 0o755)
	write(filepath.Join(repo, "m", "_apply.toml"), "enabled_script = \"_enabled.sh\"\n", 0o644)
	write(filepath.Join(repo, "m", "_env.sh"), "", 0o755)

	shellDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(shellDir, "shell.toml"), []byte(testShellTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	shell, err := NewShellTOML("", shellDir)
	if err != nil {
		t.Fatal(err)
	}

	profile, err := NewProfile(shell, repo, DefaultFilePriority, nil)
	if err != nil {
		t.Fatal(err)
	}

	mod := profile.GetModule("m")
	if mod == nil {
		t.Fatalf("module m not discovered in %q, modules: %v", repo, profile.Modules)
	}
	if !mod.Enabled {
		t.Errorf("module disabled on a repo path with a space: %s", mod.DisabledReason)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("enabled_script never ran: %v", err)
	}
}
