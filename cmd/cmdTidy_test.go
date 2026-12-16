package cmd

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/rwx7/homebase/pkg/config"
)

// newTidyRepo builds a test config backed by a git initialized temp repo.
func newTidyRepo(t *testing.T) (*config.Configuration, string, func(args ...string)) {
	t.Helper()

	cfg, repo := newTestConfig(t)

	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}

	git("init", "-q")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "test")
	git("config", "commit.gpgsign", "false")

	return cfg, repo, git
}

func runTidy(t *testing.T, cfg *config.Configuration, args ...string) (string, error) {
	t.Helper()

	root := &cobra.Command{Use: "homebase"}
	if err := newTidyCmd(root, cfg); err != nil {
		t.Fatal(err)
	}
	root.SetArgs(append([]string{"tidy"}, args...))

	return captureStdout(t, func() error { return root.Execute() })
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w

	fnErr := fn()

	os.Stdout = orig
	w.Close()

	b, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(b), fnErr
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// requireLine asserts a line containing want also contains every substring.
func requireLine(t *testing.T, out, want string, substrings ...string) {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, want) {
			continue
		}
		for _, substring := range substrings {
			if !strings.Contains(line, substring) {
				t.Fatalf("line %q is missing %q\noutput:\n%s", line, substring, out)
			}
		}
		return
	}
	t.Fatalf("no line containing %q\noutput:\n%s", want, out)
}

func requireNoLine(t *testing.T, out, substring string) {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, substring) {
			t.Fatalf("unexpected line %q\noutput:\n%s", line, out)
		}
	}
}

func TestTidyPrintsOnlyTrackedFiles(t *testing.T) {
	cfg, repo, git := newTidyRepo(t)

	// keep "~/..." targets outside of the repo
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	module := filepath.Join(repo, "zsh")
	writeTestFile(t, filepath.Join(module, "_apply.toml"), `
[render]
"foo.toml" = "foo.toml.j2"

[copy]
"clean.txt" = "clean.src"
"ignored.txt" = "ignored.src"
"staged.txt" = "staged.src"

[link]
"~/zshrc" = "zshrc"
`)
	writeTestFile(t, filepath.Join(module, "foo.toml"), "generated\n")
	writeTestFile(t, filepath.Join(module, "clean.txt"), "clean\n")
	writeTestFile(t, filepath.Join(module, "ignored.txt"), "ignored\n")
	writeTestFile(t, filepath.Join(module, "staged.txt"), "staged\n")
	writeTestFile(t, filepath.Join(module, ".gitignore"), "ignored.txt\n")

	git("add", ".")
	// foo.toml and staged.txt stay out of the commit: untracked vs staged
	git("rm", "--cached", "-q", "zsh/foo.toml", "zsh/staged.txt")
	git("commit", "-qm", "base")
	git("add", "zsh/staged.txt")

	out, err := runTidy(t, cfg)
	if err != nil {
		t.Fatal(err)
	}

	requireLine(t, out, "note:", "auto-created by `homebase apply`", "not to add them to git")
	requireLine(t, out, "clean.txt", "copy", "committed")
	requireLine(t, out, "staged.txt", "copy", "staged:added")
	requireNoLine(t, out, "foo.toml")
	requireNoLine(t, out, "ignored.txt")
	requireNoLine(t, out, "zshrc")
	requireLine(t, out, "summary:", "2 of 4 generated file(s) are tracked by git")
	requireLine(t, out, "hint:", "tidy --fix", "remove them from the git index")
}

