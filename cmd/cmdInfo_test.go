package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestInfoDoesNotPrintSecret pins that `homebase info` never prints the repo secret.
//
// HomebaseTOML.Secret is the age-encrypted form of the passphrase that
// `homebase crypt` uses to encrypt module files (cypher.EncryptByPassphrase). The
// info command used to marshal the whole Configuration struct, so its JSON carried
// that ciphertext -- and the config also points at the repo holding the *.crypt
// files it protects. Pasting an `info` dump into a bug report therefore shipped the
// encrypted key alongside the ciphertext it unlocks: recoverable offline once the
// passphrase is weak, and unrecoverable-by-rotation for anyone who already has it.
//
// The dotfiles in this repo call no `homebase info`, so nothing consumes the removed
// field.
func TestInfoDoesNotPrintSecret(t *testing.T) {
	cfg, repo := newTestConfig(t)
	const sentinel = "YWdlLWVuY3J5cHRpb24tVEVTVElORy1OT1QtQS1SRUFMLUtFWQ"
	cfg.HomebaseTOML.Secret = sentinel

	root := &cobra.Command{Use: "homebase"}
	if err := newCmdInfo(root, cfg); err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"info"})

	out, err := captureStdout(t, func() error { return root.Execute() })
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(out, sentinel) {
		t.Errorf("`homebase info` printed the encrypted repo secret:\n%s", out)
	}
	// the key itself must be gone, not just emptied: a bare "Secret": "" tells a
	// reader the field exists and that homebase holds key material. Note the quotes:
	// a loose substring here matches this test's own TempDir name.
	if strings.Contains(out, `"Secret"`) || strings.Contains(out, `"secret"`) {
		t.Errorf("`homebase info` output still carries a secret key:\n%s", out)
	}

	// the point of the command is diagnostics: the rest of the config must still print
	for _, want := range []string{"HomebaseVar", repo, "ShellTemplatesDir"} {
		if !strings.Contains(out, want) {
			t.Errorf("`homebase info` output lost %q -- it should print everything but the secret:\n%s", want, out)
		}
	}
}
