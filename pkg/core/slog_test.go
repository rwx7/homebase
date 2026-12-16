package core

import (
	"bytes"
	"log/slog"
	"regexp"
	"strings"
	"testing"
)

// TestSlogOutputShape pins what a homebase log line must look like. slog has one
// call site in the whole program, main's "Unexpected error", which wraps whatever
// a command returned -- a config load failure, an unknown flag -- and a person
// reads it in a terminal, so the line has to be short, one record per line, and
// carry its attributes as key=value.
//
// The shape accepted here is slog's own text format with the time shortened:
//
//	time=15:22:52.230 level=ERROR msg="Unexpected error" error="unknown flag: --wat"
//
// The old custom handler wrote "[15:22 22.230] ERROR Unexpected error  error=...":
// same information, but produced by a hand-written formatter that also newline-indented
// `sql`/`hquery` keys homebase never emits (they belong to another tool) and embedded a
// JSON handler whose output it discarded. Adopting the standard format is deliberate --
// the Rust port uses tracing's formatter, so neither implementation maintains a bespoke one.
func TestSlogOutputShape(t *testing.T) {
	var buf bytes.Buffer

	InitSlog(&buf)

	slog.Error("Unexpected error", slog.Any("error", "unknown flag: --wat"))

	line := strings.TrimRight(buf.String(), "\n")
	if strings.Count(line, "\n") != 0 {
		t.Errorf("want one line per record, got:\n%s", buf.String())
	}
	if !strings.Contains(line, "Unexpected error") {
		t.Errorf("line %q does not carry the message", line)
	}
	if !strings.Contains(line, `error="unknown flag: --wat"`) {
		t.Errorf("line %q does not carry error=<value> as a key=value pair", line)
	}
	if !strings.Contains(line, "ERROR") {
		t.Errorf("line %q does not name the level", line)
	}
	if !regexp.MustCompile(`\d{2}:\d{2}:\d{2}\.\d{3}`).MatchString(line) {
		t.Errorf("line %q has no HH:MM:SS.mmm time", line)
	}

	// no homebase call site emits sql/hquery; the handler must not reserve a
	// special rendering for them
	buf.Reset()
	slog.Error("query failed", slog.String("sql", "SELECT 1"))
	if out := buf.String(); strings.Contains(out, "\n\tsql=") {
		t.Errorf("the handler still special-cases sql:\n%s", out)
	}
}
