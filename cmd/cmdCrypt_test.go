package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rwx7/homebase/pkg/config"
)

// TestEnsureDirectiveNamesThePrefixedScript: the old code globbed "apply*.sh",
// which never matches a prefixed repo's _apply.sh, so the directive was
// silently never written.
func TestEnsureDirectiveNamesThePrefixedScript(t *testing.T) {
	cfg, repo := newTestConfig(t)

	moduleDir := filepath.Join(repo, "mod")
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	applyBase := cfg.ShellTOML.Spec(config.ApplyRole).Out
	applyScript := filepath.Join(moduleDir, applyBase)
	if err := os.WriteFile(applyScript, []byte("#!/usr/bin/env bash\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := ensureDirectiveInApplyScript(cfg, moduleDir); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(applyScript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "homebase apply --toml .") {
		t.Errorf("the apply directive was not added to %s:\n%s", applyBase, body)
	}
}
