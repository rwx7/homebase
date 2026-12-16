package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/rwx7/homebase/pkg/config"
)

// lockName is the single-instance lock, held inside the repo so two runs of the
// same repo contend for it and runs of different repos do not.
const lockName = ".homebase.lock"

// lockPath is where the lock file lives: under the repo the run resolves from
// HOMEBASE_VAR. The lock is taken before a Configuration exists, so this is the
// one place that answers the repo question early -- through the same reader
// Configuration.Init uses, so the lock and the run cannot land on different
// repos.
func lockPath() string {
	return filepath.Join(config.ResolveRepoEnv().RepoDir, lockName)
}

// acquireLock takes an exclusive, non-blocking flock on path. The lock belongs to
// the open file description, so it dies with the process: a crashed run leaves no
// stale marker, and nothing here ever reads a PID back to signal a process group
// (a PID file cannot tell a dead homebase from a recycled PID that happens to be
// someone's shell).
//
// The returned file must stay open for the life of the run; closing it releases
// the lock.
func acquireLock(path string) (*os.File, error) {
	// No MkdirAll here. The lock lives inside the repo, so "ensure the lock's
	// directory" means "create the repo", which let a mistyped repo path past the
	// lock and then fail reading homebase.toml inside the empty directory we just
	// made -- masking the SPEC §5 step 4 error and leaving the stray directory
	// behind. A missing repo comes back as ENOENT, and holdInstanceLock reads that
	// as "nowhere to lock" rather than as a failure.
	//
	// No O_TRUNC either, and this one is load-bearing rather than tidy: O_TRUNC
	// fires on open, before the flock, so a run that is about to be refused would
	// erase the holder's PID and then read back an empty file -- and heldBy could
	// never name the process the message promises. Truncating after the lock is
	// ours keeps the holder's write clean (a short PID must not leave a long PID's
	// bytes behind) and leaves the running holder untouched.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// skipLockArgs reports the one invocation that must never take the instance lock:
// `apply --toml`, the child side of the apply-pass IPC (SPEC §3.2).
//
// It is exempt by construction -- the generated apply profile's `homebase()`
// wrapper answers the call over FD 3 and no second process starts at all -- but
// construction is only as good as the wrapper. A module that names the binary
// instead of the function (`/usr/local/bin/homebase apply --toml .`, or through
// `command`/`env`/`sudo`) starts a real process inside a live apply pass, and
// without this it would find the lock held, exit 1, and fail that module under
// `set -e` for a reason that reads like a lock bug. Applying its own `_apply.toml`
// is what the pre-flock design did and what the fallback in tomlIPC still does.
func skipLockArgs(args []string) bool {
	return len(args) >= 2 && args[0] == "apply" && args[1] == "--toml"
}

// holdInstanceLock blocks a second concurrent run and records our PID for the
// other run's message. It returns nil when there is nowhere to lock (no repo dir
// at all), which means running unlocked rather than dying on an empty path: that
// covers a repo path that does not exist, which comes back as ENOENT below, and
// Configuration.Init then reports it with the message that names the variable to
// set. ok is false when the caller must exit: another homebase owns the lock.
func holdInstanceLock() (*os.File, bool) {
	path := lockPath()

	f, err := acquireLock(path)
	if err == nil {
		fmt.Fprintf(f, "%d", os.Getpid())
		return f, true
	}
	// No repo directory to hold the lock: the run proceeds unlocked, and
	// Configuration.Init reports the missing repo with the message that names the
	// variable to set. Locking would only get there later and less clearly.
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	if err != syscall.EWOULDBLOCK {
		fmt.Printf("Could not take the homebase lock at %s: %v\n", path, err)
		return nil, false
	}

	fmt.Printf("Another homebase instance is running%s. The lock clears by itself when that process exits.\n", heldBy(path))
	return nil, false
}

// heldBy names the PID the lock holder recorded, for the message only. It is
// never signalled.
func heldBy(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if pid := strings.TrimSpace(string(b)); pid != "" {
		return " (PID " + pid + ")"
	}
	return ""
}
