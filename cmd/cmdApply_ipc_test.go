package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// The apply profile's `homebase apply --toml` interception hands a JSON request
// to the parent over FD 3 and waits for the ack on FD 4. Tests that ask "what
// happens when FD 3 is not our pipe" cannot close or replace FD 3 in-process: a
// Go process's FD 3 is usually the runtime's epoll fd, and closing it kills the
// process ("epollwait on fd 3 failed with 22"). So those cases run this test
// binary as a child with the descriptor under test installed as the child's
// FD 3 via ExtraFiles, which is exactly how the apply profile receives them.

const childEnv = "HB_TEST_IPC_CHILD"

func TestIPCModes(t *testing.T) {
	switch mode := os.Getenv(childEnv); mode {
	case "standalone":
		childStandaloneApplyToml(t)
		return
	case "pipe":
		childWritesJSON(t)
		return
	}

	t.Run("standalone apply --toml applies without an IPC pipe", func(t *testing.T) {
		_, repo := newApplyTestConfig(t)

		marker := filepath.Join(repo, "standalone.marker")
		dir := filepath.Join(repo, "m")
		writeTestModule(t, repo, "m", map[string]string{
			"src.txt":     "copied by apply --toml\n",
			"_apply.toml": "[copy]\n\"out.txt\" = \"src.txt\"\n",
		})

		// the child gets a directory as FD 3: a real descriptor that is not a
		// pipe, which is what a hand-run `homebase apply --toml` has
		procfd, err := os.Open(repo)
		if err != nil {
			t.Fatal(err)
		}
		defer procfd.Close()

		runChild(t, "standalone", procfd, marker, dir)
		body, err := os.ReadFile(filepath.Join(dir, "out.txt"))
		if err != nil {
			t.Fatalf("standalone apply --toml wrote nothing: %v", err)
		}
		if string(body) != "copied by apply --toml\n" {
			t.Errorf("copied body = %q", string(body))
		}
	})

	t.Run("apply --toml writes one JSON request to the parent's pipe", func(t *testing.T) {
		_, repo := newApplyTestConfig(t)

		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		defer w.Close()

		dir := filepath.Join(repo, "m")
		marker := filepath.Join(repo, "pipe.marker")
		writeTestModule(t, repo, "m", map[string]string{
			"_apply.toml": "[copy]\n\"out.txt\" = \"src.txt\"\n",
			"src.txt":     "x\n",
		})

		runChild(t, "pipe", w, marker, dir)

		if err := r.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Skipf("no deadline support on this pipe: %v", err)
		}
		msg, err := readMessage(t, r)
		if err != nil {
			t.Fatal(err)
		}
		if msg.Name != "applyTOML" {
			t.Errorf("message name = %q, want applyTOML", msg.Name)
		}
		if msg.Wd != dir {
			t.Errorf("message wd = %q, want %q", msg.Wd, dir)
		}
		if len(msg.Args) != 1 || msg.Args[0] != "." {
			t.Errorf("message args = %q, want [\".\"]", msg.Args)
		}
	})
}

// runChild re-runs this test binary with extraFD installed as the child's FD 3,
// in the given mode, and fails the parent test if the child reports failure.
func runChild(t *testing.T, mode string, extraFD *os.File, marker, dir string) {
	t.Helper()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(exe, "-test.run=TestIPCModes", "-test.timeout=60s")
	cmd.Env = append(os.Environ(), childEnv+"="+mode, "HB_TEST_MARKER="+marker,
		"HB_TEST_DIR="+dir, "HB_TEST_REPO="+filepath.Dir(dir))
	cmd.ExtraFiles = []*os.File{extraFD} // child's FD 3
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		t.Fatalf("child %s run: %v", mode, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("child did not report success: %v", err)
	}
}

