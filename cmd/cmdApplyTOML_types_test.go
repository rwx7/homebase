package cmd

import (
	"path/filepath"
	"strings"
	"testing"
)

// badTypeModule is a module whose _apply.toml puts a number where a path belongs.
const badTypeModule = "[link]\n\"out\" = 42\n"

// TestBadApplyTOMLTypeFailsDiscovery: one _apply.toml cannot be an error to
// `apply` and invisible to `tidy`. The bad value is a type error, so discovery
// rejects the module and every command that reads the profile says so — before
// any of them can half-act on the file.
func TestBadApplyTOMLTypeFailsDiscovery(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	writeTestModule(t, repo, "m", map[string]string{"_apply.toml": badTypeModule})

	err := cfg.LoadProfile()
	if err == nil {
		t.Fatal("discovery accepted [link] \"out\" = 42; want a type error naming the file")
	}

	path := filepath.Join(repo, "m", "_apply.toml")
	for _, want := range []string{path, "link", "out", "quoted path"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("discovery error %q does not mention %q", err.Error(), want)
		}
	}
}

// TestBadApplyTOMLTypeAgreesAcrossCommands: apply and tidy must give the same
// answer for the same file. Before the typed maps, apply reported
// `invalid src for out: expected string, got int` while tidy printed
// "no _apply.toml targets found" and exited 0 — a wrong file that reads as clean
// to one command is how a target never gets gitignored.
func TestBadApplyTOMLTypeAgreesAcrossCommands(t *testing.T) {
	cfg, repo, _ := newTidyRepo(t)
	writeTestModule(t, repo, "m", map[string]string{"_apply.toml": badTypeModule})

	tidyOut, tidyErr := runTidy(t, cfg, "m")
	if tidyErr == nil {
		t.Errorf("tidy reported no error for [link] \"out\" = 42; it printed:\n%s", tidyOut)
	}
	if strings.Contains(tidyOut, "no _apply.toml targets found") {
		t.Errorf("tidy called a file holding a type error clean:\n%s", tidyOut)
	}

	// a second Configuration over the same repo, the way a second process would
	applyCfg, _ := newApplyTestConfigIn(t, repo)
	applyErr := applyCfg.LoadProfile()
	if applyErr == nil {
		t.Error("apply reported no error for the same file")
	}
	if tidyErr != nil && applyErr != nil && tidyErr.Error() != applyErr.Error() {
		t.Errorf("the two commands disagree:\n  tidy:  %v\n  apply: %v", tidyErr, applyErr)
	}
	for _, err := range []error{tidyErr, applyErr} {
		if err == nil {
			continue
		}
		for _, want := range []string{filepath.Join(repo, "m", "_apply.toml"), "out"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not mention %q", err.Error(), want)
			}
		}
	}
}
