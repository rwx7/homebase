package config

import "regexp"

// Whitespace handling for passphrases. Every entry point -- set, change, unlock --
// runs the input through this, so a passphrase round-trips even though it is not
// stored as typed. The rule is deliberately narrow: collapse runs of ASCII space,
// tab, LF, FF, CR and U+00A0 to one space, then trim ASCII whitespace from the ends.
// U+000B (vertical tab) is not in either class and survives, which is what Go's
// regexp \s means (ASCII-only) and what mgutz/str.Clean did with the same two
// patterns. The dependency is gone; the patterns are kept verbatim, because a
// passphrase that decrypts today must decrypt tomorrow. See passphrase_test.go for
// the table this was measured against.
var (
	passSpaceRe     = regexp.MustCompile(`[\s\x{00a0}]+`)
	passEdgespaceRe = regexp.MustCompile(`^\s+|\s+$`)
)

func cleanPassphrase(s string) string {
	s = passSpaceRe.ReplaceAllString(s, " ")
	return passEdgespaceRe.ReplaceAllString(s, "")
}
