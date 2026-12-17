package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rwx7/homebase/pkg/config"
)

// loaderTimingsFixture renders one shipped loader for dialect into a temp repo
// holding two modules, and returns the loader path plus that repo. The loader is
// the real shipped template over a real payload, so what it writes is what a
// person's shell startup writes.
func loaderTimingsFixture(t *testing.T, dialect string) (loader, repo string) {
	t.Helper()

	if _, err := exec.LookPath("walrus"); err != nil {
		t.Skip("walrus not installed")
	}

	cfg, repo := newApplyTestConfig(t)
	shell, err := config.NewShellTOML("", "@shell_templates/"+dialect)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShellTOML = shell
	// built by hand, so the variable the templates interpolate has to be set the
	// way config loading would set it
	cfg.HomebaseVar = "DOTFILES"
	cfg.HomebaseTOML.TemplateRenderers = map[string]string{
		".j2": "walrus render --trust-path " + repo + " {{TARGET}}={{SOURCE}}",
	}

	// The names are load-bearing. "a bad mod" has a space, which a real module
	// directory may have, and it is also the slowest: sort keys a row by its second
	// whitespace field, so a spaced name makes that key non-numeric and the row stops
	// competing on its duration. "z1" sorts after it as text, so if the durations are
	// not what ordered the rows, z1 lands first and this test says so.
	for _, name := range []string{"m1", "z1", "a bad mod"} {
		body := "HB_TEST_CFG=1\n"
		if name == "a bad mod" {
			body = "sleep 0.12\n"
		} else if name == "z1" {
			body = "sleep 0.06\n"
		}
		writeTestModule(t, repo, name, map[string]string{
			"+env.sh":            "# env\n",
			"+config." + dialect: body,
		})
	}
	writeFile(t, filepath.Join(repo, "funcs", "homebase.sh"), "# homebase funcs\n")

	if err := cfg.LoadProfile(); err != nil {
		t.Fatal(err)
	}
	loader, err = (&applyCmd{config: cfg}).buildShellLoader(dialect)
	if err != nil {
		t.Fatal(err)
	}
	// `homebase apply` concatenates the env scripts into this one file, which the
	// loader sources in a single statement
	writeFile(t, filepath.Join(repo, ".generated", "env"), "HB_TEST_ENV=loaded\n")

	return loader, repo
}

// sourceLoader sources loader in shell and returns what it printed. prof=true
// runs the startup a profiling user would run: HB_PROF=1 <shell>.
func sourceLoader(t *testing.T, shell, loader, repo string, prof bool, hbProf ...string) (stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(shell, append(cleanShellArgs(shell), "source '"+loader+"'")...)
	cmd.Dir = filepath.Dir(loader)
	// a real shell exports DOTFILES from its rc file before sourcing the loader
	cmd.Env = append(withoutVars(os.Environ()), "DOTFILES="+repo)
	if prof {
		cmd.Env = append(cmd.Env, "HB_PROF=1")
	} else if len(hbProf) > 0 {
		cmd.Env = append(cmd.Env, "HB_PROF="+hbProf[0])
	}
	var out, errB strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errB
	if err := cmd.Run(); err != nil {
		t.Fatalf("sourcing %s in %s failed: %v\nstdout:\n%s\nstderr:\n%s", loader, shell, err, out.String(), errB.String())
	}
	return out.String(), errB.String()
}

// cleanShellArgs starts the shell without its rc files. The live zsh config sets
// DOTFILES itself, so an rc file that runs first replaces the repo this fixture
// built and the loader goes looking for modules in someone else's dotfiles.
func cleanShellArgs(shell string) []string {
	if shell == "bash" {
		return []string{"--norc", "--noprofile", "-c"}
	}
	return []string{"-f", "-c"}
}

// withoutVars strips HB_PROF and DOTFILES from the inherited environment, so an
// "off" run is really off and the loader sees this run's repo: a duplicate
// DOTFILES entry is decided by the shell, and zsh keeps the first, which would be
// whatever repo the test process happens to be standing in.
func withoutVars(env []string) []string {
	out := make([]string, 0, len(env))
	for _, e := range env {
		if !strings.HasPrefix(e, "HB_PROF=") && !strings.HasPrefix(e, "DOTFILES=") {
			out = append(out, e)
		}
	}
	return out
}

