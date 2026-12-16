// Package status is a tiny status printer: debug output is gated by
// SetDebug, everything else prints directly to the terminal.
package status

import "fmt"

var debug bool

func SetDebug(v bool) {
	debug = v
}

func Debugf(format string, args ...any) {
	if debug {
		fmt.Println("DBG", fmt.Sprintf(format, args...))
	}
}

func Error(message string) {
	fmt.Println("ERR", message)
}

// Warn prints a line a run wants noticed without failing. It goes to stdout like
// Error, so it must stay out of a command whose stdout is a document: `homebase
// modules --json` reports the same facts as fields instead of a line.
func Warn(message string) {
	fmt.Println("WARN", message)
}
