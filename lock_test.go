package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// TestLockPathIsUnderRepo pins where the single-instance lock lives: inside the
// repo the run resolves from HOMEBASE_VAR, so two runs of the same repo contend
// for one lock and two runs of different repos do not.
func TestLockPathIsUnderRepo(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("HOMEBASE_VAR", "HBTEST_LOCKVAR")
	t.Setenv("HBTEST_LOCKVAR", repo)

	got := lockPath()
	want := filepath.Join(repo, ".homebase.lock")
	if got != want {
		t.Errorf("lockPath() = %q, want %q", got, want)
	}
}

// TestAcquireLockIsExclusive: a lock held through one open file description must
// refuse a second acquisition through another, and must not refuse the same
// description asking again. A run that cannot take the lock exits instead of
// applying over a running apply.
func TestAcquireLockIsExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".homebase.lock")

	first, err := acquireLock(path)
	if err != nil {
		t.Fatalf("first acquireLock: %v", err)
	}

	if _, err := acquireLock(path); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Errorf("second acquireLock err = %v, want EWOULDBLOCK", err)
	}

	if err := syscall.Flock(int(first.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Errorf("re-lock of the held description: %v", err)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := acquireLock(path)
	if err != nil {
		t.Fatalf("acquireLock after the holder closed: %v", err)
	}
	_ = again.Close()
}

// TestAcquireLockRewritesHolderPID: the file's contents are only ever read to
// name the holder in the refusal message, so a short PID must not leave a long
// PID's leftover bytes glued on behind it.
func TestAcquireLockRewritesHolderPID(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".homebase.lock")
	if err := os.WriteFile(path, []byte("12345678901234567890"), 0o644); err != nil {
		t.Fatal(err)
	}

	first, err := acquireLock(path)
	if err != nil {
		t.Fatalf("acquireLock: %v", err)
	}
	defer first.Close()

	fmt.Fprintf(first, "%d", os.Getpid())
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != strconv.Itoa(os.Getpid()) {
		t.Errorf("lock file = %q, want only the holder PID", string(b))
	}
}

// TestAcquireLockLeavesTheHoldersPIDReadable: a refused run reads the lock file
// only to name the holder, so it must not disturb what the holder wrote. Opening
// with O_TRUNC truncates on open, before the flock, so the loser erased the
// winner's PID and then read back an empty file -- and the refusal message lost
// the one fact that made it useful.
func TestAcquireLockLeavesTheHoldersPIDReadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".homebase.lock")

	holder, err := acquireLock(path)
	if err != nil {
		t.Fatalf("holder acquireLock: %v", err)
	}
	defer holder.Close()
	if _, err := fmt.Fprintf(holder, "%d", 4242); err != nil {
		t.Fatal(err)
	}

	loser, err := acquireLock(path)
	if err == nil {
		loser.Close()
		t.Fatal("second acquireLock succeeded, want EWOULDBLOCK")
	}
	if got := heldBy(path); got != " (PID 4242)" {
		t.Errorf("heldBy after a refused acquire = %q, want %q", got, " (PID 4242)")
	}
}

// TestSkipLockArgs pins the one invocation that runs without the instance lock:
// `apply --toml`, the child side of the apply-pass IPC. The wrapper usually keeps
// it from starting at all, but a module that names the binary rather than the
// shell function does start, and inside a live apply pass it must apply its own
// module instead of exiting on its parent's lock.
func TestSkipLockArgs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"apply", "--toml"}, true},
		{[]string{"apply", "--toml", "."}, true},
		{[]string{"apply"}, false},
		{[]string{"apply", "--toml=true"}, false},
		{[]string{"apply", "--dry-run"}, false},
		{[]string{"info"}, false},
		{nil, false},
	} {
		if got := skipLockArgs(tc.args); got != tc.want {
			t.Errorf("skipLockArgs(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