// probeShellVars sources loader and then lists the shell's own variables matching
// prefix: the loader is sourced into an interactive shell, so anything it leaves
// behind is the user's, and in their child processes' environment too.
func probeShellVars(t *testing.T, shell, loader, repo, prefix string) string {
	t.Helper()

	list := "typeset -m '" + prefix + "*'"
	if shell == "bash" {
		list = "compgen -v '" + prefix + "'"
	}
	cmd := exec.Command(shell, append(cleanShellArgs(shell), "source '"+loader+"' 2>/dev/null; "+list)...)
	cmd.Env = append(withoutVars(os.Environ()), "DOTFILES="+repo)
	// the listing command exits non-zero when it matches nothing, which is the
	// pass condition, so only its output is evidence either way
	var out, errB strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errB
	_ = cmd.Run()
	if errB.Len() > 0 {
		t.Logf("%s leak probe said: %s", shell, strings.TrimSpace(errB.String()))
	}
	return strings.TrimSpace(out.String())
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// timingsLog reads the log loader wrote beside itself and splits it into its
// header line and its "<name> <n>ms" rows.
func timingsLog(t *testing.T, loader string) (header string, rows []string) {
	t.Helper()

	b, err := os.ReadFile(filepath.Join(filepath.Dir(loader), "loader_timings.log"))
	if err != nil {
		t.Fatalf("read timings log: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			header = line
			continue
		}
		rows = append(rows, line)
	}
	return header, rows
}

// rowMs returns the millisecond value of a "name 12ms" row.
func rowMs(t *testing.T, row string) int {
	t.Helper()

	fields := strings.Fields(row)
	if len(fields) < 2 {
		t.Fatalf("timings row %q has no millisecond field", row)
	}
	last := strings.TrimSuffix(fields[len(fields)-1], "ms")
	n, err := strconv.Atoi(last)
	if err != nil {
		t.Fatalf("timings row %q has a non-numeric duration: %v", row, err)
	}
	return n
}

func checkTimingsLog(t *testing.T, dialect, loader string, rows []string, header string) {
	t.Helper()

	if len(rows) > 0 && rows[0] != "" && !strings.HasPrefix(rows[0], "a bad mod/") {
		t.Errorf("%s timings log does not lead with the slowest module (a bad mod sleeps 120ms, z1 60ms):\n%%s", strings.Join(rows, "\n"))
	}

	if header == "" {
		t.Errorf("%s timings log has no # header, so a log from last week reads like this startup", dialect)
	} else if !strings.ContainsAny(header, "0123456789") {
		t.Errorf("%s timings log header carries no timestamp: %q", dialect, header)
	}

	if strings.Contains(strings.Join(rows, "\n"), `"`) {
		t.Errorf("%s timings log names are quoted, so grep and sort on the name break:\n%s", dialect, strings.Join(rows, "\n"))
	}

	// "sp mod" is not a cute name: a module directory may contain a space, the loader
	// proper handles that with quotes, and rows stored in an associative array have
	// to handle it too or the loader errors at every startup
	want := []string{"m1/+config." + dialect, "z1/+config." + dialect, "a bad mod/+config." + dialect, "env", "total"}
	got := map[string]int{}
	for _, r := range rows {
		name, ms := strings.Join(strings.Fields(r)[:len(strings.Fields(r))-1], " "), rowMs(t, r)
		got[name] = ms
	}
	for _, name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("%s timings log has no row for %q; rows:\n%s", dialect, name, strings.Join(rows, "\n"))
		}
	}
	if len(rows) != len(want) {
		t.Errorf("%s timings log has %d rows, want one per sourced module plus env plus total:\n%s", dialect, len(rows), strings.Join(rows, "\n"))
	}

	// rows arrive slowest-first, the way apply's summary reads; total is the
	// loader's own wall time and sits outside that order
	total := got["total"]
	prev := -1
	for _, r := range rows {
		name := strings.Join(strings.Fields(r)[:len(strings.Fields(r))-1], " ")
		if name == "total" {
			continue
		}
		ms := rowMs(t, r)
		if prev >= 0 && ms > prev {
			t.Errorf("%s timings rows are not slowest-first, %dms follows %dms:\n%s", dialect, ms, prev, strings.Join(rows, "\n"))
		}
		prev = ms
		if ms > total {
			t.Errorf("%s timings row %q costs %dms, more than the loader's own total of %dms: the clock math is wrong", dialect, r, ms, total)
		}
	}
}

