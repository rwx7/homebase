package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRenderCommandQuotedPaths: the renderer command from homebase.toml
// template_renderers is POSIX-split (google/shlex) into program plus arguments; it
// is not handed to a shell. The split happens on the command template, and each
// {{SOURCE}}/{{TARGET}} is then substituted into the word it was found in, so an
// absolute path with a space stays one argument and the placeholders need no
// quoting -- which is normal for a dotfiles repo on macOS and for any module file
// named like "My Config".
//
// The quoted form is pinned as well, because it is what real repos already wrote
// and because shlex stays load-bearing rather than decorative: the Rust port needs
// the same word-splitting rule (the shlex/shell-words crate), not a
// strings.Fields call.
func TestRenderCommandQuotedPaths(t *testing.T) {
	for _, command := range []string{
		`cp "{{SOURCE}}" "{{TARGET}}"`, // what repos already wrote
		`cp {{SOURCE}} {{TARGET}}`,     // no quoting needed, and what fails if the
		// paths are substituted into the string before the split
	} {
		cfg, repo := newTestConfig(t)
		cfg.HomebaseTOML.GeneratedDir = ".generated"
		cfg.HomebaseTOML.TemplateRenderers = map[string]string{".j2": command}

		tpl := filepath.Join(repo, "My Config.j2")
		writeTestFile(t, tpl, "spaced path body")

		got, err := renderTemplate(cfg, filepath.Join(repo, ".generated"), tpl, nil)
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		if got != "spaced path body" {
			t.Errorf("%s: rendered %q, want the template content", command, got)
		}

		if _, err := os.Stat(tpl); err != nil {
			t.Errorf("%s: source template should still exist: %v", command, err)
		}
	}
}

// TestRenderCommandGluedPlaceholders: a renderer that puts both placeholders in one
// word, which is how the walrus form works (`{{TARGET}}={{SOURCE}}`), must keep
// them in that one word after substitution.
func TestRenderCommandGluedPlaceholders(t *testing.T) {
	cfg, repo := newTestConfig(t)
	cfg.HomebaseTOML.GeneratedDir = ".generated"

	// one argv word arrives, spaces and all; the probe records what it was given
	probe := filepath.Join(repo, "argv.sh")
	writeTestFile(t, probe, "#!/usr/bin/env bash\nprintf '%s' \"$1\" > \"$2\"\n")
	if err := os.Chmod(probe, 0o755); err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(repo, "argv.txt")
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": probe + " {{TARGET}}={{SOURCE}} " + seen,
	}

	tpl := filepath.Join(repo, "My Config.j2")
	writeTestFile(t, tpl, "body")

	if _, err := renderTemplate(cfg, filepath.Join(repo, ".generated"), tpl, nil); err != nil {
		t.Fatalf("glued placeholders: %v", err)
	}

	body, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("the renderer never ran: %v", err)
	}
	got := string(body)
	wantSrc := filepath.Join(repo, "My Config.j2")
	// One word holding both halves: the render target, "=", then the whole spaced
	// source path. Split apart, "$1" would end at the space.
	if !strings.HasSuffix(got, "="+wantSrc) {
		t.Errorf("renderer argv word = %q, want <target>=%q", got, wantSrc)
	}
}
