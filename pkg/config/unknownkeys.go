package config

import (
	"fmt"
	"os"
	"reflect"
	"strings"
)

// keyShape is the set of key names a config struct has a home for: the top-level
// keys, and for each table either the sub-keys it names (a nested struct in Go) or
// nil, meaning any sub-key is the file's own content rather than a setting (a map).
type keyShape struct {
	top    map[string]bool
	nested map[string]map[string]bool
}

func shapeOf(v any) keyShape {
	rt := reflect.TypeOf(v)
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	ks := keyShape{top: map[string]bool{}, nested: map[string]map[string]bool{}}
	for name, ft := range tomlFields(rt) {
		ks.top[name] = true
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		switch ft.Kind() {
		case reflect.Map:
			ks.nested[name] = nil
		case reflect.Struct:
			sub := map[string]bool{}
			for subName := range tomlFields(ft) {
				sub[subName] = true
			}
			ks.nested[name] = sub
		}
	}
	return ks
}

// tomlFields reflects a struct into accepted key name -> field type. A field with
// no `toml:` tag keeps its Go name, because that is the key go-toml accepts for it.
func tomlFields(rt reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if f.PkgPath != "" {
			continue
		}
		name := f.Name
		if tag, ok := f.Tag.Lookup("toml"); ok {
			name = strings.Split(tag, ",")[0]
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
		}
		out[name] = f.Type
	}
	return out
}

// unknownTOMLKeys names, in order of first appearance, what the document sets that
// the struct has no field for: a top-level assignment, a table whose name is not a
// setting, or an entry inside a table whose shape is fixed in Go.
//
// The scan is textual for the same reason badPathValueMessage is: the decoder
// accepted this file and reported nothing, so the document is the only evidence.
// It reads one entry per line and does not pretend to be a parser -- a key written
// inside a multi-line array or an inline table goes unexamined. That is the right
// trade: the question is whether a *setting name* is stale, not whether the file is
// valid TOML, and the decoder already answered the second one.
func unknownTOMLKeys(b []byte, ks keyShape) []string {
	var out []string
	seen := map[string]bool{}
	section := ""
	for i, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "[") {
			fields := strings.Fields(t)
			name := strings.Trim(strings.TrimPrefix(fields[0], "["), "]")
			name = strings.Trim(name, "\"'")
			section = name
			base := name
			if j := strings.Index(base, "."); j >= 0 {
				base = base[:j]
			}
			if !ks.top[base] && !seen[name] {
				seen[name] = true
				out = append(out, fmt.Sprintf("[%s] (line %d)", name, i+1))
			}
			continue
		}
		key, _, ok := splitEntry(t)
		if !ok {
			continue
		}
		key = strings.Trim(key, "\"'")
		if section == "" {
			if !ks.top[key] && !seen[key] {
				seen[key] = true
				out = append(out, fmt.Sprintf("%s (line %d)", key, i+1))
			}
			continue
		}
		base := section
		if j := strings.Index(base, "."); j >= 0 {
			base = base[:j]
		}
		if !ks.top[base] {
			continue // the table itself was already named; its entries are not news
		}
		subs, fixed := ks.nested[base]
		if !fixed || subs == nil {
			continue // a map-valued setting: its keys are data, not settings
		}
		if !subs[key] && !seen[section+"."+key] {
			seen[section+"."+key] = true
			out = append(out, fmt.Sprintf("%s.%s (line %d)", section, key, i+1))
		}
	}
	return out
}

// warnUnknownKeys prints one line per key a config file sets that homebase will not
// read. homebase.toml and shell.toml are deliberately not strict (SPEC §5.1): a file
// carrying an extra key still loads. What it must not do is drop that key without
// saying so, because a silently dropped key looks exactly like a setting that kept
// working -- `file_prefix` and `scheme_templates_dir` sat in a real homebase.toml
// long after the names stopped meaning anything, and a typo in a live key would fare
// no better. apply.toml is the strict one (§11) and stays strict: a module's file is
// written by hand next to the module, so an error there is cheap.
// It prints to stderr, unlike the WARN lines in cmd/: this fires in the load path,
// which every command pays for, including the ones whose stdout is a document
// (`homebase modules --json | jq`). A diagnostic that lands inside a JSON document is
// a broken pipe, not a warning.
func warnUnknownKeys(path string, b []byte, ks keyShape) {
	for _, k := range unknownTOMLKeys(b, ks) {
		fmt.Fprintf(os.Stderr, "WARN: %s: %s is not a homebase setting, ignoring it\n", path, k)
	}
}
