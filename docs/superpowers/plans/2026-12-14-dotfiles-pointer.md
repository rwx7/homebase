# Dotfiles Dir Pointer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make a pointer file the single source of truth for the active dotfiles dir, split switching (`homebase use`) from syncing (`homebase apply`), and stop the rc files from clobbering the choice.

**Architecture:** A pointer file at `~/.config/homebase/dotfiles` holds the absolute active dir. `config.ResolveRepoEnv` becomes pointer-first (pointer → env → default), so the pointer always wins when present and the rc-clobber leakage dies. `homebase use DIR` writes the pointer then applies; `homebase apply` errors "run `homebase use` first" when the pointer is missing. `use`/`init` run without a pre-existing repo dir so `use` is the fresh-install entry point. Shell rc templates derive `DOTFILES` from the pointer.

**Tech Stack:** Go (cobra, `github.com/rwx7/homebase`), bash/zsh rc snippets, Jinja templates in the dotfiles repo.

**Spec:** `packages/homebase/docs/superpowers/specs/2026-12-14-dotfiles-pointer-design.md`

## Global Constraints

- Pointer path: `~/.config/homebase/dotfiles` (XDG). Holds an absolute path only.
- Default dir: `$HOME/dotfiles` everywhere. `config.RepoDirDefault` changes `~/.dotfiles` → `~/dotfiles`.
- rc line (exact, verified in bash and zsh):
  ```sh
  _p="$(cat "$HOME/.config/homebase/dotfiles" 2>/dev/null || true)"
  export DOTFILES="${_p:-$HOME/dotfiles}"
  ```
- `apply` missing/empty-pointer error text: `run `homebase use` first`.
- `use DIR` errors when DIR does not exist; expands `~` to an absolute path before writing.
- Resolution precedence: **pointer → env (`HOMEBASE_VAR`-named var) → `RepoDirDefault`**. Pointer wins when present; env is a fallback only.
- `HOMEBASE_VAR` naming stays as-is; only the value source gains the pointer.
- No new dependencies. Reuse the existing embedded-template fallback; do not reimplement it.

## Review Focus

Failure modes the spec implies but no task's happy-path tests exercise. Each is pinned by a test in the owning task below.

1. **Pointer file with a trailing newline** — `cat`/`ReadPointer` must trim it, or the dir path carries a `\n` and every child resolves a phantom path. → Task 1.
2. **`use ~/x`** — the tilde must expand to an absolute path before writing, or children expand `~` against their own CWD. → Task 5.
3. **Zero-byte pointer** — rc and `ReadPointer` must fall back to the default, never export an empty `DOTFILES`. → Task 1 and Task 6.
4. **Pointer naming a dir that was deleted after `use`** — `apply` must error clearly, not apply against a phantom repo. → Task 4.
5. **`use DIR` where DIR has no `.homebase`** — templates resolve from the embedded fallback; apply still works (bare repo). → Task 5.

## File Structure

- Create `pkg/config/pointer.go` — pointer path, read, write. One responsibility: the pointer file.
- Create `pkg/config/pointer_test.go` — its tests.
- Modify `pkg/config/config.go` — `ResolveRepoEnv` pointer-first; `RepoDirDefault`; `Init` tolerates a missing repo dir for bootstrap.
- Modify `pkg/config/envcontract_test.go` — default-path assertion; add pointer-precedence test.
- Create `cmd/cmdUse.go` + `cmd/cmdUse_test.go` — the `use` command.
- Modify `cmd/cli.go` — subcommand dispatch (bootstrap vs guarded vs strict); register `use`.
- Modify `cmd/cmdApply.go` + `cmd/cmdApply_test.go` — pointer guard; extract the apply pass into a callable.
- Modify dotfiles-repo rc templates (Task 6).
- Modify `SPEC.md`, `README.md` (Task 2).

---

### Task 1: Pointer file read/write

**Files:**
- Create: `pkg/config/pointer.go`
- Test: `pkg/config/pointer_test.go`

