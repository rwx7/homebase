package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rwx7/homebase/internal/assets"
	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/util"
)

// TestBashSkeletonSelectsBash: `init --shell bash` copies skeletons/bash
// verbatim, so what a user gets must be a repo homebase can actually read, with
// bash selected as its shell and a bash module script to scaffold into.
func TestBashSkeletonSelectsBash(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "repo")
	if err := util.CopyFS(assets.GetEmbeddedFS(), assets.Resolve("skeletons/bash"), dest); err != nil {
		t.Fatal(err)
	}

	homebase, err := config.NewHomebaseTOML(dest)
	if err != nil {
		t.Fatal(err)
	}
	if got := homebase.Shells; len(got) != 1 || got[0] != "bash" {
		t.Errorf("skeleton shells = %q, want [bash]", got)
	}
	if _, err := os.Stat(filepath.Join(dest, "bash", "_config.bash")); err != nil {
		t.Errorf("skeleton module script: %v", err)
	}
}
