package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rwx7/homebase/pkg/config"
)

func TestApplyRenderExternalRenderer(t *testing.T) {
	dir := t.TempDir()

	cfg := &config.Configuration{
		RepoDir: dir,
		HomebaseTOML: &config.HomebaseTOML{
			TemplateRenderers: map[string]string{".j2": "cp {{SOURCE}} {{TARGET}}"},
		},
	}

	if err := os.WriteFile(filepath.Join(dir, "in.txt.j2"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	moduleTOML := &config.ApplyTOML{Renders: map[string]string{"out.txt": "in.txt.j2"}}
	if err := applyRender(cfg, moduleTOML, dir); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("external renderer output = %q, want %q", got, "hello")
	}
}

func TestApplyRenderUnknownRendererFails(t *testing.T) {
	dir := t.TempDir()

	cfg := &config.Configuration{
		RepoDir: dir,
		HomebaseTOML: &config.HomebaseTOML{
			TemplateRenderers: map[string]string{".j2": "false"},
		},
	}

	if err := os.WriteFile(filepath.Join(dir, "in.tmpl"), []byte(`{{ "rendered" }}`), 0o644); err != nil {
		t.Fatal(err)
	}

	moduleTOML := &config.ApplyTOML{Renders: map[string]string{"out.txt": "in.tmpl"}}
	if err := applyRender(cfg, moduleTOML, dir); err == nil {
		t.Fatal("expected an error for a source extension without a configured renderer")
	}
}