**Interfaces:**
- Consumes: nothing (leaf).
- Produces:
  - `func PointerPath() string` — `filepath.Join(util.Home(), ".config", "homebase", "dotfiles")`.
  - `func ReadPointer() (string, bool)` — returns the trimmed path and `true` when the file exists and is non-empty; `("", false)` when missing or zero-byte.
  - `func WritePointer(dir string) error` — writes `dir` (absolute) to `PointerPath()`, creating parent dirs.

- [ ] **Step 1: Write the failing tests** in `pkg/config/pointer_test.go`:

```go
func TestPointerPath(t *testing.T) {
    t.Setenv("HOME", "/home/u")
    want := "/home/u/.config/homebase/dotfiles"
    if got := PointerPath(); got != want {
        t.Errorf("PointerPath = %q, want %q", got, want)
    }
}

func TestWriteThenReadPointer(t *testing.T) {
    t.Setenv("HOME", t.TempDir())
    dir := filepath.Join(os.Getenv("HOME"), "dots")
    if err := WritePointer(dir); err != nil {
        t.Fatalf("WritePointer: %v", err)
    }
    got, ok := ReadPointer()
    if !ok || got != dir {
        t.Errorf("ReadPointer = %q,%v; want %q,true", got, ok, dir)
    }
}

func TestReadPointerTrimsNewline(t *testing.T) {
    home := t.TempDir()
    t.Setenv("HOME", home)
    os.MkdirAll(filepath.Dir(PointerPath()), 0o755)
    os.WriteFile(PointerPath(), []byte("/lab/dots\n"), 0o644)
    got, ok := ReadPointer()
    if !ok || got != "/lab/dots" {
        t.Errorf("ReadPointer = %q,%v; want %q,true (newline trimmed)", got, ok, "/lab/dots")
    }
}

func TestReadPointerMissing(t *testing.T) {
    t.Setenv("HOME", t.TempDir())
    if got, ok := ReadPointer(); ok || got != "" {
        t.Errorf("ReadPointer on missing = %q,%v; want %q,false", got, ok, "")
    }
}

func TestReadPointerEmpty(t *testing.T) {
    home := t.TempDir()
    t.Setenv("HOME", home)
    os.MkdirAll(filepath.Dir(PointerPath()), 0o755)
    os.WriteFile(PointerPath(), nil, 0o644)
    if got, ok := ReadPointer(); ok || got != "" {
        t.Errorf("ReadPointer on zero-byte = %q,%v; want %q,false", got, ok, "")
    }
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./pkg/config/ -run TestPointer -v` (plus the read/write names)
Expected: FAIL — `PointerPath`/`ReadPointer`/`WritePointer` undefined.

- [ ] **Step 3: Implement `pkg/config/pointer.go`**

