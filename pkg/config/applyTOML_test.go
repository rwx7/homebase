package config

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeApplyTOML drops a _apply.toml body into a temp dir and returns the path.
func writeApplyTOML(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "_apply.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// captureStdout returns what f printed to os.Stdout.
func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	ended := make(chan string)
	go func() {
		var buf bytes.Buffer
		io.Copy(&buf, r)
		ended <- buf.String()
	}()

	os.Stdout = w
	f()
	w.Close()
	os.Stdout = original

	out := <-ended
	r.Close()
	return out
}

func TestApplyTOMLMetadata(t *testing.T) {
	path := writeApplyTOML(t, "enabled_script = \"_enabled.sh\"\n"+
		"enabled = false\n"+
		"[priority]\n\"_apply.sh\" = 10\n\"_env-late.sh\" = 200\n")

	at, err := NewApplyTOML(path)
	if err != nil {
		t.Fatal(err)
	}

	if got := at.Priority["_apply.sh"]; got != 10 {
		t.Errorf(`Priority["_apply.sh"] = %d, want 10`, got)
	}
	if got := at.Priority["_env-late.sh"]; got != 200 {
		t.Errorf(`Priority["_env-late.sh"] = %d, want 200`, got)
	}
	if at.EnabledScript != "_enabled.sh" {
		t.Errorf("EnabledScript = %q, want %q", at.EnabledScript, "_enabled.sh")
	}
	if at.Enabled == nil {
		t.Fatal("Enabled = nil, want a pointer to false")
	}
	if *at.Enabled {
		t.Error("*Enabled = true, want false")
	}
}

func TestApplyTOMLDefaultsWithoutTheKeys(t *testing.T) {
	at, err := NewApplyTOML(writeApplyTOML(t, `version = "1"`+"\n"))
	if err != nil {
		t.Fatal(err)
	}

	// absent means the enable script governs, so nil is the only honest answer.
	if at.Enabled != nil {
		t.Errorf("Enabled = %v, want nil", *at.Enabled)
	}
	if at.EnabledScript != "" {
		t.Errorf("EnabledScript = %q, want empty", at.EnabledScript)
	}
	if len(at.Priority) != 0 {
		t.Errorf("Priority = %v, want empty", at.Priority)
	}
}

func TestSaveKeepsExplicitFalse(t *testing.T) {
	path := writeApplyTOML(t, "enabled = false\n")

	at, err := NewApplyTOML(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := at.Save(); err != nil {
		t.Fatal(err)
	}

	// A toggle that writes false and reads back "absent, therefore enabled" is
	// a lie, so false has to survive Save()'s whole-file rewrite.
	again, err := NewApplyTOML(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Enabled == nil {
		t.Fatal("Enabled = nil after Save(), want a pointer to false")
	}
	if *again.Enabled {
		t.Error("Enabled = true after Save(), want false")
	}
}

func TestApplyTOMLShells(t *testing.T) {
	at, err := NewApplyTOML(writeApplyTOML(t, "shells = [\"bash\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := at.Shells(); len(got) != 1 || got[0] != "bash" {
		t.Errorf("Shells() = %v, want [bash]", got)
	}

	// An absent key means every shell, and ALL is how that answer is spelled for
	// every consumer. The declared value stays empty, because Save() must not
	// invent a key nobody typed.
	at, err = NewApplyTOML(writeApplyTOML(t, "version = \"1\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := at.Shells(); len(got) != 1 || got[0] != AllShells {
		t.Errorf("Shells() = %v, want [%s]", got, AllShells)
	}
	if at.DeclaredShells != nil {
		t.Errorf("DeclaredShells = %v, want nil: Save() would write a key the module never declared", at.DeclaredShells)
	}

	_, err = NewApplyTOML(writeApplyTOML(t, "shellz = [\"bash\"]\n"))
	if err == nil || !strings.Contains(err.Error(), "shellz") {
		t.Errorf("a shells-like typo went unreported: %v", err)
	}
}

func TestSaveOmitsAbsentShells(t *testing.T) {
	path := writeApplyTOML(t, "version = \"1\"\n")

	at, err := NewApplyTOML(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := at.Save(); err != nil {
		t.Fatal(err)
	}

	// Save() rewrites the whole file, so a shells key it invents lands in every
	// module an unrelated edit touches, and there it reads as "applies nowhere".
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "shells") {
		t.Errorf("Save() wrote %q, want no shells key at all", string(b))
	}
}

func TestUnknownKeyIsReportedOnce(t *testing.T) {
	// enabled_scrip is a typo of enabled_script: it must not be ignored.
	var at *ApplyTOML
	var err error
	printed := captureStdout(t, func() {
		at, err = NewApplyTOML(writeApplyTOML(t, "enabled_scrip = \"x\"\n"))
	})

	if err == nil {
		t.Fatal("NewApplyTOML with an unknown key = nil error, want an error")
	}
	if at != nil {
		t.Errorf("NewApplyTOML returned %v with a parse error, want nil", at)
	}
	if printed != "" {
		t.Errorf("the error was also printed (stdout: %q), want it reported once through the error", printed)
	}
	if !strings.Contains(err.Error(), "enabled_scrip") {
		t.Errorf("error %q does not name the offending key", err)
	}
}