// TestZshLoaderWritesTimingsLogOnlyUnderHBProf: the loader is sourced by every
// interactive shell, so profiling it must cost nothing when it is not asked for,
// must not print into the startup, and must not leave its bookkeeping in the
// user's shell. HB_PROF has to be set before the shell starts, which is exactly
// what `HB_PROF=1 zsh` does. Skips when zsh is not installed.
func TestZshLoaderWritesTimingsLogOnlyUnderHBProf(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not installed")
	}
	loader, repo := loaderTimingsFixture(t, "zsh")
	if os.Getenv("HB_DEBUG_LOADER") != "" {
		b, _ := os.ReadFile(loader)
		t.Logf("repo=%s loader=%s\n%s", repo, loader, b)
	}
	logPath := filepath.Join(filepath.Dir(loader), "loader_timings.log")
	_ = os.Remove(logPath)

	if out, errOut := sourceLoader(t, "zsh", loader, repo, false); strings.TrimSpace(out) != "" {
		t.Errorf("loader printed on a normal startup:\n%s", out)
	} else if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("loader wrote a timings log with HB_PROF unset (err=%v):\n%s", err, errOut)
	}

	if _, errOut := sourceLoader(t, "zsh", loader, repo, true); errOut != "" {
		t.Errorf("a profiled startup printed errors:\n%s", errOut)
	}
	header, rows := timingsLog(t, loader)
	checkTimingsLog(t, "zsh", loader, rows, header)

	// the log from the profiled run above is still on disk, and an unprofiled
	// startup must neither rewrite nor recreate it
	_ = os.Remove(logPath)
	if out, errOut := sourceLoader(t, "zsh", loader, repo, false, "on"); errOut != "" {
		t.Errorf("loader complained about HB_PROF=on instead of treating it as off:\n%s", errOut)
	} else if strings.TrimSpace(out) != "" || fileExists(logPath) {
		t.Errorf("loader profiled on HB_PROF=on:\n%s", out)
	}

	if leaked := probeShellVars(t, "zsh", loader, repo, "_hb_"); leaked != "" {
		t.Errorf("zsh loader left variables in the sourcing shell:\n%s", leaked)
	}
	if leaked := probeShellVars(t, "zsh", loader, repo, "HB_PROF"); leaked != "" {
		t.Errorf("zsh loader set HB_PROF in the sourcing shell: %q", leaked)
	}
}

// TestBashLoaderWritesTimingsLogOnlyUnderHBProf: the bash loader is the same
// program in another dialect, and the two have drifted before (last time a shipped
// fix landed in one and not the other), so it gets the identical contract.
func TestBashLoaderWritesTimingsLogOnlyUnderHBProf(t *testing.T) {
	loader, repo := loaderTimingsFixture(t, "bash")
	logPath := filepath.Join(filepath.Dir(loader), "loader_timings.log")
	_ = os.Remove(logPath)

	if out, errOut := sourceLoader(t, "bash", loader, repo, false); strings.TrimSpace(out) != "" {
		t.Errorf("loader printed on a normal startup:\n%s", out)
	} else if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("loader wrote a timings log with HB_PROF unset (err=%v):\n%s", err, errOut)
	}

	if _, errOut := sourceLoader(t, "bash", loader, repo, true); errOut != "" {
		t.Errorf("a profiled startup printed errors:\n%s", errOut)
	}
	header, rows := timingsLog(t, loader)
	checkTimingsLog(t, "bash", loader, rows, header)

	// the log from the profiled run above is still on disk, and an unprofiled
	// startup must neither rewrite nor recreate it
	_ = os.Remove(logPath)
	if out, errOut := sourceLoader(t, "bash", loader, repo, false, "on"); errOut != "" {
		t.Errorf("loader complained about HB_PROF=on instead of treating it as off:\n%s", errOut)
	} else if strings.TrimSpace(out) != "" || fileExists(logPath) {
		t.Errorf("loader profiled on HB_PROF=on:\n%s", out)
	}

	if leaked := probeShellVars(t, "bash", loader, repo, "_hb_"); leaked != "" {
		t.Errorf("bash loader left variables in the sourcing shell:\n%s", leaked)
	}
	if leaked := probeShellVars(t, "bash", loader, repo, "HB_PROF"); leaked != "" {
		t.Errorf("bash loader set HB_PROF in the sourcing shell: %q", leaked)
	}
}
