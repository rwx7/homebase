package main

import (
	"log/slog"
	"os"

	"github.com/rwx7/homebase/cmd"
)

func main() {
	// One run at a time per repo, held by an flock rather than by a PID file: the
	// lock dies with the process, so a crash leaves nothing stale to clear and
	// there is no PID to read back and signal (a PID file cannot tell a dead
	// homebase from a recycled PID that happens to be someone's shell).
	//
	// `apply --toml` is exempt by construction: the apply profile's `homebase()`
	// wrapper answers it over FD 3 and never starts a second process. skipLockArgs
	// keeps that exemption in the code as well, so a module that names the binary
	// instead of the shell function still applies its own module rather than meeting
	// a lock its parent holds.
	var lock *os.File
	if !skipLockArgs(os.Args[1:]) {
		var ok bool
		if lock, ok = holdInstanceLock(); !ok {
			os.Exit(1)
		}
		defer lock.Close()
	}

	if err := cmd.Run(os.Args[1:]); err != nil {
		slog.Error("Unexpected error", slog.Any("error", err))
		os.Exit(1)
	}
}