`PointerPath` uses `util.Home()` (already exists). `ReadPointer` does `os.ReadFile`, `strings.TrimSpace`, returns `("", false)` on any read error or empty result. `WritePointer` does `os.MkdirAll(filepath.Dir(...))` then `os.WriteFile(path, []byte(dir), 0o644)` — no trailing newline; `ReadPointer` trims regardless.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./pkg/config/ -run "TestPointer|TestWriteThenRead|TestReadPointer" -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/config/pointer.go pkg/config/pointer_test.go
git commit -m "homebase: pointer file read/write for the dotfiles dir"
```

---

### Task 2: Pointer-first resolution + default dir

**Files:**
- Modify: `pkg/config/config.go` (`ResolveRepoEnv`, `RepoDirDefault`)
- Test: `pkg/config/envcontract_test.go`
- Modify: `SPEC.md`, `README.md`

**Interfaces:**
- Consumes: `ReadPointer()` from Task 1.
- Produces: `ResolveRepoEnv() RepoEnv` with precedence pointer → env → `RepoDirDefault`; `RepoDirDefault = "~/dotfiles"`.

- [ ] **Step 1: Update the default-path assertion (failing)** in `envcontract_test.go`. In `TestEnvTagDefaultsMatchTheResolver`, with `HOME` set to a temp dir and no pointer present, change the expected default:

```go
want := filepath.Join(os.Getenv("HOME"), "dotfiles") // was ".dotfiles"
```

Also add a precedence test:

```go
func TestPointerBeatsEnv(t *testing.T) {
    home := t.TempDir()
    t.Setenv("HOME", home)
    t.Setenv("HOMEBASE_VAR", "")
    t.Setenv("DOTFILES", "/from/env")
    os.MkdirAll(filepath.Dir(PointerPath()), 0o755)
    os.WriteFile(PointerPath(), []byte("/from/pointer"), 0o644)
    env := ResolveRepoEnv()
    if env.RepoDir != "/from/pointer" {
        t.Errorf("RepoDir = %q, want the pointer to beat the env", env.RepoDir)
    }
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./pkg/config/ -run "TestEnvTagDefaults|TestPointerBeatsEnv" -v`
Expected: FAIL — resolver still reads env only / default still `~/.dotfiles`.

- [ ] **Step 3: Implement in `pkg/config/config.go`**

Change `RepoDirDefault = "~/dotfiles"`. In `ResolveRepoEnv`, after resolving the variable name, try the pointer first:

```go
if dir, ok := ReadPointer(); ok {
    // pointer wins; fall through to env/default only when absent/empty
} else {
    dir = os.Getenv(name)
    if dir == "" {
        dir = RepoDirDefault
    }
}
```

Keep the existing `Untildify` + `filepath.Abs` tail so the pointer path is absolutized like the env path. The three env-driven tests (`TestInitPublishesTheRepoDirUnderTheConfiguredName`, `TestInitPublishesAnAlternateRepoVariable`, `TestInitReportsAMissingRepoDirAsAnError`) must stay green: they set env with no pointer, so the env fallback still feeds them.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./pkg/config/ -v`
Expected: PASS — new tests pass and the three env tests stay green.

- [ ] **Step 5: Update docs.** `SPEC.md:68,119` and `README.md:78` say default `~/.dotfiles`; change to `~/dotfiles` and note the pointer is the source of truth (pointer → env → default).

- [ ] **Step 6: Commit**

```bash
git add pkg/config/config.go pkg/config/envcontract_test.go SPEC.md README.md
git commit -m "homebase: resolve repo dir pointer-first, default ~/dotfiles"
```

---

### Task 3: Subcommand dispatch + bootstrap config

**Files:**
- Modify: `cmd/cli.go` (`Run`)
- Modify: `pkg/config/config.go` (bootstrap constructor)
- Test: `cmd/cli_test.go` (create if absent), `pkg/config/config_test.go`

**Interfaces:**
- Consumes: `ReadPointer()` (Task 1), `ResolveRepoEnv` (Task 2).
- Produces:
  - `func firstSubcommand(args []string) string` — first non-flag arg, skipping `--debug` (bool) and the values of `--shell`/`--templates-dir` (and `--flag=value` forms).
  - `func (cfg *Configuration) InitBootstrap() error` — like `Init` but does **not** require `RepoDir` to exist and skips `NewHomebaseTOML`/`LoadShell`; sets `RepoDir`, `HomeDir`, publishes env.
  - `func NewBootstrap() (*Configuration, error)` — `env.Parse` + `InitBootstrap`, no repo requirement.

- [ ] **Step 1: Write the failing tests.** Bootstrap config must succeed with no repo dir:

```go
func TestInitBootstrapToleratesMissingRepoDir(t *testing.T) {
    t.Setenv("HOME", t.TempDir())
    t.Setenv("DOTFILES", "")
    cfg := &Configuration{}
    if err := cfg.InitBootstrap(); err != nil {
        t.Fatalf("InitBootstrap over a missing repo: %v", err)
    }
    if cfg.RepoDir == "" {
        t.Error("RepoDir empty; want the resolved default")
    }
}
```

And a dispatch test for `firstSubcommand`:

```go
func TestFirstSubcommandSkipsFlags(t *testing.T) {
    cases := map[[]string]string{
        {"use", "~/x": "use"},
        {"--debug", "apply": "apply"},
        {"--shell", "zsh", "use": "use"},
        {"--templates-dir=/t", "init": "init"},
    }
    for args, want := range cases {
        if got := firstSubcommand(args); got != want {
            t.Errorf("firstSubcommand(%v) = %q, want %q", args, got, want)
        }
    }
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./pkg/config/ -run TestInitBootstrap -v; go test ./cmd/ -run TestFirstSubcommand -v`
Expected: FAIL — undefined.

- [ ] **Step 3: Implement.** `firstSubcommand` walks args: a token starting with `-` is a flag; if it is `--shell`/`--templates-dir` without `=`, skip the next token too; the first non-flag token is the subcommand. `InitBootstrap` mirrors `Init` minus the `ExistsDir` error and minus `NewHomebaseTOML`/`LoadShell`. In `Run`, branch on `firstSubcommand(args)`: `use`/`init` → `config.NewBootstrap()`; everything else → `config.New()` as today.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./pkg/config/ ./cmd/ -run "TestInitBootstrap|TestFirstSubcommand" -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/cli.go pkg/config/config.go cmd/cli_test.go pkg/config/config_test.go
git commit -m "homebase: bootstrap dispatch so use/init need no existing repo"
```

---

### Task 4: `apply` pointer guard

**Files:**
- Modify: `cmd/cli.go` (guard in the dispatch), `cmd/cmdApply.go`
- Test: `cmd/cmdApply_test.go`

**Interfaces:**
- Consumes: `ReadPointer()` (Task 1), `firstSubcommand` (Task 3).
- Produces: `apply` fails fast with `run `homebase use` first` when the pointer is missing/empty; when a pointer exists but names a missing dir, the existing `missingError` still fires.

- [ ] **Step 1: Write the failing tests.**

```go
func TestApplyMissingPointerErrors(t *testing.T) {
    t.Setenv("HOME", t.TempDir()) // no pointer written
    err := runHomebase([]string{"apply"})
    if err == nil || !strings.Contains(err.Error(), "homebase use") {
        t.Errorf("apply with no pointer = %v; want the 'run `homebase use` first' error", err)
    }
}
```

Add a deleted-dir case: write a pointer to a path that does not exist, expect a clear repo-missing error, not a silent apply.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./cmd/ -run TestApply -v`
Expected: FAIL — apply proceeds against the fallback instead of erroring.

- [ ] **Step 3: Implement.** In `Run`'s dispatch, when `firstSubcommand(args) == "apply"`, read the pointer before building the strict config: if `ReadPointer()` returns `false`, return `fmt.Errorf("run `homebase use` first")`. Otherwise proceed with `config.New()` (pointer present → resolves from it). Extract the apply pass from `applyCmd.runE` into a callable `runApply(cfg)` so Task 5 can reuse it; behavior unchanged.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./cmd/ -run TestApply -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/cli.go cmd/cmdApply.go cmd/cmdApply_test.go
git commit -m "homebase: apply errors until a dotfiles pointer exists"
```

---

### Task 5: `homebase use` command

**Files:**
- Create: `cmd/cmdUse.go`, `cmd/cmdUse_test.go`
- Modify: `cmd/cli.go` (register `cmdUse`)

**Interfaces:**
- Consumes: `WritePointer` (Task 1), `runApply(cfg)` (Task 4), `config.NewBootstrap` (Task 3), `util.Untildify`/`filepath.Abs`.
- Produces: `cmdUse(parent, cfg)` register func; `homebase use DIR` writes the absolute DIR to the pointer then applies.

- [ ] **Step 1: Write the failing tests.**

```go
func TestUseWritesAbsolutePointer(t *testing.T) {
    home := t.TempDir()
    t.Setenv("HOME", home)
    dir := filepath.Join(home, "lab", "dots") // must exist; contains homebase.toml for apply
    seedRepo(t, dir)
    if err := runHomebase([]string{"use", "~/lab/dots"}); err != nil {
        t.Fatalf("use: %v", err)
    }
    got, ok := ReadPointer()
    if !ok || got != dir {
        t.Errorf("pointer = %q,%v; want absolute %q,true", got, ok, dir)
    }
}

func TestUseMissingDirErrors(t *testing.T) {
    t.Setenv("HOME", t.TempDir())
    err := runHomebase([]string{"use", filepath.Join(os.Getenv("HOME"), "nope")})
    if err == nil {
        t.Fatal("use over a missing dir = nil; want an error, nothing written")
    }
}
```

Bare-repo case (Review Focus #5): a DIR with no `.homebase` still applies via the embedded fallback.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./cmd/ -run TestUse -v`
Expected: FAIL — `use` unregistered.

- [ ] **Step 3: Implement `cmd/cmdUse.go`.** Model on `cmdInit`. `RunE`: take `args[0]`; `util.Untildify` + `filepath.Abs`; if `!util.ExistsDir(dir)` return an error naming the path and write nothing; `WritePointer(dir)`; then re-resolve a strict config (`config.New()`, pointer now present) and call `runApply(cfg)`. Register `cmdUse` in `cli.go`'s `registerSubCommands` list. Because `use` is dispatched via `NewBootstrap` (Task 3), it reaches `RunE` without a pre-existing repo.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./cmd/ -run TestUse -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/cmdUse.go cmd/cmdUse_test.go cmd/cli.go
git commit -m "homebase: use command sets the dotfiles pointer and applies"
```

---

### Task 6: rc templates derive DOTFILES from the pointer

**Files (dotfiles repo — cross-package):**
- Modify: `packages/dotfiles/zsh/config/zshenv`, `packages/dotfiles/zsh/config/zshenv.j2`
- Modify: `packages/dotfiles/bash/config/bashenv_wrapper`, `packages/dotfiles/bash/config/bashenv_wrapper.j2`

**Interfaces:**
- Consumes: the pointer path from Task 1.
- Produces: rc files that set `DOTFILES` from the pointer with the `:-$HOME/dotfiles` guard.

- [ ] **Step 1: Replace the hardcoded export.** In each file, the current line is `export DOTFILES="<hardcoded or rendered path>"` (zshenv:10, bashenv_wrapper.j2:4). Replace it with the two-line block from Global Constraints. In the `.j2` files the block is static (the pointer path needs no Jinja rendering), so drop the `HB_REPO_DIR` substitution on that line.

- [ ] **Step 2: Verify in both shells** (isolated, as done during design). For each of pointer-set / pointer-empty / pointer-missing, run the block under `bash --norc` and a clean `zsh` and assert `DOTFILES` equals the pointer or `$HOME/dotfiles`.

```bash
P=/tmp/hb_ptrfile
for case in set empty missing; do
  case $case in set) echo /lab/dots > "$P";; empty) : > "$P";; missing) rm -f "$P";; esac
  out=$(env -i HOME=/home/u bash --norc -c \
    '_p="$(cat /tmp/hb_ptrfile 2>/dev/null || true)"; printf "%s" "${DOTFILES:-${_p:-/home/u/dotfiles}}"')
  echo "$case -> $out"
