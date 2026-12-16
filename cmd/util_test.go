package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRenderTemplateExternalRoutesByExtension: a template whose extension is
// configured in template_renderers renders through the external command,
// with the render data written to <generated_dir>/homebase_meta.json and the
// dir exposed as HB_GENERATED_DIR (the file persists for inspection, it is
// overwritten on every render).
func TestRenderTemplateExternalRoutesByExtension(t *testing.T) {
	cfg, repo := newTestConfig(t)
	cfg.HomebaseTOML.GeneratedDir = ".generated"
	// read the meta via the env var to prove it is set and resolvable;
	// HB_REPO_DIR must be the resolved repo dir
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": `sh -c 'test "$HB_REPO_DIR" = "` + repo + `" && test -n "$HB_GENERATED_DIR" && cp "$HB_GENERATED_DIR/homebase_meta.json" "$1"' x {{TARGET}}`,
	}

	tpl := filepath.Join(repo, "hello.j2")
	writeTestFile(t, tpl, "{{ .HomebaseVar }} is go template text")

	out, err := renderTemplate(cfg, filepath.Join(repo, ".generated"), tpl, map[string]any{"homebase_var": "DOTFILES"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"homebase_var": "DOTFILES"`) {
		t.Fatalf("external renderer did not receive the data: %s", out)
	}
	meta, err := os.ReadFile(filepath.Join(repo, ".generated", "homebase_meta.json"))
	if err != nil {
		t.Fatalf("meta file missing in generated dir: %v", err)
	}
	if !strings.Contains(string(meta), "DOTFILES") {
		t.Fatalf("unexpected meta content: %s", meta)
	}

	// extensions without a configured renderer have no built-in path: they
	// must fail instead of silently falling back
	gotpl := filepath.Join(repo, "hello.tmpl")
	writeTestFile(t, gotpl, "hi {{ .Name }}")
	if _, err := renderTemplate(cfg, filepath.Join(repo, ".generated"), gotpl, map[string]any{"Name": "world"}); err == nil {
		t.Fatal("expected an error for an extension without a configured renderer")
	}
}

// TestRenderExternalNilDataKeepsMeta: a render without data (module
// _apply.toml render tasks) must not overwrite the meta the running apply
// wrote for the shell templates.
func TestRenderExternalNilDataKeepsMeta(t *testing.T) {
	cfg, repo := newTestConfig(t)
	cfg.HomebaseTOML.GeneratedDir = ".generated"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": `cp "{{SOURCE}}" "{{TARGET}}"`,
	}

	genDir := filepath.Join(repo, ".generated")
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := []byte(`{"homebase_var": "DOTFILES"}`)
	if err := os.WriteFile(filepath.Join(genDir, "homebase_meta.json"), sentinel, 0o644); err != nil {
		t.Fatal(err)
	}

	tpl := filepath.Join(repo, "mod.j2")
	writeTestFile(t, tpl, "no data here")
	if _, err := renderTemplate(cfg, genDir, tpl, nil); err != nil {
		t.Fatal(err)
	}

	meta, err := os.ReadFile(filepath.Join(genDir, "homebase_meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(meta) != string(sentinel) {
		t.Fatalf("data-less render clobbered the apply meta: %s", meta)
	}
}

// TestModuleScriptTemplateReceivesPayload: the module script payload is the
// other half of the same contract (§16.3), and it is a map literal rather than
// a tagged struct, so nothing in the payload tests covers it. A key drifting
// back to PascalCase makes a generated module script cd into the wrong
// directory in silence.
func TestModuleScriptTemplateReceivesPayload(t *testing.T) {
	cfg, repo := newTestConfig(t)
	cfg.HomebaseTOML.GeneratedDir = ".generated"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}"}
	// set by hand the way config loading would set it, so an empty value in the
	// rendered script means a payload key went missing, not an unset fixture field
	cfg.HomebaseVar = "DOTFILES"

	if err := os.MkdirAll(filepath.Join(repo, "foobar"), 0o755); err != nil {
		t.Fatal(err)
	}
	tpl := filepath.Join(repo, "moduletpl", "config.bash.j2")
	// the set line is the module template's own half of the contract: it reads the meta
	// file homebase wrote for the render, exactly as the shipped one does.
	tplBody := "{% set meta = \"$HB_GENERATED_DIR/homebase_meta.json\" | x_parse -%}\n" +
		`cd "$DOTFILES/{{ meta.module }}" via {{ meta.homebase_var }}` + "\n"
	writeTestFile(t, tpl, tplBody)

	if err := writeModuleScript(cfg, "foobar", "moduletpl/config.bash.j2", "_config.bash"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(repo, "foobar", "_config.bash"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `cd "$DOTFILES/foobar" via DOTFILES`; !strings.Contains(string(body), want) {
		t.Errorf("module script payload did not reach the template, want %q in:\n%s", want, body)
	}
}