func TestTidyReportsStagedAndModified(t *testing.T) {
	cfg, repo, git := newTidyRepo(t)

	module := filepath.Join(repo, "zsh")
	writeTestFile(t, filepath.Join(module, "_apply.toml"), `
[copy]
"dirty.txt" = "dirty.src"
"pending.txt" = "pending.src"
`)
	writeTestFile(t, filepath.Join(module, "dirty.txt"), "dirty\n")
	writeTestFile(t, filepath.Join(module, "pending.txt"), "pending\n")

	git("add", ".")
	git("commit", "-qm", "base")
	git("rm", "--cached", "-q", "zsh/pending.txt")

	// dirty.txt is staged and then changed again: MM
	writeTestFile(t, filepath.Join(module, "dirty.txt"), "changed\n")
	git("add", "zsh/dirty.txt")
	writeTestFile(t, filepath.Join(module, "dirty.txt"), "changed again\n")

	out, err := runTidy(t, cfg)
	if err != nil {
		t.Fatal(err)
	}

	requireLine(t, out, "dirty.txt", "staged:modified", "worktree:modified")
	requireNoLine(t, out, "pending.txt")
	requireLine(t, out, "summary:", "1 of 2 generated file(s) are tracked by git")
}

func TestTidyFixIsIdempotent(t *testing.T) {
	cfg, repo, git := newTidyRepo(t)

	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	module := filepath.Join(repo, "zsh")
	writeTestFile(t, filepath.Join(module, "_apply.toml"), `
[render]
"foo.toml" = "foo.toml.j2"
"sub/bar.conf" = "sub/bar.conf.j2"

[copy]
"committed.txt" = "committed.src"

[link]
"~/zshrc" = "zshrc"
`)
	writeTestFile(t, filepath.Join(module, "foo.toml"), "generated\n")
	writeTestFile(t, filepath.Join(module, "sub/bar.conf"), "generated\n")
	writeTestFile(t, filepath.Join(module, "committed.txt"), "committed\n")

	git("add", "zsh/committed.txt")
	git("commit", "-qm", "base")

	out, err := runTidy(t, cfg, "--fix")
	if err != nil {
		t.Fatal(err)
	}
	requireLine(t, out, "zsh/foo.toml", "Added to .gitignore:")
	requireLine(t, out, "zsh/sub/bar.conf", "Added to .gitignore:")
	requireLine(t, out, "zsh/committed.txt", "Added to .gitignore:")
	requireLine(t, out, "removed from the git index", "1 file(s)")
	requireLine(t, out, "tidy --fix:", "3 line(s) added")

	// committed.txt left the git index but not the work tree
	ls, err := exec.Command("git", "-C", repo, "ls-files", "--", "zsh/committed.txt").Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 0 {
		t.Fatalf("committed.txt is still in the git index: %q", ls)
	}
	if got := readTestFile(t, filepath.Join(module, "committed.txt")); got != "committed\n" {
		t.Fatalf("committed.txt must stay on disk, got %q", got)
	}

	// git ignores the generated files now
	git("check-ignore", "zsh/foo.toml", "zsh/sub/bar.conf")

	gitignore := strings.Split(strings.TrimRight(readTestFile(t, filepath.Join(module, ".gitignore")), "\n"), "\n")
	want := []string{"foo.toml", "sub/bar.conf", "committed.txt"}
	if len(gitignore) != len(want) {
		t.Fatalf("unexpected .gitignore: %q", gitignore)
	}
	for i, line := range want {
		if gitignore[i] != line {
			t.Fatalf("unexpected .gitignore: %q", gitignore)
		}
	}

	// a second run adds nothing
	out, err = runTidy(t, cfg, "--fix")
	if err != nil {
		t.Fatal(err)
	}
	requireLine(t, out, "tidy --fix:", "0 line(s) added")

	after := readTestFile(t, filepath.Join(module, ".gitignore"))
	if after != "foo.toml\nsub/bar.conf\ncommitted.txt\n" {
		t.Fatalf(".gitignore changed on the second run: %q", after)
	}
	requireNoLine(t, out, "zshrc")
}