done
```

Expected: `set -> /lab/dots`, `empty -> /home/u/dotfiles`, `missing -> /home/u/dotfiles`.

- [ ] **Step 3: Note the variants.** `packages/dotfiles/zgenom/config/zshenv{,.j2}` and the homebase skeleton copy (`internal/assets/_assets/skeletons/zsh/zsh/config/zshenv`) carry the same line; update them if they are deployed, or leave a follow-up. The one-time install that writes `~/.zshenv`/`~/.bashenv` is a separate task (spec non-goal).

- [ ] **Step 4: Commit** (dotfiles repo)

```bash
git add zsh/config/zshenv zsh/config/zshenv.j2 bash/config/bashenv_wrapper bash/config/bashenv_wrapper.j2
git commit -m "dotfiles: rc derives DOTFILES from the homebase pointer"
```

---

## Self-review notes

- Spec coverage: pointer path (T1), default dir (T2), `use`=set+apply (T5), `apply` guard (T4), rc line (T6), env override dropped in favor of pointer-first (T2), `.homebase`-absent embedded fallback (T5 bare-repo test), fresh-box relax (T3). All spec sections map to a task.
- The pivotal task is **T3** (dispatch + bootstrap): it is what lets `use`/`init` run before a repo exists and lets `apply` guard before the fallback resolves. If T3's dispatch shape changes, T4/T5 adapt; the pointer and resolution tasks (T1/T2) are unaffected.
- Cross-package: T6 lives in the dotfiles repo, not homebase. Commit there separately.