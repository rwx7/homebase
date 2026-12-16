package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rwx7/homebase/pkg/config"
)

// The single-instance lock is taken before a Configuration exists, so it answers
// "which repo is this run?" on its own. It must answer with the same reader
// Configuration.Init uses, or two runs of one repo would not contend for one lock
// (and a run would guard a directory it is not working in).
func TestLockAndConfigurationResolveTheSameRepo(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", repo)

	cfg := &config.Configuration{TemplatesDir: ".homebase"}
	if err := cfg.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	if got := filepath.Dir(lockPath()); got != cfg.RepoDir {
		t.Errorf("lock directory = %q, but the run works in %q: one run, two answers", got, cfg.RepoDir)
	}
}

// A relative repo path is legal input, and both readers must resolve it the same
// way. Before audit item 8 the lock used the unexpanded string and the
// configuration absolutized it, so a `DOTFILES=.` run took its lock in one place
// and worked in another.
func TestLockAndConfigurationAgreeOnARelativeRepoPath(t *testing.T) {
	repo := t.TempDir()
	t.Chdir(repo)
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", ".")

	cfg := &config.Configuration{TemplatesDir: ".homebase"}
	if err := cfg.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	if got := filepath.Dir(lockPath()); got != cfg.RepoDir {
		t.Errorf("lock directory = %q, but the run works in %q", got, cfg.RepoDir)
	}
}

// A mistyped repo path must leave nothing behind. acquireLock used to MkdirAll the
// lock's own directory, which is the repo, so a typo created an empty repo
// directory and the run then failed reading homebase.toml inside it -- the SPEC §5
// step 4 error never fired, and the stray directory stayed.
func TestLockDoesNotCreateAMissingRepo(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "no-such-repo")
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", repo)

	lock, ok := holdInstanceLock()
	if !ok {
		t.Fatal("a missing repo refused the run at the lock; want it to reach the config check that names the variable")
	}
	if lock != nil {
		lock.Close()
		t.Fatal("a lock was taken inside a repo directory that does not exist")
	}
	if _, err := os.Stat(repo); err == nil {
		t.Errorf("holdInstanceLock created %q: a mistyped repo path must not leave a directory behind", repo)
	}
}
