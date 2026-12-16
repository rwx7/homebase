package cmd

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/envmap"
	"github.com/rwx7/homebase/pkg/status"
)

// applySession is one apply pass's side of the IPC with module scripts, plus the
// environment those scripts run in. It exists only while an apply pass runs:
// opening the pipes during command *registration* left two pipe pairs, a listener
// goroutine and a signal handler on every `homebase info`, `tidy` or `modules`
// run, and handed FD 3/FD 4 to each git and renderer subprocess they spawned —
// where anything could post an `applyTOML` request for an arbitrary directory.
//
// The numbering is a contract with the generated apply profile, not an
// implementation detail: the request pipe's write end must be FD 3 in the script
// and the ack pipe's read end must be FD 4, because the profile's `homebase()`
// function writes to 3 and waits on 4. RunApplyProfile passes them to
// exec.Cmd.ExtraFiles in that order (ExtraFiles fills 3, 4, ...), and the wait on
// FD 4 is what makes each module's `_apply.toml` land before the next module's
// apply script starts. Dropping or swapping them re-creates the fire-and-forget
// ordering bug the ack was added to fix.
type applySession struct {
	cfg  *config.Configuration
	r    *os.File // request pipe, read end (parent side)
	w    *os.File // request pipe, write end (given to the script as FD 3)
	ackR *os.File // ack pipe, read end (given to the script as FD 4)
	ackW *os.File // ack pipe, write end (parent side)

	done      chan struct{}
	sigs      chan os.Signal
	closeOnce sync.Once
	cachedEnv []string
	// extraEnv is the -e/--env list for this pass. It is applied over the
	// constrained environment in applyScriptEnv, so an explicit flag can set a
	// variable the pinned defaults would otherwise own (PATH included).
	extraEnv envmap.EnvMap
}

// startSession opens both pipes, starts the FD 3 listener and installs the
// interrupt handler that shuts the pipes down. Only an apply pass calls it.
func (ac *applyCmd) startSession() (*applySession, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	ackR, ackW, err := os.Pipe()
	if err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}

	sess := &applySession{
		cfg:      ac.config,
		r:        r,
		w:        w,
		ackR:     ackR,
		ackW:     ackW,
		done:     make(chan struct{}),
		sigs:     make(chan os.Signal, 1),
		extraEnv: ac.env,
	}
	go sess.listenFD3()

	// On interrupt, release the pipes so the listener sees EOF and finishes
	// draining whatever it already accepted, then leave.
	signal.Notify(sess.sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case <-sess.sigs:
			sess.close()
			os.Exit(0)
		case <-sess.done:
			// The pass ended on its own: signal.Stop above means no signal can reach
			// this channel again, so waiting forever would strand the goroutine.
		}
	}()

	return sess, nil
}

// close releases the pipes and waits for the listener. The script has already
// exited, so its inherited copies of the write end are gone; closing ours is what
// ends the listener -- EOF when a write end was all it was waiting on, and
// os.ErrClosed for the read end itself, which listenFD3 reads as shutdown rather
// than as a fault. Requests are answered as they arrive, so any backlog here is a
// stray writer that never waited for its ack.
//
// Both the deferred close and the interrupt handler call this, so the body runs
// once: closing a descriptor twice can close a number some other goroutine has
// since reused. It also never writes to the fields the listener is reading -- the
// fds are closed, not nil'd -- so a request still in flight when close runs (the
// fire-and-forget writer that never read its ack) races a close against a read,
// never a write against a read.
func (s *applySession) close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		signal.Stop(s.sigs)

		for _, f := range []*os.File{s.w, s.ackW, s.ackR, s.r} {
			if f != nil {
				_ = f.Close()
			}
		}

		select {
		case <-s.done:
		case <-time.After(60 * time.Second):
			log.Printf("apply: listener drain timeout, continuing")
		}
	})
}

// applyTOML resolves one request's module directory: `.` (or no argument) is the
// script's own directory, an absolute argument is taken as given, and anything
// else is relative to it.
func (m *Message) moduleDir() string {
	switch {
	case len(m.Args) == 0 || m.Args[0] == ".":
		return m.Wd
	case filepath.IsAbs(m.Args[0]):
		return m.Args[0]
	default:
		return m.Wd + "/" + m.Args[0]
	}
}

