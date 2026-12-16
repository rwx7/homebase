package config

import "testing"

// TestCleanPassphrase pins the whitespace rule applied to every passphrase entry, on
// set and on unlock alike. The table is not invented: every row was read off
// mgutz/str.Clean before the dependency was replaced, so these are measurements of
// the behaviour users have today -- including the two rows that look wrong.
//
// The rule is: collapse runs of ASCII whitespace (tab, LF, FF, CR, space) plus
// U+00A0 into one space, then trim ASCII whitespace from both ends.
//
// Two consequences worth knowing, both pre-existing:
//   - U+00A0 counts as whitespace, so a passphrase pasted with a non-breaking space
//     is silently rewritten. It round-trips (the same rule applies at set time), so
//     nothing breaks, but the stored passphrase is not the bytes the user typed.
//   - U+000B (vertical tab) is NOT whitespace here -- Go's regexp \s excludes it --
//     so it survives in the middle and at the edges while every other control space
//     collapses. A port that reaches for char::is_whitespace (which matches U+000B,
//     U+0085, U+2028) changes which passphrases decrypt.
func TestCleanPassphrase(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"empty", "", ""},
		{"only spaces", "  ", ""},
		{"only newline", "\n", ""},
		{"only nbsp", "\u00a0", ""},
		{"ascii edges trimmed", "  lead and trail  ", "lead and trail"},
		{"tab at edge trimmed", "\tlead", "lead"},
		{"newline at edge trimmed", "trail\n", "trail"},
		{"nbsp at edge trimmed", "\u00a0lead", "lead"},
		{"nbsp trailing collapses then trims", "a\u00a0", "a"},
		{"tabs and newlines collapse", "a\tb\nc", "a b c"},
		{"formfeed collapses", "a\fb", "a b"},
		{"carriage return collapses", "a\rb", "a b"},
		{"runs of spaces collapse", "a   b", "a b"},
		{"runs of nbsp collapse", "a\u00a0\u00a0\u00a0b", "a b"},
		{"space nbsp space collapse", "a \u00a0 b", "a b"},
		{"mixed edges", "  \t a  \n  b  \t  ", "a b"},
		{"song lyric with extra spaces", "pass phrase with   many     spaces", "pass phrase with many spaces"},
		// NOT whitespace under this rule -- these survive verbatim
		{"vertical tab kept mid", "a\vb", "a\vb"},
		{"vertical tab kept at edge", "\vpass", "\vpass"},
		{"vertical tab does not collapse neighbours", "a\vb\fc", "a\vb c"},
		{"nel kept", "a\u0085b", "a\u0085b"},
		{"line separator kept", "a\u2028b", "a\u2028b"},
	} {
		if got := cleanPassphrase(tc.in); got != tc.want {
			t.Errorf("%s: cleanPassphrase(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}
