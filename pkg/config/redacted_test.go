package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestRedactedDropsBothSecrets covers the decrypted cache as well as the stored one.
// HomebaseTOML holds the plaintext passphrase in an unexported field, which
// encoding/json refuses to marshal -- but the field is still live memory holding the
// key, so Redacted zeroes it rather than relying on the encoder's rules. This is a
// package test precisely so the unexported field is reachable.
func TestRedactedDropsBothSecrets(t *testing.T) {
	ht := &HomebaseTOML{Version: "1", Secret: "ENCRYPTED-BLOB"}
	ht.plainRepoSecret = "PLAINTEXT-BLOB"
	cfg := &Configuration{HomebaseTOML: ht}

	got := cfg.Redacted()

	if got.HomebaseTOML == ht {
		t.Fatal("Redacted must copy HomebaseTOML, not share it")
	}
	if got.HomebaseTOML.Secret != "" {
		t.Errorf("Redacted kept the encrypted secret")
	}
	if got.HomebaseTOML.plainRepoSecret != "" {
		t.Errorf("Redacted kept the decrypted secret")
	}
	// diagnostics still work: this is what `homebase info` prints
	if got.HomebaseTOML.Version != "1" {
		t.Errorf("Redacted dropped non-secret config: %+v", got.HomebaseTOML)
	}
	// the live configuration must be untouched, or crypt would lose its key
	if ht.Secret != "ENCRYPTED-BLOB" || ht.plainRepoSecret != "PLAINTEXT-BLOB" {
		t.Errorf("Redacted mutated the live configuration: %q / %q", ht.Secret, ht.plainRepoSecret)
	}

	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"ENCRYPTED-BLOB", "PLAINTEXT-BLOB", "secret", "Secret"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("marshaling a redacted configuration still mentions %q:\n%s", leak, b)
		}
	}
}