// listenFD3 answers every `apply --toml` request: apply it, then ack one line so
// the script's FD 4 wait ends and the next module runs in sequence.
func (s *applySession) listenFD3() {
	defer close(s.done)

	// s.r is always this session's own pipe — nothing is inherited from a
	// previous run here, unlike the old global FD 3 this listener replaced.

	scanner := bufio.NewScanner(s.r)
	for scanner.Scan() {
		var msg Message
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			log.Printf("listenFD3: invalid message: %v", err)
			continue
		}

		moduleDir := msg.moduleDir()
		//fmt.Printf("Applying %s/_apply.toml\n", moduleDir)

		// Run applyTOML synchronously
		err := applyTOML(s.cfg, moduleDir)
		if err != nil {
			status.Error(err.Error())
		}

		// Ack one status line. Single line, no newlines in the payload or the
		// reader desyncs. Fire-and-forget writers never read; the pipe buffer
		// absorbs those.
		if s.ackW != nil {
			if err != nil {
				fmt.Fprintf(s.ackW, "ERR %s\n", strings.ReplaceAll(err.Error(), "\n", " "))
			} else {
				fmt.Fprintln(s.ackW, "OK")
			}
		}
	}

	if err := scanner.Err(); err != nil && !errors.Is(err, os.ErrClosed) {
		// A read end closed by session.close() is how a pass ends, so its error is
		// the expected last word, not a fault: every `homebase apply` used to print
		// `listenFD3: scanner error: read |0: file already closed` right after the
		// apply script's own output. Anything else is worth saying -- a truncated
		// request line (bufio's ErrTooLong) means a message arrived and was dropped.
		log.Printf("listenFD3: scanner error: %v", err)
	}
}

// fd3IsOurPipe reports whether FD 3 was handed to this process by an apply pass
// — i.e. it is a pipe.
//
// The check cannot be "FD 3 exists": in a Go process FD 3 is usually the runtime's
// epoll fd, so os.NewFile(3) is never nil and writing to it fails with
// EINVAL ("write pipe:w: invalid argument"), which is what a hand-run
// `homebase apply --toml` used to die with. It also cannot be "close or replace
// FD 3 to find out": closing the runtime's epoll fd kills the process
// ("runtime: epollwait on fd 3 failed with 22").
func fd3IsOurPipe() bool {
	var st unix.Stat_t
	if err := unix.Fstat(3, &st); err != nil {
		return false
	}
	if st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return false
	}

	return true
}

// Known limitation, carried over from the FD 3 design: FD 3 is inherited by
// everything the apply profile spawns, so a subprocess that happens to hold an
// unrelated pipe at 3 can post a request the parent will act on. A socketpair
// plus a per-run nonce token in the message closes that hole; see
// RUST-PORT-AUDIT.md, finding 3.

// tomlIPC answers `apply --toml` from inside a module.
//
// Inside an apply pass the request is handed to the parent over FD 3 rather than
// applied here: forking a Go process per module costs ~75ms of startup each (~3s
// per full apply) just to ask for one file. Outside one there is no parent to ask,
// so the module's own _apply.toml is applied directly.
func (ac *applyCmd) tomlIPC(wd string, args []string) error {
	if !fd3IsOurPipe() {
		return applyTOML(ac.config, wd)
	}

	msg := Message{Name: "applyTOML", Wd: wd, Args: args}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	// framed (newline-delimited) JSON, one request per line
	writeFD := os.NewFile(3, "pipe:w")
	if _, err := writeFD.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("writing the apply request to FD 3: %w", err)
	}
	return nil
}

// scriptEnv returns this session's script environment, built once: one apply pass
// spawns the profile once per apply dialect, and the content never changes
// mid-run.
func (s *applySession) scriptEnv() []string {
	if len(s.cachedEnv) > 0 {
		return s.cachedEnv
	}
	s.cachedEnv = applyScriptEnv(s.cfg, s.extraEnv)
	return s.cachedEnv
}

// applyScriptEnv builds the environment for the apply profile: a fixed PATH so a
// run from SSH or a subshell cannot leak variables into module scripts, plus the
// resolved repo the scripts read and HB_MODE=apply (SPEC §10.2). It is the
// environment of *every* apply profile run, session or not, so the constraint is
// never a side effect of having opened the IPC pipes.
//
// extraEnv carries -e/--env overrides and is applied last: naming a variable on
// the command line is the user asking for that value, even when it collides with
// one of the pinned defaults above.
func applyScriptEnv(cfg *config.Configuration, extraEnv ...envmap.EnvMap) []string {
	env := envmap.FromEnviron()
	env["PATH"] = "/usr/local/bin:/usr/local/sbin:/usr/bin:/usr/sbin:/bin:/sbin"
	env["HOMEBASE_VAR"] = cfg.HomebaseVar
	env[cfg.HomebaseVar] = cfg.RepoDir
	// The apply profile exports this too, but setting it here lets a template
	// preserve an explicit -e value (`${HB_MODE:-apply}`) without inheriting a
	// loader's HB_MODE=load from the shell that started the run.
	env["HB_MODE"] = "apply"
	for _, overrides := range extraEnv {
		for key, value := range overrides {
			env[key] = value
		}
	}
	return env.ToEnv()
}
