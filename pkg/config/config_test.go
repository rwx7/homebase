package config

import "testing"

func TestInitBootstrapToleratesMissingRepoDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HOMEBASE_VAR", "")
	t.Setenv("DOTFILES", "")
	cfg := &Configuration{}
	if err := cfg.InitBootstrap(); err != nil {
		t.Fatalf("InitBootstrap over a missing repo: %v", err)
	}
	if cfg.RepoDir == "" {
		t.Error("RepoDir empty; want the resolved default")
	}
}
