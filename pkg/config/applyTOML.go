package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// ApplyTOML is the configuration for a module, named apply.toml.
type ApplyTOML struct {
	path string

	Version string `toml:"version"` // informational; the key records the apply order render -> copy -> link
	// ExplicitApply is the module's claim that a bare `homebase apply` must not run
	// it: only `homebase apply <module>` does.
	ExplicitApply bool `toml:"explicit_apply"`
	// Enabled is nil when the key is absent: absent means the enable script
	// governs, present (even false) means this is the answer.
	Enabled *bool `toml:"enabled,omitempty"`
	// EnabledScript is a module file that answers the enable question: exit
	// code 0 means enabled. It is only asked when Enabled is absent.
	EnabledScript string `toml:"enabled_script,omitempty"`
	// DeclaredShells is what the module wrote under its shells key, kept exactly
	// as written so Save() never invents a key nobody typed. Read Shells() for the
	// value every consumer acts on.
	DeclaredShells []string `toml:"shells,omitempty"`
	// Priority maps a module file name to its load slot.
	Priority map[string]int `toml:"priority,omitempty"`

	// Renders, Copies and Links are target = source path pairs, and the value type
	// is load-bearing: a number, bool, array or table where a path belongs is a
	// typo, and it must fail at parse time rather than be an error to `apply` and
	// invisible to `tidy`. Every consumer may treat the map as settled strings.
	Renders map[string]string `toml:"render"`
	Copies  map[string]string `toml:"copy"`
	Links   map[string]string `toml:"link"`
}

// NewApplyTOML creates an ApplyTOML configuration from a module dir. If an
// apply.toml does not exist, then an empty module is returned with path set.
func NewApplyTOML(path string) (*ApplyTOML, error) {
	at := &ApplyTOML{
		path:     path,
		Version:  "1",
		Copies:   make(map[string]string),
		Links:    make(map[string]string),
		Renders:  make(map[string]string),
		Priority: make(map[string]int),
	}

	// do not error when it doesn't exist
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return at, nil
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// strict: an [priority] or enabled typo must be an error, not an ignored
	// field, and must be reported once (by the caller) instead of also printed.
	dec := toml.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(at); err != nil {
		// The strict error names no key by itself, and a typo nobody can find
		// is not loud: spell the offending keys out.
		if strict, ok := errors.AsType[*toml.StrictMissingError](err); ok {
			keys := make([]string, 0, len(strict.Errors))
			for _, e := range strict.Errors {
				keys = append(keys, strings.Join(e.Key(), "."))
			}
			return nil, fmt.Errorf("parsing %s: unknown key %s", path, strings.Join(keys, ", "))
		}
		// A bad value in one of the path maps is a type error, and the library's
		// message for it names neither the file nor the target, so say so first:
		// the line it reports, plus any non-string target we can find.
		if msg, ok := badPathValueMessage(b); ok {
			return nil, fmt.Errorf("parsing %s: %s", path, msg)
		}
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}

	// Validate what was written before anyone reads the normalized form: an empty
	// shells list is the one value that must stay an error rather than come to mean
	// every shell, and normalization would quietly make it mean every shell.
	if err := validateShells(path, at.DeclaredShells); err != nil {
		return nil, err
	}

	return at, nil
}

// Shells is the shells this module belongs to, in the single form every consumer
// reads: never empty, ["ALL"] for a module that named no shell or named ALL
// anywhere, and otherwise the names it wrote in the order it wrote them.
func (at *ApplyTOML) Shells() []string {
	return NormalizeShells(at.DeclaredShells)
}

func (at *ApplyTOML) SetLink(key, val string) {
	at.Links[key] = val
}

func (at *ApplyTOML) SetTemplate(key, val string) {
	at.Renders[key] = val
}

func (at *ApplyTOML) Save() error {
	if at.path == "" {
		return fmt.Errorf("path is not set")
	}

	b, err := toml.Marshal(at)
	if err != nil {
		return err
	}
	return os.WriteFile(at.path, b, 0o644)
}

// badPathValueMessage names the first [render]/[copy]/[link] entry whose value is
// not a quoted path, for a message the library cannot produce: its type-error text
// names neither the file nor the target, and its reported line is unreliable (for
// an array value it blames the [section] header). The scan is textual and tracks
// which table each line sits under, so it stays correct for comments, blank lines
// and other sections.
//
// It runs only after the strict decode already failed, so a false reading can only
// change which line a broken file blames, never accept one. Returns false when no
// entry looks wrong, and the caller falls back to the library's message.
func badPathValueMessage(b []byte) (string, bool) {
	section := ""
	for i, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "[") {
			section = sectionName(t)
			continue
		}
		if section == "" {
			continue
		}
		key, value, ok := splitEntry(t)
		if !ok {
			continue
		}
		if isQuoted(value) {
			continue
		}
		return fmt.Sprintf("[%s] %s = %s — every [render]/[copy]/[link] value must be a quoted path, not %s (line %d)",
			section, key, value, wrongShape(value), i+1), true
	}
	return "", false
}

// splitEntry breaks `key = value` at the first "=" that sits outside a quoted key.
// A naive split misreads a quoted key holding "=" -- `"a=b" = "src"` -- and would
// blame a line that is not the trouble. It also requires a closed key, so an
// unterminated string is left for the decoder to describe.
func splitEntry(line string) (key, value string, ok bool) {
	var quote rune
	for i, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '=':
			key, value = strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
			if key == "" || value == "" {
				return "", "", false
			}
			if !closesKey(key) {
				return "", "", false
			}
			return key, strings.TrimSpace(strings.SplitN(value, "#", 2)[0]), true
		}
	}
	return "", "", false
}

// closesKey reports whether a quoted key ends with its closing quote.
func closesKey(key string) bool {
	q := key[0]
	if q != '"' && q != '\'' {
		return true
	}
	return len(key) > 1 && key[len(key)-1] == q
}

// isQuoted reports whether a TOML value is a basic or literal string, single- or
// multi-line.
func isQuoted(v string) bool {
	if len(v) < 2 {
		return false
	}
	switch v[0] {
	case '"', '\'':
		return true
	}
	return strings.HasPrefix(v, `"""`) || strings.HasPrefix(v, "'''")
}

// sectionName is the section a header line opens -- "link" for [link] and for a
// [link] that carries a trailing comment -- or "" for a header of another table.
func sectionName(header string) string {
	fields := strings.Fields(header)
	if len(fields) == 0 {
		return ""
	}
	name := strings.Trim(fields[0], "[]")
	if slices.Contains([]string{"render", "copy", "link"}, name) {
		return name
	}
	return ""
}

// wrongShape names the value written, so the message says what to replace rather
// than what Go received.
func wrongShape(raw string) string {
	raw = strings.TrimSpace(raw)
	switch {
	case raw == "true" || raw == "false":
		return "a boolean"
	case strings.HasPrefix(raw, "["), strings.HasPrefix(raw, "{"):
		return "a table or array"
	case len(raw) > 0 && (raw[0] >= '0' && raw[0] <= '9' || raw[0] == '-' || raw[0] == '+'):
		return "a number"
	default:
		return "a value of the wrong type"
	}
}
