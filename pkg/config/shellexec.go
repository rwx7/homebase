package config

import (
	"strings"

	"github.com/google/shlex"
)

// SplitFormatArg turns an exec format string (printf style, "%s" marks where the
// file goes) plus the file into argv.
//
// The format is split into words once, and the file is substituted as exactly
// one argv word: a repo or module path holding a space is a single argument, not
// a command line to re-parse. Re-splitting the substituted string instead runs
// the first half of the path, which reads as a missing command (exit 127) and
// silently disables the module.
//
// A "%s" glued to other text (e.g. "bash%s") keeps its legacy shape: the file is
// spliced into that word, so such a format still runs the file rather than a
// word named after it.
func SplitFormatArg(format, arg string) []string {
	parts, err := shlex.Split(format)
	if err != nil {
		parts = strings.Fields(format)
	}

	argv := make([]string, 0, len(parts)+1)
	placed := false
	for _, p := range parts {
		if !strings.Contains(p, "%s") {
			argv = append(argv, p)
			continue
		}
		placed = true
		segs := strings.Split(p, "%s")
		if len(segs) == 2 && segs[0] == "" && segs[1] == "" {
			argv = append(argv, arg)
			continue
		}
		word := segs[0]
		for i, seg := range segs[1:] {
			if i > 0 {
				word += arg
			}
			word += seg
		}
		argv = append(argv, word)
	}

	if !placed {
		argv = append(argv, arg)
	}
	return argv
}
