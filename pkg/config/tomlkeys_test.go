package config

// The `toml:` struct tags are the whole statement of which keys a config file
// accepts: homebase.toml and shell.toml are decoded by go-toml straight into
// these structs, and apply.toml is decoded strictly into them. Nothing else
// writes the key names down, so a Rust port reproducing homebase has to produce
// exactly this set, and SPEC's tables have to agree with it. These tests pin all
// three sources together: struct tags, SPEC's key tables, and a literal list for
// `_apply.toml`, which SPEC describes in prose rather than a table.
//
// They also keep the noise out: a `comment:` tag duplicates the Go doc comment
// sitting above the field and nothing reads it, and an exported field with no
// `toml:` tag becomes an undocumented accepted key named after the Go field.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// structKeys reflects a config struct into the keys it accepts, plus the problems
// that make that list untrustworthy.
func structKeys(t *testing.T, v any, name string) []string {
	t.Helper()
	rt := reflect.TypeOf(v)
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	var keys, untagged, commented, unnamed []string
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if f.PkgPath != "" { // unexported: never a key
			continue
		}
		if tag := f.Tag.Get("comment"); tag != "" {
			commented = append(commented, f.Name+" (`"+tag+"`)")
		}
		tag, ok := f.Tag.Lookup("toml")
		if !ok {
			untagged = append(untagged, f.Name)
			continue
		}
		key := strings.Split(tag, ",")[0]
		if key == "-" {
			continue
		}
		if key == "" {
			unnamed = append(unnamed, f.Name)
			continue
		}
		keys = append(keys, key)
	}
	if len(commented) > 0 {
		t.Errorf("%s: fields carry an inert `comment:` tag (the doc comment above the field is the documentation): %s",
			name, strings.Join(commented, ", "))
	}
	if len(untagged) > 0 {
		t.Errorf("%s: exported fields with no `toml:` tag accept a key named after the Go field: %s",
			name, strings.Join(untagged, ", "))
	}
	if len(unnamed) > 0 {
		t.Errorf("%s: `toml:` tag names no key for: %s", name, strings.Join(unnamed, ", "))
	}
	sort.Strings(keys)
	return keys
}

func equal(want, got []string) bool {
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if want[i] != got[i] {
			return false
		}
	}
	return true
}

func missingAndExtra(want, got []string) ([]string, []string) {
	in := func(list []string, s string) bool {
		for _, v := range list {
			if v == s {
				return true
			}
		}
		return false
	}
	var missing, extra []string
	for _, w := range want {
		if !in(got, w) {
			missing = append(missing, w)
		}
	}
	for _, g := range got {
		if !in(want, g) {
			extra = append(extra, g)
		}
	}
	return missing, extra
}

// specKeyTable returns the first column of the key table under one SPEC heading,
// split into top-level keys and the dotted sub-keys of a table key.
func specKeyTable(t *testing.T, heading string) (keys, subKeys []string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "SPEC.md"))
	if err != nil {
		t.Fatalf("read SPEC.md: %v", err)
	}
	lines := strings.Split(string(b), "\n")
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "### ") && strings.Contains(l, heading) {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("SPEC.md has no section %q", heading)
	}
	pref := "| `"
	for i := start + 1; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "### ") || strings.HasPrefix(l, "## ") {
			break
		}
		if !strings.HasPrefix(l, pref) {
			continue
		}
		cell := strings.TrimPrefix(l, pref)
		name := strings.Split(cell, "`")[0]
		if name == "key" || name == "---" {
			continue
		}
		if top, sub, dotted := strings.Cut(name, "."); dotted {
			keys = append(keys, top)
			subKeys = append(subKeys, sub)
		} else {
			keys = append(keys, name)
		}
	}
	dedupe := func(list []string) []string {
		seen := map[string]bool{}
		var out []string
		for _, v := range list {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
		sort.Strings(out)
		return out
	}
	return dedupe(keys), dedupe(subKeys)
}

func TestHomebaseTOMLKeysMatchSPEC(t *testing.T) {
	got := structKeys(t, HomebaseTOML{}, "HomebaseTOML")
	want, _ := specKeyTable(t, "homebase.toml")
	if missing, extra := missingAndExtra(want, got); len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("homebase.toml keys disagree\n  in SPEC, not in the struct: %s\n  in the struct, not in SPEC: %s\n  struct keys: %s",
			strings.Join(missing, ", "), strings.Join(extra, ", "), strings.Join(got, ", "))
	}
}

func TestShellTOMLKeysMatchSPEC(t *testing.T) {
	got := structKeys(t, ShellTOML{}, "ShellTOML")
	want, subs := specKeyTable(t, "shell.toml")
	if missing, extra := missingAndExtra(want, got); len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("shell.toml keys disagree\n  in SPEC, not in the struct: %s\n  in the struct, not in SPEC: %s\n  struct keys: %s",
			strings.Join(missing, ", "), strings.Join(extra, ", "), strings.Join(got, ", "))
	}
	// The [module_templates] sub-keys are role names, and a role homebase does not
	// know is a key that matches nothing: the set comes from RoleSpec, not a tag.
	wantSubs := []string{"apply", "completion", "config", "enabled_script", "env"}
	if !equal(wantSubs, subs) {
		t.Errorf("SPEC's [module_templates] sub-keys are %s, want %s", strings.Join(subs, ", "), strings.Join(wantSubs, ", "))
	}
}