func TestTidyOKWhenNothingTracked(t *testing.T) {
	cfg, repo, _ := newTidyRepo(t)

	module := filepath.Join(repo, "zsh")
	writeTestFile(t, filepath.Join(module, "_apply.toml"), `
[render]
"foo.toml" = "foo.toml.j2"
`)
	writeTestFile(t, filepath.Join(module, "foo.toml"), "generated\n")

	out, err := runTidy(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	requireLine(t, out, "OK no generated files are tracked by git")
	requireLine(t, out, "hint:", "1 target(s) are not yet ignored", "tidy --fix")
	requireNoLine(t, out, "foo.toml")
}

func TestTidySkipsModulesWithoutApplyTOML(t *testing.T) {
	cfg, repo, git := newTidyRepo(t)

	writeTestFile(t, filepath.Join(repo, "zsh", "foo.toml"), "x\n")
	git("add", ".")
	git("commit", "-qm", "base")

	out, err := runTidy(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no _apply.toml targets found") {
		t.Fatalf("expected empty report, got:\n%s", out)
	}
}

func TestTidyGeneratedDirTracked(t *testing.T) {
	cfg, repo, git := newTidyRepo(t)
	cfg.HomebaseTOML.GeneratedDir = ".generated"

	writeTestFile(t, filepath.Join(repo, "zsh", "_apply.toml"), "[copy]\n\"a.txt\" = \"a.src\"\n")
	writeTestFile(t, filepath.Join(repo, "zsh", "a.txt"), "x\n")
	writeTestFile(t, filepath.Join(repo, ".generated", "load.zsh"), "#!/usr/bin/env bash\n")

	git("add", ".")
	git("commit", "-qm", "base")

	out, err := runTidy(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	requireLine(t, out, "note:", "auto-created by `homebase apply`")
	requireLine(t, out, ".generated", "generated", "committed")

	out, err = runTidy(t, cfg, "--fix")
	if err != nil {
		t.Fatal(err)
	}
	requireLine(t, out, "/.generated/", "Added to .gitignore (repo root):")

	if !strings.Contains(readTestFile(t, filepath.Join(repo, ".gitignore")), "/.generated/") {
		t.Fatalf("repo .gitignore missing /.generated/\n%s", out)
	}
	ls, err := exec.Command("git", "-C", repo, "ls-files", "--", ".generated").Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 0 {
		t.Fatalf("generated dir is still in the git index: %q", ls)
	}

	// second run is a no-op
	out, err = runTidy(t, cfg, "--fix")
	if err != nil {
		t.Fatal(err)
	}
	requireLine(t, out, "tidy --fix:", "0 line(s) added")
}

func TestTidyGeneratedDirIgnoredNotTracked(t *testing.T) {
	cfg, repo, _ := newTidyRepo(t)
	cfg.HomebaseTOML.GeneratedDir = ".generated"

	writeTestFile(t, filepath.Join(repo, ".gitignore"), "/.generated/\n")
	writeTestFile(t, filepath.Join(repo, ".generated", "load.zsh"), "#!/usr/bin/env bash\n")

	out, err := runTidy(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	requireNoLine(t, out, ".generated")
	requireNoLine(t, out, "hint:")
}

func TestTidyUnknownModule(t *testing.T) {
	cfg, _ := newTestConfig(t)

	_, err := runTidy(t, cfg, "nope")
	if err == nil || !strings.Contains(err.Error(), "module not found: nope") {
		t.Fatalf("expected module not found error, got %v", err)
	}
}

func TestTidyRequiresGitRepo(t *testing.T) {
	cfg, repo := newTestConfig(t)

	if cmd := exec.Command("git", "-C", repo, "rev-parse", "--is-inside-work-tree"); cmd.Run() == nil {
		t.Skip("temp dir is already inside a git repo")
	}

	writeTestFile(t, filepath.Join(repo, "zsh", "_apply.toml"), "[copy]\n\"foo.txt\" = \"foo.src\"\n")
	writeTestFile(t, filepath.Join(repo, "zsh", "foo.txt"), "x\n")

	_, err := runTidy(t, cfg)
	if err == nil || !strings.Contains(err.Error(), "git") {
		t.Fatalf("expected a git repository error, got %v", err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