// childStandaloneApplyToml runs in the child: FD 3 is a directory, so there is
// no parent to ask, and `apply --toml` must apply the module itself.
func childStandaloneApplyToml(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)
	dir := os.Getenv("HB_TEST_DIR")

	if err := (&applyCmd{config: cfg}).tomlIPC(dir, []string{"."}); err != nil {
		t.Fatalf("tomlIPC: %v", err)
	}
	reportChildOK(t)
}

// childWritesJSON runs in the child: FD 3 is the parent's pipe, so the request
// travels over it instead of applying in this process.
func childWritesJSON(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)
	dir := os.Getenv("HB_TEST_DIR")

	if err := (&applyCmd{config: cfg}).tomlIPC(dir, []string{"."}); err != nil {
		t.Fatalf("tomlIPC: %v", err)
	}
	reportChildOK(t)
}

func reportChildOK(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(os.Getenv("HB_TEST_MARKER"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// countPipeLinks counts /proc/self/fd entries pointing at a pipe. Command
// registration must not open any, so the delta is the count of pipes a command
// setup leaks into every unrelated run.
func countPipeLinks(t *testing.T) int {
	t.Helper()

	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("no /proc/self/fd: %v", err)
	}
	n := 0
	for _, e := range ents {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", e.Name()))
		if err == nil && strings.HasPrefix(target, "pipe:[") {
			n++
		}
	}
	return n
}

// TestRegisteringCommandsOpensNoPipes: the apply command's IPC pipes belong to
// an apply run, not to building the command tree. They used to be opened while
// registering subcommands, so `homebase modules`, `tidy` and `info` each carried
// two pipe pairs plus a listener goroutine, and every git and renderer
// subprocess inherited FD 3/FD 4 that could ask the parent to apply any
// directory's _apply.toml.
func TestRegisteringCommandsOpensNoPipes(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)

	before := countPipeLinks(t)

	root := &cobra.Command{Use: "homebase"}
	if err := registerSubCommands(root, cfg,
		cmdAddTo, cmdInit, cmdTemplatize, newApplyCmd, newCmdInfo, newCmdModules,
		newCryptCmd, newSetCmd, newTidyCmd); err != nil {
		t.Fatal(err)
	}

	after := countPipeLinks(t)
	if after != before {
		t.Errorf("registering subcommands opened %d pipe fd(s) (before %d, after %d); IPC pipes must be opened by the apply run only",
			after-before, before, after)
	}
}

// TestRunApplyProfileDialectWithSpacedPath: when the generated profile is not
// executable, RunApplyProfile falls back to the shell template's apply dialect.
// A repo path with a space must survive that fallback as one argument.
func TestRunApplyProfileDialectWithSpacedPath(t *testing.T) {
	cfg, repo := newApplyTestConfigIn(t, filepath.Join(t.TempDir(), "space repo"))

	script := filepath.Join(repo, ".generated", "apply_profile_linux.sh")
	writeFile(t, script, "#!/usr/bin/env bash\ntouch \"$PWD/ran.marker\"\n")
	if err := os.Chmod(script, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RunApplyProfile(cfg, nil, script); err != nil {
		t.Fatalf("RunApplyProfile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "ran.marker")); err != nil {
		t.Errorf("the apply dialect never ran the profile: %v", err)
	}
}

// TestDryRunApplyOpensNoApplyPipes: the apply pipes exist only to talk to a
// generated apply script, so a dry run — which writes and executes nothing —
// must not open any. The check is the process's own descriptor count before and
// after a dry-run apply: counting pipes would be noisy (the Go test harness
// opens its own around each run) and reading /proc/self/fd is unreliable,
// because the listing goes stale and numbers get recycled by later opens. It
// proves nothing was left open; the fact that nothing was opened in the first
// place is what runE's lazy startSession keeps true.
func TestDryRunApplyOpensNoApplyPipes(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)

	run := func() {
		root := &cobra.Command{Use: "homebase"}
		if err := newApplyCmd(root, cfg); err != nil {
			t.Fatal(err)
		}
		root.SetArgs([]string{"apply", "--dry-run"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
	}

	before := openFDCount(t)
	run()
	if after := openFDCount(t); after > before {
		t.Errorf("a dry-run apply kept %d fd(s) open (before %d, after %d) — the apply session must not be opened by a run that executes nothing",
			after-before, before, after)
	}
}

// openFDCount counts the open descriptors of this process by probing numbers
// with fstat: a /proc/self/fd listing is a snapshot that later opens recycle, so
// it lies about leaks.
func openFDCount(t *testing.T) int {
	t.Helper()

	n := 0
	for fd := 0; fd < 4096; fd++ {
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err == nil {
			n++
		}
	}
	return n
}

// TestApplySessionHandshakeOnFD3AndFD4 pins the numbering contract: the request
// pipe's write end is FD 3 in the apply profile and the ack pipe's read end is
// FD 4. Swapping them, or dropping one, re-creates the fire-and-forget ordering
// bug the FD 4 ack was added to fix — the next module's apply script would start
// before this module's _apply.toml had been applied.
func TestApplySessionHandshakeOnFD3AndFD4(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	mod := filepath.Join(repo, "m")
	writeTestModule(t, repo, "m", map[string]string{
		"src.txt":     "x\n",
		"_apply.toml": "[copy]\n\"out.txt\" = \"src.txt\"\n",
	})

	ac := &applyCmd{config: cfg}
	sess, err := ac.startSession()
	if err != nil {
		t.Fatalf("startSession: %v", err)
	}
	defer sess.close()

	// The script plays the generated profile's `homebase()` function: write one
	// JSON request to FD 3 (write-only there: the request pipe's write end), then
	// block on FD 4 (read-only: the ack pipe's read end) until the parent answers.
	// The session's own listener applies the request and acks, exactly as in a
	// real apply pass — the test does not drive the protocol itself.
	body := "#!/usr/bin/env bash\n" +
		"printf '{\"name\":\"applyTOML\",\"wd\":\"" + mod + "\",\"args\":[\".\"]}\n' >&3 || exit 9\n" +
		"IFS= read -r -t 30 ack <&4 || exit 8\n" +
		"printf '%s\\n' \"$ack\" > \"" + filepath.Join(repo, "ack.txt") + "\"\n"
	script := filepath.Join(repo, "handshake.sh")
	writeFile(t, script, body)
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := RunApplyProfile(cfg, sess, script); err != nil {
		t.Fatalf("apply profile run: %v", err)
	}

	// The script's own wait proves FD 4: it would exit 8 (unreachable profile)
	// rather than return, and RunApplyProfile above would have failed.
	ackBody, err := os.ReadFile(filepath.Join(repo, "ack.txt"))
	if err != nil {
		t.Fatalf("the profile never read an ack on FD 4: %v", err)
	}
	if strings.TrimSpace(string(ackBody)) != "OK" {
		t.Errorf("ack = %q, want OK", strings.TrimSpace(string(ackBody)))
	}

	// and the request it sent over FD 3 really applied the module's toml
	body2, err := os.ReadFile(filepath.Join(mod, "out.txt"))
	if err != nil {
		t.Fatalf("the requested _apply.toml was not applied: %v", err)
	}
	if string(body2) != "x\n" {
		t.Errorf("copied body = %q, want \"x\\n\"", string(body2))
	}
}

func readMessage(t *testing.T, r *os.File) (Message, error) {
	t.Helper()

	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		return Message{}, fmt.Errorf("no JSON line on FD 3: %w", err)
	}
	var msg Message
	if err := json.Unmarshal([]byte(line), &msg); err != nil {
		return Message{}, fmt.Errorf("decoding %q: %w", line, err)
	}
	return msg, nil
}

// TestCloseWithARequestInFlight: a writer that never reads its ack is documented
// fire-and-forget, so the listener can still be answering a request when the run
// ends and the deferred close runs. close must not write to the descriptors the
// listener is reading (it closes them, which is what the scanner is waiting for),
// and both the defer and the interrupt handler can call it, so the body runs once.
// Under -race this is the test that fails if the fds are nil'd or closed twice.
func TestCloseWithARequestInFlight(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)
	mod := filepath.Join(repo, "m")
	writeTestModule(t, repo, "m", map[string]string{
		"src.txt":     "x\n",
		"_apply.toml": "[copy]\n\"out.txt\" = \"src.txt\"\n",
	})

	ac := &applyCmd{config: cfg}
	sess, err := ac.startSession()
	if err != nil {
		t.Fatalf("startSession: %v", err)
	}

	b, err := json.Marshal(Message{Name: "applyTOML", Wd: mod, Args: []string{"."}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.w.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}

	// No ack is read and no script is running: close races the listener directly.
	sess.close()
	sess.close() // the interrupt handler can ask a second time

	if _, err := os.ReadFile(filepath.Join(mod, "out.txt")); err != nil {
		t.Fatalf("the in-flight request was dropped: %v", err)
	}
}

// TestApplyProfileEnvIsConstrainedWithoutASession: the script environment -- the
// pinned PATH in it -- belongs to running the apply profile, not to holding the
// IPC pipes, so a run with no session (a hand-run or a test) must get it too. That
// path used to leave cmd.Env nil, which hands the script the caller's whole
// environment, PATH included.
func TestApplyProfileEnvIsConstrainedWithoutASession(t *testing.T) {
	cfg, repo := newApplyTestConfig(t)

	t.Setenv("PATH", "/tmp/should-not-be-used:"+os.Getenv("PATH"))

	script := filepath.Join(repo, ".generated", "probe.sh")
	writeFile(t, script, "#!/usr/bin/env bash\nprintf '%s' \"$PATH\" > \"$PWD/path.txt\"\n")
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := RunApplyProfile(cfg, nil, script); err != nil {
		t.Fatalf("RunApplyProfile: %v", err)
	}

	body, err := os.ReadFile(filepath.Join(repo, "path.txt"))
	if err != nil {
		t.Fatalf("the probe never ran: %v", err)
	}
	got := string(body)
	if strings.Contains(got, "should-not-be-used") {
		t.Errorf("the script ran with the caller's PATH: %q", got)
	}
	if !strings.HasPrefix(got, "/usr/local/bin:") {
		t.Errorf("the script got no pinned PATH: %q", got)
	}
}

// TestSessionEnvMatchesPlainEnv: the environment a session caches and the one built
// for a session-less run carry the same content, so nothing an apply script depends
// on quietly differs between the two paths.
func TestSessionEnvMatchesPlainEnv(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)

	ac := &applyCmd{config: cfg}
	sess, err := ac.startSession()
	if err != nil {
		t.Fatalf("startSession: %v", err)
	}
	defer sess.close()

	got, want := sess.scriptEnv(), applyScriptEnv(cfg)
	// envmap builds from a map, so the entry order varies: compare the content.
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("session env and plain env differ:\n session: %q\n plain:   %q", got, want)
	}
}

// TestIdleSessionClosesQuietly: closing the request pipe's read end is how an
// apply pass ends, and a listener parked in read then returns os.ErrClosed rather
// than EOF. That is the expected last word, so it must not reach the user -- an
// idle session that is closed used to print
// `listenFD3: scanner error: read |0: file already closed` after every apply.
func TestIdleSessionClosesQuietly(t *testing.T) {
	cfg, _ := newApplyTestConfig(t)

	ac := &applyCmd{config: cfg}
	sess, err := ac.startSession()
	if err != nil {
		t.Fatalf("startSession: %v", err)
	}

	// Let the listener park in its read, which is where close() finds it in a real
	// pass: the apply script has exited and nothing is in flight.
	time.Sleep(100 * time.Millisecond)

	var logged bytes.Buffer
	log.SetOutput(&logged)
	sess.close()
	log.SetOutput(os.Stderr)

	if got := logged.String(); strings.Contains(got, "scanner error") {
		t.Errorf("closing an idle session logged the shutdown as a fault: %q", got)
	}
}