// ApplyTOML's keys have no SPEC table (SPEC describes them in §6, §7, §8 prose),
// so the literal list here is the contract a port copies.
func TestApplyTOMLKeys(t *testing.T) {
	got := structKeys(t, ApplyTOML{}, "ApplyTOML")
	want := []string{"copy", "enabled", "enabled_script", "explicit_apply", "link", "priority", "render", "shells", "version"}
	sort.Strings(want)
	if !equal(want, got) {
		t.Fatalf("apply.toml keys are %s, want %s (update both this list and SPEC's prose if the set changed on purpose)",
			strings.Join(got, ", "), strings.Join(want, ", "))
	}
}

// Unknown keys: apply.toml rejects them, homebase.toml and shell.toml keep
// accepting the file but name what they drop. A silently dropped key is how a
// rename survives for years -- `file_prefix` and `scheme_templates_dir` are still
// sitting in a real homebase.toml today because nothing ever said so. These tests
// pin both halves: the run must not fail, and it must say which keys it ignored.
func TestUnknownKeysAreNamedButStillAccepted(t *testing.T) {
	applyPath := filepath.Join(t.TempDir(), "_apply.toml")
	if err := os.WriteFile(applyPath, []byte("verion = \"0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewApplyTOML(applyPath); err == nil {
		t.Errorf("apply.toml accepted the unknown key `verion`; §11 says unknown keys in a module config error")
	} else if !strings.Contains(err.Error(), "verion") {
		t.Errorf("apply.toml rejected an unknown key without naming it: %v", err)
	}

	dir := t.TempDir()
	body := "version = '0'\n" +
		"shells = ['zsh']\n" +
		"file_prefix = \"_\"\n" +
		"scheme_templates_dir = '_homebase/colorschemes'\n" +
		"\n[profiles]\n" +
		"\"DEFAULT\" = ['*']\n" +
		"\n[template_renderers]\n" +
		"\".j2\" = 'cp {{SOURCE}} {{TARGET}}'\n"
	if err := os.WriteFile(filepath.Join(dir, HomebaseTOMLBase), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	printed := captureStderr(t, func() {
		if _, err := NewHomebaseTOML(dir); err != nil {
			t.Errorf("homebase.toml with unknown keys must still load (SPEC §5.1): %v", err)
		}
	})
	for _, want := range []string{"file_prefix", "scheme_templates_dir", "profiles"} {
		if !strings.Contains(printed, want) {
			t.Errorf("nothing named the ignored key %q; output:\n%s", want, printed)
		}
	}
	// A map-valued key takes any sub-key: [template_renderers] ".j2" is content, not a typo.
	if strings.Contains(printed, ".j2") {
		t.Errorf("warned about a key inside a free-form table; output:\n%s", printed)
	}
	for _, live := range []string{"version", "shells"} {
		if strings.Contains(printed, live) {
			t.Errorf("warned about the live key %q; output:\n%s", live, printed)
		}
	}
}

// shell.toml gets the same treatment, one level deeper: [module_templates] is a
// fixed shape in Go, so a sub-key homebase stopped reading (the old `ignore`) has to
// be named too, while `apply` and friends must not be.
func TestUnknownShellTOMLKeysAreNamed(t *testing.T) {
	dir := writeShellTOMLDir(t, `
load_profile = "load.zsh"
apply_profile = "apply.sh"
prefix = "_"
extname = "zsh"

[module_templates]
apply = "apply.sh=module/apply.sh"
config = "config.zsh=module/config.zsh"
ignore = "ignore.sh=module/ignore.sh"
`)
	var loaded *ShellTOML
	printed := captureStderr(t, func() {
		st, err := NewShellTOML("", dir)
		if err != nil {
			t.Fatalf("shell.toml with unknown keys must still load: %v", err)
		}
		loaded = st
	})
	_ = loaded
	for _, want := range []string{"extname", "ignore"} {
		if !strings.Contains(printed, want) {
			t.Errorf("nothing named the ignored shell.toml key %q; output:\n%s", want, printed)
		}
	}
	for _, live := range []string{"load_profile", "apply_profile", "prefix"} {
		if strings.Contains(printed, live) {
			t.Errorf("warned about the live key %q; output:\n%s", live, printed)
		}
	}
}

// captureStderr returns what f wrote to os.Stderr. Unknown-key warnings go there:
// they are diagnostics, and a warning printed into `homebase modules --json`'s stdout
// would corrupt the document the command exists to produce.
func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	ended := make(chan string)
	go func() {
		var buf bytes.Buffer
		io.Copy(&buf, r)
		ended <- buf.String()
	}()

	os.Stderr = w
	f()
	w.Close()
	os.Stderr = original

	out := <-ended
	r.Close()
	return out
}
