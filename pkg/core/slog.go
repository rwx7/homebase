package core

import (
	"io"
	"log/slog"
)

// InitSlog points the global logger at w, at debug level. Kept injectable so the
// shape of the line a person reads in a terminal is testable (see slog_test.go).
//
// slog has one call site in this program: "Unexpected error" in main. Config
// failures return errors to that handler rather than logging their own, so an
// error path that already holds a resource (the repo lock, a test's temp dir)
// still runs its defers. Everything else the user reads goes
// through pkg/status, so this handler is not on a hot path and the standard
// text handler is the right amount of machinery. A line looks like
// `time=15:22:52.230 level=ERROR msg="Unexpected error" error="..."` -- slog's
// standard text format with a shortened time, one record per line.
func InitSlog(w io.Writer) {
	opts := slog.HandlerOptions{
		Level:       slog.LevelDebug,
		ReplaceAttr: replaceTime,
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(w, &opts)))
}

// replaceTime shortens the timestamp to what is useful for a CLI run: no date, no
// timezone, milliseconds kept so two runs can be told apart.
func replaceTime(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
		return slog.String(slog.TimeKey, a.Value.Time().Format("15:04:05.000"))
	}
	return a
}
