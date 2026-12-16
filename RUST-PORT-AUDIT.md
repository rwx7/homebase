# homebase — simplification audit (Rust-port preparation)

Date: 2026-11-14. Scope: whole Go tree of `packages/homebase` (58 files, 10,933 lines incl. tests),
embedded templates under `internal/assets/_assets`, `go.mod`.
Baseline at audit time: `go test ./...` green — 175 tests, 11 packages. `go vet` clean, `staticcheck` clean.
Load assumed: one developer machine, one shell startup and one apply per sync. Not a server.
Updated 2026-12-15: renderer status recorded — the external renderer is `walrus`, itself written in Rust;
new sections *Renderer: walrus — already Rust* and *Preparation before the rewrite*.

Symbols are used as anchors instead of line numbers where a range was not verified, because line numbers
drift. Verified line numbers are marked as such at the time of writing.

### Status

- [x] **1, 2, 3, 5 and 7 implemented** (2026-11-14). `go test ./...` green — 203 passing tests/subtests, 11 packages; `go vet`
  and `staticcheck` clean; end-to-end checks below re-run against the new binary. For finding 7 the
  strongest check was not the test suite: `apply` on a copy of the real 113-module repo, pristine-HEAD binary
  versus changed binary, in separate repo copies, produces byte-identical `.generated/` trees (both loaders,
  the apply profile, `env`, every `homebase_meta.json`) and byte-identical stdout once absolute paths are
  normalised. What landed:
  - **1** — `lock.go` (`lockPath`/`acquireLock`/`holdInstanceLock`/`heldBy`): `flock(LOCK_EX|LOCK_NB)`
    on `$DOTFILES/.homebase.lock`, holder PID written into the file for the message. `--kill-others`,
    `killOthers`, `isProcessAlive`, `getPidFilePath` and both 500 ms wait loops are gone — homebase
    never signals another process. A run that cannot take the lock exits 1.
  - **2** — `config.SplitFormatArg` replaces `fmt.Sprintf` + `shlex.Split` for the apply dialect, the
    enable check and `_enabled.sh`; `cmd/util.go` uses `exec.Command` with argv. A path with a space no
    longer turns modules off. (`RunShellStringInteractive` is gone: the enable check no longer needs it.)
  - **3** — `cmd/applysession.go`: `applySession` holds the two pipes, the listener and the script
    environment, opened by the apply pass that needs them and closed when it finishes. Commands other
    than apply open no fd in 3-9 (asserted). `Configuration.IPCFD/IPCW/IPCAckW/CachedEnv` are gone.
    `apply --toml` outside an apply pass applies the module directly instead of writing to whatever fd 3
    the Go runtime happened to leave there. FD 3/FD 4 order and the synchronous request→apply→ack are
    pinned by `TestApplySessionHandshakeOnFD3AndFD4`, which drives the real listener.
  - Remaining known hole, deliberately not fixed here: FD 3 is still inherited by everything the apply
    profile spawns, so a subprocess holding an unrelated pipe at fd 3 can post a request. A socketpair
    plus a per-run nonce token closes it; worth doing in the Rust port, where the same hand-off needs
    non-CLOEXEC descriptors anyway.
  - **5** — `[render]`/`[copy]`/`[link]` are `map[string]string`, rejected at parse time with a message
    naming the file, section, target, the value's shape and the line; `makePairs` and tidy lost their
    per-value type checks. See finding 5 for the port note about not trusting the TOML decoder's own
    position data.
  - **7** — one `ShellTOML.Spec(role)` replaces twelve getters; `Scripts` is a `map[Role][]Script`, so the
    two role switches and `roleBases` are gone. Fixed a latent bug found on the way: a role with no
    declared template used to glob `*<ext>` and claim every file in the module.
  - Findings 4, 6, 8-14 are untouched.

Repro sandbox used throughout:

```sh
go build -o /tmp/hb .
REPO=$(mktemp -d) && git init -q "$REPO"
printf 'version = "1"\nshells = ["zsh","bash"]\n' > "$REPO/homebase.toml"
export DOTFILES="$REPO" HOMEBASE_VAR=DOTFILES
```

---

## Must fix

### 1. `--kill-others` kills whatever process group the stale PID file happens to name

`main.go`: `killOthers`, the PID-file block in `main`, `getPidFilePath`, `isProcessAlive`

- What this is: homebase writes `$DOTFILES/.homebase.pid` and refuses to run while the file exists;
  `--kill-others` reads the PID back and signals it.
- Problem: reproduced. A live PID written into `.homebase.pid` makes every command exit 1
  (`homebase info` → rc=1, "Another homebase instance may be running"), and `homebase --kill-others`
  ran `syscall.Kill(-pgid, SIGTERM)` on that PID and killed the process. PIDs are recycled, so a crash
  plus reuse turns the lock-repair command into a way of killing an unrelated process group.
- Fix: replace the scheme with an OS-held lock: open the file, `flock(LOCK_EX|LOCK_NB)`, exit if it fails.
  Delete `--kill-others`' kill logic (a stale lock dies with the process). In Go that is
  `golang.org/x/sys/unix.Flock`, and it deletes ~70 lines of PID parsing, `isProcessAlive`, the two
  500 ms wait loops and the pgid fallback. In Rust: `fs2`/`flock`, about five lines.
- If we skip it: the port inherits the footgun, and one crash on a shared machine costs a real process.
- Repro:

  ```sh
  setsid sleep 300 & V=$!; sleep 0.3
  printf '%s' "$V" > "$REPO/.homebase.pid"
  /tmp/hb info; echo "rc=$?"            # rc=1, refuses to run
  /tmp/hb --kill-others                 # SIGTERM to the process group of $V
  kill -0 "$V" || echo "victim dead"    # victim dead
  ```

- [x] done — `flock` instead of a PID file; `--kill-others` deleted. Verified: an unrelated PID left in
  the lock file no longer blocks a run, a concurrent run is refused with the holder's PID and exits 1,
  and nothing is signalled.

### 2. Any path containing a space silently turns modules off

`pkg/config/profile.go`: `resolveEnable`, `runCommand`; `cmd/util.go`: `RunApplyProfile`,
`RunShellStringInteractive`

- What this is: the enable check and the apply-profile fallback build a command *string*
  (`fmt.Sprintf(applyFileFormat, path)`) and split it back into argv with `shlex.Split`.
- Problem: reproduced. Identical repo content under two paths:

  ```sh
  # /tmp/nospace      -> enabled = true
  # /tmp/space repo   -> enabled = false, disabled_reason = "enabled_script exited 127"
  ```

  The path becomes two argv words, so bash runs a file that does not exist. The same
  Sprintf+shlex shape runs again in `RunApplyProfile`'s non-executable fallback.
- Fix: stop round-tripping through a string. Split the *format* once (`shlex.Split(format)`), then append
  the path as a single argument. Three call sites, ~6 lines. Makes `shellescape` and one of the three
  `shlex` uses unnecessary.
- If we skip it: the Rust port re-implements the same bug, and a user with a space in `$DOTFILES` loses
  modules with only a warning line.
- [x] done — `config.SplitFormatArg` splits the format once and appends the path as one argv word;
  `RunApplyProfile`, `resolveEnable` and the `_enabled.sh` runner all take argv. Verified: a repo at
  `/tmp/e2e spaced` now reports both modules enabled and applies them. `RunShellStringInteractive` and
  `shellescape` went with it (`go mod tidy` dropped the dependency).

### 3. Apply's IPC pipes are created while registering subcommands, so every command carries them

`cmd/cmdApply.go`: `newApplyCmd` (the `if cfg.IPCFD == nil && cfg.IPCW == nil` block, currently L131),
`tomlIPC`, `listenFD3`

- What this is: `newApplyCmd` opens two pipe pairs, starts the FD 3 listener goroutine and installs a
  SIGTERM/SIGINT handler as a side effect of building the command tree.
- Problem: reproduced. In the production binary, while `homebase modules` runs, `/proc/self/fd` shows
  fd 3 `anon_inode:[eventpoll]`, fd 4 `anon_inode:[eventfd]` (Go runtime fds) and the two IPC pipe pairs
  at 5-8. Nothing breaks today, because `RunApplyProfile` hands the intended handles to the apply profile
  through `cmd.ExtraFiles`, which land in the child as FD 3 (request pipe write end) and FD 4 (ack pipe
  read end) — that is what the `homebase()` wrapper in `apply_profile.sh.j2` uses, and the apply path
  works end to end (verified below). What *is* broken: `homebase apply --toml .` on its own, outside an
  apply pass, hits Go's `os.NewFile(3, "pipe:w")`, the nil check never fires because the Go runtime owns
  fd 3, and the only symptom is `Error: write pipe:w: invalid argument`.
  Separately, `renderExternal` (`cmd/util.go`, spawns the renderer) and `runGit` (`cmd/cmdTidy.go`,
  spawns git) never close inherited fds, so a repo-configured renderer or module script inherits
  FD 3/FD 4 and can post `{"name":"applyTOML","wd":...,"args":["/abs/dir"]}` to the listener, which
  applies that directory's `_apply.toml` — `listenFD3` accepts an absolute `args[0]` as `moduleDir`.
  That is a copy/link/write primitive reachable from a repo you clone.
- Fix (three parts, all of them preserving the synchronous apply — see the guard rails below):
  1. move pipe creation, the listener goroutine and the signal handler out of `newApplyCmd` into `runE`,
     started after flag parsing and before the `RunApplyProfile` loop, torn down where `runE` closes
     `ackR`/`IPCW`/`listenerDone` today. Make `registerFunc` attach flags and a run body only.
  2. drop `IPCFD`, `IPCW`, `IPCAckW` and `CachedEnv` from `Configuration` (`pkg/config/config.go`, the
     verified fields block) and hold them in an `applySession` owned by `applyCmd`.
  3. make `tomlIPC` fall back to a direct `applyTOML(cfg, wd)` when FD 3 is absent or not a pipe, so
     `homebase apply --toml .` works standalone instead of dying on `write pipe:w`. This matches the
     fall-through the template already documents ("No FD 4 … falls back to fire-and-forget").
- Guard rails — the synchronous, in-order apply is the whole point of this mechanism and it must not
  regress:
  - The order of `ExtraFiles` **is** the FD numbering contract: `RunApplyProfile(ac.config, filename,
    ac.config.IPCW, ac.ackR)` makes the request-pipe write end FD 3 and the ack-pipe read end FD 4 in the
    child. Swapping them, or dropping one, re-creates the pre-FD4 fire-and-forget ordering bug that
    `9cb69d83 sync apply TOML IPC with FD4 ack` fixed.
  - Do **not** renumber the child's handles to 5/6 to dodge the Go runtime's fd 3/4. The parent's fd 3/4
    collision is harmless; the child's 3/4 are chosen by `ExtraFiles` and are what both templates assume.
  `9cb69d83 sync apply TOML IPC with FD4 ack` fixed. `TestApplySessionHandshakeOnFD3AndFD4` pins it.
- Port note (Rust): Go passes `ExtraFiles` without close-on-exec; Rust's `std::process::Command` closes
  every inherited descriptor above 2 in the child. Measured: a pipe created in the parent at fds 3/4 and
  a child doing `printf 'ping\n' >&3` fails with `Bad file descriptor`. So the port must set the IPC
  descriptors non-CLOEXEC (or hand the child a socketpair fd explicitly) or the interception silently
  degrades and the parent's listener read blocks. A single `socketpair(AF_UNIX, SOCK_STREAM)` passed as
  one fd, with a per-run nonce token in the request, gives the same synchronous request/reply and removes
  both pipes and the fire-and-forget failure mode.
- If we skip it: the port must model four `File` handles inside a config struct — exactly the shape
  Rust's `Drop`/`Send` rules punish — and the trust hole stays open.
- Repro:

  ```sh
  # in the real binary: the parent's fd 3/4 are Go runtime fds, pipes sit at 5-8
  # (patch a print of /proc/self/fd at the top of modulesCmd.runE, then:)
  /tmp/hb_probe modules --json | grep PROBE

  # standalone --toml is broken either way:
  cd "$REPO/m1" && /tmp/hb apply --toml .            # Error: write pipe:w: invalid argument

  # the synchronous ordering inside an apply pass (m2's apply script checks m1's output):
  #   m1/_apply.sh: homebase apply --toml .      (m1/_apply.toml has [copy] "out1" = "src")
  #   m2/_apply.sh: [[ -f "$DOTFILES/m1/out1" ]] && echo PRESENT || echo ABSENT
  /tmp/hb apply | grep -E 'Applying|m2 sees'
  # ==== Applying script m1/_apply.sh...
  # Applying /tmp/e2e/m1/_apply.toml
  # ==== Applying script m2/_apply.sh...
  # m2 sees m1/out1 = PRESENT   (synchronous; ABSENT would mean the ordering bug is back)
  ```

- [x] done — `cmd/applysession.go` (`applySession`, `startSession`, `close`, `listenFD3`, `scriptEnv`)
  replaces the registration-time block; `Configuration` lost `IPCFD`/`IPCW`/`IPCAckW`/`CachedEnv`;
  `tomlIPC` applies the module directly when fd 3 is not a pipe (`fd3IsOurPipe`, via `unix.Fstat` — a
  plain "does fd 3 exist" check cannot work, the Go runtime owns fd 3, and probing it by close/replace
  kills the process). Verified with the real binary: full apply on a spaced path still reports
  `m2 sees m1/out1 = PRESENT`, standalone `apply --toml .` exits 0 and applies, and `homebase modules`
  leaves no fd in 3-9. `TestApplySessionHandshakeOnFD3AndFD4` now drives the real listener end to end.
  The inherited-fd trust hole is documented in `applysession.go` and left open on purpose; the nonce +
  socketpair design above is the Rust-side fix.

### 3b. `homebase init` cannot create a repo

`cmd/cmdInit.go` (its body), `cmd/cli.go`: `Run` → `config.New`, `pkg/config/homebaseTOML.go`:
`NewHomebaseTOML`, SPEC §5.1 vs §9.1

- What this is: `init` is specified (SPEC §9.1) to create `$REPO` when it does not exist. It can
  never reach its own body: `cmd.Run` loads the configuration before dispatching, and both
  §4 step 4 (the repo must exist) and §5.1 (`homebase.toml` missing is a fatal config error) fail
  first.
- Evidence, measured on the current build: `DOTFILES=/tmp/probe-init homebase init --shell zsh`
  exits 1 with `loading configuration: repo directory does not exist: DOTFILES=/tmp/probe-init (set
  DOTFILES to your dotfiles repo, ...)`. Before item 8 it failed with
  `open /tmp/probe-init/homebase.toml: no such file or directory` *after* the instance lock had
  created `/tmp/probe-init` — an empty repo holding only `.homebase.lock`. Same outcome for an
  existing repo with no `homebase.toml`. No flag or argument on `init` avoids it, so a new user
  following the README's first step gets an error, not a repo.
- Problem: two SPEC rules contradict each other, so this is a decision, not a patch. Either `init`
  runs against a bootstrap config (resolve `RepoDir` through `config.ResolveRepoEnv`, skip the
  existence check and the `homebase.toml` load), or §9.1 stops promising to create the repo and
  documents that the directory and a `homebase.toml` must exist first.
- Fix: pick one, then make `init` the only command on that path and say so in §5.1 and §9.1. The
  bootstrap shape is a `config.NewBootstrap()` that returns the §4 values without loading repo
  files; `init` needs nothing else (it reads no `homebase.toml`, no `shell.toml`, no profile).
- If we skip it: the port ships a dead command, and whoever implements `init` there hits the same
  contradiction and has to make this call without the Go code to point at.
- [ ] not done

---

## Should fix

### 4. One shell-matching rule lives in four places

`pkg/config/profile.go`: `Profile.UnmatchedShells`;
`internal/assets/_assets/shell_templates/zsh/load_profile.zsh.j2:59-60`,
`bash/load_profile.bash.j2:61-62`,
`zsh/apply_profile.sh.j2:115` and `127-128` (template lines, verified 2026-11-14)

- What this is: the inclusion test is spelled

  ```jinja
  {%- set shells = m.shells | default(["ALL"]) %}
  {%- if "ALL" in shells or "ALL" in meta.shells or shells | select("in", meta.shells) | list | length %}
  ```

  in three templates, and again as Go logic in `UnmatchedShells`.
- Problem: two comments in `cmd/cmdApply.go` claim "the filter is the template's and there is only one".
  There are four. Change what `ALL` means in one of them and the loader, the env file and the apply pass
  disagree — which is how a module ends up loaded but not applied.
- Correction to the framing above, checked after implementation was discussed: the decision *is* only in
  the templates. All four copies drive the same output decision and nothing in Go overrides them, so a
  drift cannot produce "loaded but not applied" — what drifts is the warning. `Profile.UnmatchedShells`
  is a report replica, not a decision replica, and its only consumer is the one-line `WARN` in
  `cmdApply.runE`; `modules --json` deliberately states the two lists without grading them. The
  `cmdApply.go` comment ("the filter is the template's and there is only one") is about the env rows
  travelling unfiltered, which is true as written, and is not a repo-wide claim about that predicate.
- Two real defects found while pinning this down:
  - `UnmatchedShells` counts an empty list as *every* shell (`matched := len(module.Shells) == 0`) while
    the templates count an empty list as *matches nothing*. Harmless only because discovery rejects
    `shells = []`; it is a latent disagreement about the same rule.
  - `default(["ALL"])` guards all four sites although `NormalizeShells` already guarantees a non-empty
    row list. The `default` is only needed for hand-written rows in tests.
- **Decision (agreed 2026-11-14, not yet implemented): keep the rule in the templates; shrink the
  predicate to a literal membership test by carrying the intersection as data.** The payload already
  ships both sides (`ModuleScript.Shells` per row, `TemplateParam.Shells` per generated script —
  `cmdApply.go:68` says "intersecting the two is what a template does"), so the intersection is implied
  data made explicit, not a decision moved into Go. No `serves_this_shell` boolean, no custom Jinja
  filter.
  - Add per-row `matched_shells`: the shell names this row claims among the shells this script serves.
  - Template tests become literal and self-documenting — the loader written for bash reads
    `{% if "bash" in m.matched_shells %}`, and the apply pass reads
    `if "ALL" in m.matched_shells` for a pass that stands for every shell.
  - `ALL` survives as data, not as an OR term: it appears in `matched_shells` only when the script itself
    stands for every shell (a named-module run, or a repo whose only shell list is `ALL`) *and* the row
    claims every shell, which is exactly when the pass applies a module for a shell the run did not
    enumerate. That case is reachable today (`applyGroup.Shells` is `SelectedShells()`, and
    `selectedNamedShells` falls back to the configured list), so the sentinel cannot be dropped — but it
    is emitted by one Go helper rather than re-derived by four Jinja spellings.
  - Delete `Profile.UnmatchedShells`; the warning reads rows whose `matched_shells` is empty, and keeps
    the module's own `shells` in the message (a reader wants "wants bash, this pass serves zsh", which an
    empty intersection alone cannot say).
  - Keep `shells` and `meta.shells` in the payload and add `matched_shells` alongside them, so the three
    template copies a live repo keeps at `packages/dotfiles/.homebase/{bash,zsh}/*.j2` keep rendering
    while they are updated one at a time. Drop `default(["ALL"])` from the shipped templates once they
    read the new field.
- If we skip it: the port must port jinja filters *and* the Go equivalent, and keep them in step by hand.
- [ ] done

### 5. Untyped `map[string]any` in `_apply.toml` is handled three different ways

`pkg/config/applyTOML.go`: the `Renders`/`Copies`/`Links` fields; `cmd/applyTOML.go`: `makePairs`;
`cmd/cmdTidy.go`: `tidyDestinations`

- What this is: `[render]`/`[copy]`/`[link]` values are `any`, and each consumer decides what a
  non-string means.
- Problem: reproduced. `[link] "out" = 42` makes `homebase apply` fail with
  `invalid src for out: expected string, got int`, while `homebase tidy m` prints
  `no _apply.toml targets found` and exits 0. The same file is an error to one command and invisible to
  the other. (The `isString` comment in tidy says "apply would panic on them" — it errors instead.)
- Fix: make the maps `map[string]string` and let the TOML decoder reject the type. Deletes the
  `raw.(string)` branches in both call sites and the `isString` plumbing in tidy. In serde this is a
  typed map plus `#[serde(deny_unknown_fields)]` — and the strict unknown-key handling already written
  in `config.NewApplyTOML` must survive the port.
- If we skip it: the port re-imports `serde_json::Value`-shaped looseness and the apply/tidy disagreement.
- [x] done — all five non-string shapes (int, float, bool, array, inline table) now fail the parse, and
  since discovery parses every module's `_apply.toml`, `apply`, `tidy` and `modules` all fail with one
  identical message and exit 1:
  `parsing …/m/_apply.toml: [link] "out" = 42 — every [render]/[copy]/[link] value must be a quoted path,
  not a number (line 2)`. `any` survives in that package only inside the diagnostic scan.
- Port note, learned the hard way: do **not** build that message from the decoder's own metadata. go-toml's
  `DecodeError.Key()` is empty for map-value type errors, its `Position()` blames the `[section]` header
  rather than the offending line for an array value, and its untyped mode refuses to decode an array or
  table into `any` — the values worth naming are exactly the ones it cannot hand back. So the shipped
  diagnostic is a textual scan that tracks which table each line sits under, run only after the strict
  decode already failed: it can mis-name a line, it can never accept a broken file. In serde: typed maps
  plus `#[serde(deny_unknown_fields)]`, and the error's own span where the format gives one — no re-parse
  into `serde_json::Value` to hunt for the culprit.

### 6. `tidy`'s git layer is ~180 lines of hand-rolled porcelain parsing with no direct test

`cmd/cmdTidy.go`: `gitDirtyPaths`, `gitTrackedPaths`, `gitIgnoredPaths`, `isIndexChange`,
`gitStateLabel`, `gitWord`

- What this is: parsing of `git status --porcelain -z --untracked-files=all`, `git ls-files -z` and
  `git check-ignore --stdin -z`.
- Problem: `grep '^func Test' cmd/cmdTidy_test.go` lists 8 tests, all end-to-end through `runTidy`;
  none of those six functions is named in any test file. The rename/copy field skip (the `i++` inside
  `gitDirtyPaths`' field loop), the `len(entry) < 4` guard and the `xy[0] != ' '` rule break silently on
  a git upgrade, and a wrong `tracked`/`inIndex` flag makes `--fix` run `git rm --cached` on files it
  should leave alone.
- Fix: cut the surface instead of testing all of it. One `git status --porcelain -z` pass plus one
  `git ls-files -z` answers "is this target known to git"; `check-ignore` and the XY label table exist
  only to print a prettier word. Dropping `gitStateLabel`/`gitWord`/`gitIgnoredPaths` removes ~90 lines.
  Otherwise: three unit tests on the parser that stays.
- If we skip it: the port re-writes a porcelain parser nobody can currently check.
- [ ] done

### 7. The eight `GetModule*Path`/`GetModule*Base` getters are one function eight times

`pkg/config/shellTOML.go`: `GetModuleApplyPath`/`Base`, `GetModuleConfigPath`/`Base`,
`GetModuleEnvPath`/`Base`, `GetModuleCompletionPath`/`Base`, `GetEnabledScriptPath`/`Base`, plus
`GetModuleApplyTOMLBase` and `Prefixed` (no callers)

- What this is: each role gets a two-line Path getter and a two-line Base getter, all calling
  `splitModuleSpec`.
- Problem: `roleBases` and the `Scripts.files`/`Scripts.set` switch pair in `pkg/config/profile.go`
  already treat roles as data; the getters are the only reason both the `Role` enum and the struct
  fields exist. Adding a role means six new methods plus two switch arms.
- Fix: one `specFor(role) -> (out, src)` on `ShellTOML`, and a fixed-size array (or map) on `Scripts`
  instead of the switch pair. Deletes 16 methods and both switches.
- If we skip it: the Rust port turns each getter into an enum match anyway; doing it in Go first keeps
  the existing tests as the safety net.
- [x] done — `ShellTOML.Spec(role) RoleSpec{Out, Src, Template, TOML}` answers a role in one call;
  `Roles()` is the discovery set (the scaffold-only `enabled_script` role is a `Role` but deliberately not
  in it). `Scripts` is `map[Role][]Script`, so `files()`/`set()` and `roleBases` are gone: 12 getters,
  `Prefixed` (no callers), `roleBases` and both switches deleted. A new role is one `Role` constant, one
  line in `Spec` and one in `Roles()`; nothing else.
- The regression test that made this worth doing: a dialect that declares **no** template for a role was
  already broken in the old code. An empty base name built the discovery glob
  `<moduleDir>/*<ext>`, which matches every file in the module and filed them under a role the dialect
  never writes. Reproduced, then fixed by skipping roles with no declared template (`profile.go`).
  `TestUndeclaredRoleMatchesNoFiles` pins it. A partial dialect is legal today — a repo may ship
  `apply`/`env` only — and no shipped dialect hits it, so this was latent, not user-visible.
- Verified behaviour-preserving, not just test-green: `apply` on a copy of the real 113-module dotfiles
  repo, old binary (built from pristine HEAD) versus new binary, separate copies, repo paths normalised —
  every file under `.generated/` byte-identical (loaders, apply profile, `env`, all `homebase_meta.json`)
  and the apply stdout byte-identical.
- Do **not** "simplify" further by driving `cmd modules` from `ShellTOML.Roles()`: `moduleRoles` in
  `cmd/cmdModules.go` is the JSON contract (always the four keys `apply`/`env`/`config`/`completion`, so a
  reader never confuses an empty role with a missing one). Keying it off a dialect would change the
  document for a partial dialect. It is a small duplicate on purpose.

### 8. Configuration state is split across four mechanisms, two of which mutate the process environment

`pkg/config/config.go`: `New` (the `env.Parse` block) and the tagged `Configuration` fields;
`internal/envvars/homebase.go`: `init()`; `main.go`: `getPidFilePath`;
`cmd/cli.go`: `PersistentPreRunE` in `cliCommand`

- What this is: `HOMEBASE_VAR`/`$DOTFILES` are read by `caarlos0/env` tags, again by a package `init()`
  that also calls `os.Setenv`, and a third time by hand in `main.go`.
- Problem: three readers with three different defaults (`envDefault:"DOTFILES"`, `"~/.dotfiles"`, and `""`
  in `main.go`). `Configuration.Init` also does `os.Setenv("HOME", cfg.HomeDir)` (verified at L357) and
  calls `os.Exit(1)` when the repo dir is missing (verified at L340), as do `SetSecretInteractive`
  (verified at L205 in `pkg/config/homebaseTOML.go`) and `changeRepoSecretInteractive` (verified at L244,
  where cancel-at-prompt exits 1 instead of returning). An exit inside a constructor skips deferred
  cleanup, including `t.TempDir()` teardown in tests.
- Fix: one `Config::from_env()` that reads each variable once and returns errors. Delete
  `internal/envvars` and pass `RepoDir` into `assets.ReadFile` (its only reason to exist).
- If we skip it: Rust has no package `init()` and no mid-function exit, so the port has to invent global
  mutable state to keep these paths working.
- [x] done

  **Done.** The mechanism count went from five to one. `config.ResolveRepoEnv` is now the only reader of
  `HOMEBASE_VAR` and of the variable it names, and `Configuration.Init` is the only writer: it publishes
  `HOME`, `HOMEBASE_VAR` and `<that variable> = <resolved absolute RepoDir>` into the process environment.
  Those writes are **kept deliberately** — the generated loader, every module's apply script and any
  configured template renderer are separate processes, and the environment is the only channel to them; the
  Rust port must reproduce them (SPEC §4 step 5 records this). `internal/envvars` is deleted;
  `assets.ReadFile` and `NewShellTOML` take the repo dir as a parameter, and a relative path with no repo dir
  is an error rather than a read of the working directory. `pkg/util`'s import-time `HOME` snapshot and its
  `panic` in `init()` are gone: `util.Home()` reads `$HOME` per call (falling back to the OS lookup), and
  `Untildify`/`Tildify` leave the path alone when there is no home instead of turning `~/x` into `/x`. The two
  `os.Exit(1)` calls inside `pkg/config`'s passphrase prompts return `ErrCancelled` / `ErrPassphraseNotSet`,
  so deferred cleanup runs. `applysession.go`'s `os.Exit(0)` on the interrupt path stays: SPEC §12 specifies
  drain-then-exit there.

  Measurements, real repo (`packages/dotfiles`), old build vs new:

  | probe | before | after |
  |---|---|---|
  | apply from `packages/dotfiles/bin` with `DOTFILES=..` | 3 renderer `NOT TRUSTED` template failures | 0 |
  | apply with absolute `DOTFILES` | exit 0, 0 errors, 8 generated files, digest `f354401160563abc` | identical digest, 0 errors |
  | `DOTFILES=/tmp/probe-missing` (typo) | `open /tmp/probe-missing/homebase.toml: no such file or directory`, **and `/tmp/probe-missing` created by the lock** | SPEC §4 step 4 error naming `DOTFILES`, nothing created |
  | `env -i DOTFILES=...` (no `HOME`) | `panic: could not get user home dir: $HOME is not defined` at package init, exit 2 | exit 1: `cannot determine your home directory: set HOME in the environment` |

  The lock no longer `MkdirAll`s its own directory, which is what created the repo directory out of a typo
  and hid the step-4 error; a missing repo now means "run unlocked" (SPEC §3.1) and the configuration reports
  it. Lock and configuration are pinned to the same answer by `TestLockAndConfigurationResolveTheSameRepo`,
  including for a relative `DOTFILES=.`.

  Tests added: `pkg/config/envcontract_test.go` (the publish contract children depend on, the alternate
  variable name, the missing-repo error, tag-default agreement), `internal/assets/embed_test.go` (relative
  resolves against the caller's repo, refused with no repo dir, embedded/absolute ignore it), `lock_env_test.go`
  (agreement, no directory created). `gofmt`/`go vet`/`staticcheck` clean, full suite green, `-race` clean.

  Left out of this item on purpose: `homebase init` cannot bootstrap (new item 3b — the fix is a SPEC
  decision, not a cleanup), and `Configuration.RepoDir` is still re-derived by `Init` rather than being a
  single immutable value (item 15 covers the struct's shape).

### 9. Registration-time work in commands other than apply

`cmd/cmdAddTo.go`: `cmdAddTo` (reads `GetModuleApplyTOMLBase()` before any flag is parsed);
`cmd/cmdCrypt.go`: `newCryptCmd` (builds examples from config); `cmd/cli.go`: `registerSubCommands`
(nine registrations)

- What this is: `registerFunc` runs real logic — reading the shell `shell.toml`, formatting help text —
  before any command runs.
- Problem: `homebase modules` therefore loads a shell `shell.toml` and builds pipes it never uses; a
  command that only needs `--shell zsh` pays for the dialect's whole template tree. Same root cause as
  finding 3.
- Fix: registration declares flags only; every read moves into the run body. Keep the `registerFunc`
  list itself — it maps cleanly onto clap subcommands.
- If we skip it: finding 3's fix is incomplete, and clap's derive wants struct-per-command anyway.
- [x] done — the one registration read that mattered was in `add-to`: it asked `cfg.ShellTOML`
  for the module's `_apply.toml` name while cobra had parsed **no flags at all**, so the name came from
  whatever dialect `homebase.toml` happens to name first. That is not only early, it is stale:
  `--shell` and `--templates-dir` are applied by `PersistentPreRunE`, after the tree exists. The apply
  role's **output name** is what the `_apply.toml` name is derived from, so the run's own scaffold
  disagreed with itself — `add-to` wrote the config file of one dialect next to the apply script of
  another. The shipped bash and zsh trees name the apply file the same, which is why this never surfaced
  in daily use; `TestAddToNamesFilesFromTheRunsDialect` builds a third dialect (`prefix = ""`,
  `apply = "apply.zsh=module/apply.zsh"`) so the disagreement is visible, and it failed exactly as
  predicted before the fix: module dir `[_apply.toml apply.zsh notes.txt]`, with the run told to
  "verify the module's `_apply.toml`" for a dialect that will never read that file.
- Read at run time now: `cmd/cmdAddTo.go` (`applyTOMLBase` moved into the run body; the `--scripts`
  scaffolding and the `enabled_script` name already read at run time). Checked the rest: every other
  `cfg.ShellTOML` use in `cmd/` sits inside a run body (`applyTOML`, `crypt`, `apply`, `add-to`).
- Left alone deliberately, because they are not extra work and not dialect-dependent: `cmdTemplatize`
  seeds its `--ext` default from `HomebaseTOML.TemplatizeExt`, and `crypt` interpolates
  `cfg.HomebaseVar` into its examples. Both read values already in memory (`config.New()` runs before
  the command tree is built), and a flag default that shows a configured value in `--help` has to be
  known at builder time — clap has the same constraint. A port should keep these two and move nothing
  else.
- Measured, so the cost half of this finding is closed: over the real ~1,000-module repo,
  `homebase modules` is 25 ms with the configured dialect and 25 ms with `--shell bash` (which loads a
  second `shell.toml`), and `--help` — registration plus `config.New()`, no command body — is 3 ms.
  The double load is not worth deferring; the *staleness* was the bug. Finding 3's pipes half was
  already fixed, and this closes the rest.

### 10. Dead code that a port would otherwise re-implement

`pkg/datastructs/queue.go` (whole file), `pkg/core/is.go` (`IsDevelopment`),
`pkg/util/formats.go` (`ToJSON`, used only by `cmdInfo`), `cmd/_cmdTemplate.go` (`newSomeCmd`),
`Configuration.RelHomebaseVar`, `ShellTOML.Prefixed`, `pkg/core/terminalHandler.go`

- What this is: `AtomicQueue` has no reference outside its own file (no `datastructs` import anywhere,
  `NewAtomicQueue` never called); `IsDevelopment`, `RelHomebaseVar` and `Prefixed` have no callers;
  `GenerateRandomReadableString`/`PromptCaptcha` exist only to gate one `crypt` overwrite prompt.
  `terminalHandler.go` (102 lines) is a custom slog handler used once by `InitSlog`, and its
  `sortAndMoveToEnd` has a `case "sql", "hquery"` branch (verified at L64) that belongs to a different
  tool.
- Problem: the existence predicates are written twice — `pkg/util/file.go` (`Exists`, `NotExists`,
  `ExistsFile`, `ExistsDir`, `IsDir`) and `pkg/util/link.go` (`isFileOrDir`, `isFile`, `isDirectory`).
- Fix: delete the four files and the two dead methods; drop `TerminalHandler` for `slog.TextHandler`
  (the port uses `tracing`'s formatter regardless); collapse the predicate helpers into one small module.
- If we skip it: ~300 lines of port surface that nothing calls.
- [x] done

**As fixed** (deleting a file is only safe once its reachability is proven, and two claims in this entry were
wrong):

- Deleted: `pkg/datastructs/queue.go` (the package itself is gone -- nothing imported `datastructs`),
  `pkg/core/terminalHandler.go`, `cmd/_cmdTemplate.go` (`newSomeCmd`), `Configuration.RelHomebaseVar`.
- **The audit claimed `ToJSON` was dead. It is not -- `cmdInfo` used it.** What it really was: a wrapper around
  `json.MarshalIndent` with an optional error-string argument no caller ever passed, and the call site
  (`homebase info`) marshaled the whole `Configuration`, which **leaks the repo secret** -- see Side finding
  **C**. The wrapper is gone (stdlib directly, and a marshal failure now returns an error instead of swallowing
  it), and the leak is closed.
- **Not dead, and the audit was wrong to list them:** `GenerateRandomReadableString` and `PromptCaptcha` are
  live -- `cmdCrypt.go:80` prompts before overwriting an existing encrypted file. Deleting them would have
  removed a user-facing confirmation step. Kept.
- TerminalHandler is replaced by `slog.TextHandler` with one `ReplaceAttr` for the time. The old handler was
  102 hand-written lines that (a) newline-indented `sql`/`hquery` keys, keys homebase never emits -- they came
  from a different tool, (b) embedded a JSON handler whose output it discarded, and (c) printed a broken
  timestamp, `[15:22 22.382]` from the format `[15:05 05.000]`. A line is now
  `time=15:22:05.123 level=ERROR msg="Unexpected error" error="unknown flag: --wat"`, pinned by
  `pkg/core/slog_test.go`. The Rust port uses `tracing`'s formatter, so neither implementation carries a bespoke
  one.
- The two predicate sets are collapsed to three: `Exists` / `ExistsFile` / `ExistsDir` in `pkg/util/file.go`.
  `IsDir` was an exact alias of `ExistsDir` (callers renamed), `NotExists` had one caller (inlined at its
  fallback site, where it is a `Stat`-vs-`Lstat` distinction), and link.go's three unexported helpers became the
  canonical ones. One honest semantic drift, recorded rather than hidden: link.go's `isFile` meant *regular
  file*, while `ExistsFile` means *not a directory*. The two uses are a backup-cleanup skip and a
  file-into-directory error; both would need a socket, fifo or device node inside the repo to differ, and
  nothing in the code or the dotfiles depends on it. `pkg/util/predicates_test.go` pins the truth table (file,
  dir, symlink-to-file, dangling link, missing) so a Rust port inherits the contract, not the accident.
- **Caught while pinning those predicates: SPEC 10.5 rule 3 was unreachable.** `isDestDotted` tested for a
  trailing `/.` *after* `filepath.Clean`, and Clean drops the `/.` from every path (`a/b/.` -> `a/b`), so the
  branch could never fire and a dotted dest fell through to "dest must be a file and not a directory" -- the
  opposite of the documented "put the file in that dir under its own name". The suffix is now tested before
  Clean. A bare `.` dest is deliberately still rule 5 (pair as-is): live entries such as
  `packages/dotfiles/mango/_apply.toml` write `"~/.config/mango" = "."` and rely on it. `pkg/util/link_test.go`
  now covers every branch of `NormalizeSrcAndDest`, which previously had no test at all -- the reason the
  predicate merge would otherwise have been unverifiable. The rule-4 error string also said `use '.' for src
  basename`, naming the one form that never worked (a bare `.` is rule 5); it now reads
  `append '/.' to dest to use the src basename`, and SPEC 10.5 was updated to quote the new text. Nothing in the
  dotfiles greps for the old message.
- Also recorded, not fixed: `NormalizeSrcAndDest` judges dest existence against the **process** working
  directory while resolving relative paths against its `wd` argument. Callers pass absolute repo paths, so it is
  latent today; the function now says so, and a port must not assume `wd` is the reference for `ExistsDir`.
- Evidence: 205 tests pass with `-race`; `go vet`, `staticcheck`, `gofmt` clean; `homebase apply` on two freshly
  seeded copies of the real repo produced byte-identical `.generated/` trees from the new binary and the
  installed release binary. (An earlier comparison for this entry was vacuous: `apply --force` is not a flag, so
  both runs died on the unknown flag without applying anything.)

### 11. One `homebase apply` rebuilds the module profile up to eight times

`cmd/cmdApply.go`: six `SelectShell` call sites in the apply path — L202 (`runE`), L259 (the group
execute loop), L367 (`applyGroups` loop), L386 (`applyGroups` restore), L494 (`buildShellLoaders` loop),
L507 (`buildShellLoaders` restore) — verified 2026-11-14. `buildShellLoaders` calls it once per selected
shell, and `applyGroups` once per selected shell, so the count grows with the shells list.

- What this is: `SelectShell` sets `cfg.Profile = nil` and re-runs `NewProfile`, which re-globs every
  module, re-parses every `_apply.toml` and re-runs every `enabled_script`.
- Problem: measured. One module, `shells = ["zsh","bash"]`, both `apply.toml` and `_apply.toml` present:
  one `homebase apply` ran that module's `enabled_script` **8 times**; `homebase modules` ran it once.
  The same churn is why `--ignore` is re-applied three times (`DisableModules` at L229, L498, L510) and
  why `knownShells()` walks two directories on every `DialectShell()`/`SelectedShells()` call.
- Fix: cache profiles per selected shell (`map[string]*Profile` on `Configuration`), compute
  `knownShells` once. Then delete the repeated `DisableModules` calls and the re-selection dance.
- If we skip it: apply stays O(shells × passes) slow, and the port keeps a design where "select a shell"
  means "re-scan the repo and fork again".
- Repro: an `enabled_script` that appends to a file, then count after one apply:

  ```sh
  printf 'enabled_script = "_enabled.sh"\n' | tee "$REPO/m/_apply.toml" "$REPO/m/apply.toml"
  printf '#!/bin/sh\necho run >> /tmp/hb-enabled-count\nexit 0\n' > "$REPO/m/_enabled.sh"
  chmod +x "$REPO/m/_enabled.sh"; touch "$REPO/m/_env.sh"
  /tmp/hb apply >/dev/null 2>&1; wc -l < /tmp/hb-enabled-count   # 8
  ```

- [x] done

**As fixed** (the repro measured exactly: 8 forks of one module's `enabled_script` in a single
`homebase apply`, and 8 again in a 1,000-module repo):

- `Configuration` now caches discovery per **shell template directory** (`profiles map[string]*Profile`,
  keyed by `ShellTOML.Dir()`, the thing discovery actually reads through — so `--templates-dir` pointing
  somewhere else discovers again instead of replaying an old scan). `SelectShell` keeps its meaning: load
  that shell's `shell.toml`, then take its profile, which is now built at most once per directory.
  One `apply` over `shells = [zsh, bash]`: 8 profile builds -> 2, and the enable check forks 2 times
  instead of 8. A port gets the contract in SPEC 11 step 3: one profile per dialect, so an `enabled_script`
  must answer a question rather than publish state another module reads later.
- `knownShells()` was walked on every `SelectedShells()`/`DialectShell()` call (each walk reads the
  embedded tree plus the repo container). Cached, invalidated by `SetTemplatesDir`; callers get a copy so
  nobody sorts the cached slice out from under the next caller. Safe because no homebase command writes
  into the templates container mid-run (verified by grep: the only writer of that path is the
  `--templates-dir` flag handler in `cmd/cli.go`).
- The three `Profile.DisableModules(--ignore ...)` calls (one up front, one per loader shell, one on the
  way back) collapse to one `Configuration.SetIgnoredModules(...)` in `runE`. The list belongs to the run,
  so `LoadProfile` applies it to every profile it builds — which is what makes the two extra calls
  unnecessary rather than merely deleted, and what a port must copy: an override stored on the profile
  object is lost the moment the profile is rebuilt.
- `--ignore` ordering is unchanged on purpose: the list is stated after the two shell warnings, exactly
  where the old first call was, so `UnmatchedShells` still reports an ignored-and-unmatched module.
- Measured effect, same tree with the cache switched off versus on (`/tmp/hb_nocache` vs `/tmp/hb_cached`,
  both from this working tree), on a seeded copy of the real 1,000-module repo — a method that broke this
  machine's managed links and is now banned (Side finding F); the numbers themselves hold: median apply wall time
  0.41s -> 0.31s (about 24%), enable-check forks 8 -> 2, `homebase modules` output byte-identical
  (55,396 bytes each) and the eight generated files under `.generated/` byte-identical.
- Honest caveat about the measurement, since it burned a cycle: the first comparison of apply stdout
  showed a 57-line difference that was **not** caused by this change. The pre-change binary emitted
  6 renderer errors (`x_parse: path ... is NOT TRUSTED`) in 3 of its 8 runs of the same seeded repo;
  the cached binary emitted none in 7 runs, and every clean run of both produced byte-identical stdout.
  The failures all landed on a batch's first run, and the file named (`colortheme/combined.json`) is
  rewritten by that module's own `_apply-20.sh` during the pass. So the plausible reading is the
  repo's own apply-script/renderer interaction plus system warm-up, with the pre-change build's extra
  forking making the window easier to hit. **Not proven**, and not caused by the cache; recorded as
  Side finding E because it is a flake in the current code that a port would inherit unknowingly.
- Tests: `cmd/cmdApply_discovery_test.go` pins the fork count (1 for `homebase modules`, 2 for one apply
  over two dialects — 8 before) and profile identity (two dialects get distinct objects; re-selecting a
  directory reuses the cached one; a new template dir rebuilds and sees a new module).
  `TestIgnoreFlagCarriesToEveryLoader` was re-pointed at `SetIgnoredModules`, because that is now what the
  apply run does with the flag.

### 12. Four dependencies exist for one or two calls each

`go.mod`; `samber/lo` → one call, `lo.Contains` inside `Profile.RoleScripts` (verified at L434 of
`pkg/config/profile.go`); `alessio/shellescape` → one call in `RunShellStringInteractive`;
`mgutz/str` → only `str.Clean` on passphrases; `mattn/go-zglob` → two calls, in `resolveRoleScripts`
and `writeModuleScript`, with patterns that contain no `**`

- Fix: `slices.Contains` (`slices` is already imported in `profile.go`) — drop `samber/lo`;
  `filepath.Glob` or a 10-line `ReadDir` + prefix/suffix match — drop `go-zglob`; a whitespace filter —
  drop `mgutz/str`; and per finding 2, drop `shellescape` plus one `shlex` use.
- Result: nine direct deps to five. The five that stay all have solid Rust counterparts:
  `filippo.io/age` → `age`, `go-toml/v2` → `serde` + `toml`, `cobra` → `clap`,
  `golang.org/x/term` → `rpassword`, `golang.org/x/sys` (via age/term) → `rustix`/`libc`.
  `caarlos0/env` (reflection-based) becomes a hand-written `from_env()` in Rust either way.
- If we skip it: every dropped Go dep is one you do *not* have to find a crate for.
- [x] done

**As fixed** -- and the entry's arithmetic was wrong in both directions (more deps than counted, and one of the
"droppable" ones is load-bearing):

- `samber/lo`: one call (`lo.Contains` in `Profile.RoleScripts`) → `slices.Contains`. Zero other uses; the import
  was still there in `profile.go` after the earlier refactors, which is why "one call" was true but easy to miss.
- `mattn/go-zglob`: two calls, as the entry said (`resolveRoleScripts`, `writeModuleScript`). Both patterns are
  `<dir>/<base>*<ext>` -- one wildcard, inside one segment, so zglob compiles it to `[^/]*`, which is what
  `filepath.Glob` does. Swapped to `filepath.Glob`. Measured, not assumed: over the real repo, 37,075 such
  patterns across 1,483 directories produced **identical match sets** from both globbers.
  One real difference, and it is a fix: zglob returns matches in **readdir order** (measured: `_applym.sh,
  _applya.sh, _applyzz.sh` for files created in yet another order), `filepath.Glob` sorts. `resolveRoleScripts`
  sorts by `[priority]` and breaks ties on the path (`sortBySlot`), so module **load order is unchanged**; the
  only thing glob order reached is which existing file the `SKIP: ... script exists` line names, which used to
  depend on the directory. Pinned by `cmdAddToScriptsSkipsExistingSibling` (note: that test also passed before
  the swap, because that temp dir's readdir order happened to be sorted -- the ordering claim rests on the
  measurement above, not on that test).
- `mgutz/str`: one call, `str.Clean` on every passphrase entry (four sites: set, change, unlock, confirm).
  Replaced by five lines in `pkg/config/passphrase.go` with the dependency's two regexes copied verbatim:
  collapse `[ \t\n\f\r U+00A0]+` to one space, then trim `^[ \t\n\f\r ]+` from both ends. Two traps worth
  knowing: Go regexp has **no `\u` escape** (`\s\u00a0` fails to compile; `\x{00a0}` is the RE2 spelling), and
  Go's `\s` is ASCII-only, so **U+000B (vertical tab) is not whitespace** here and survives inside a passphrase.
  A port reaching for Rust's `char::is_whitespace` would also strip U+000B, U+0085, U+2028 and U+3000, and would
  silently make existing passphrases fail to decrypt. `passphrase_test.go` pins the table (measured off
  `str.Clean` first), and a differential run compared the replacement against `str.Clean` on 300,000 random
  strings over a whitespace/control/unicode/punctuation alphabet plus 8 targeted edges: zero differences.
- `google/shlex`: **kept.** The entry counted it as droppable "per finding 2"; what finding 2 removed was the
  shelling-out path (`alessio/shellescape`, already gone from `go.mod`) and one of shlex's uses. Two remain and
  both do real quoting work: the `template_renderers` command in `homebase.toml`, and `SplitFormatArg` for
  `exec_file_format`/`apply_file_format`. SPEC 18 already maps it to the `shlex` crate. `TestRenderCommandQuotedPaths`
  pins why it is not decoration: paths with spaces survive as one argument only because the command template
  quotes the placeholders (substitution happens before the split) -- README now says so.
- Direct deps: **10 → 7** (age, env, go-toml/v2, shlex, cobra, x/sys, x/term), not "nine to five". `x/text` also
  left the indirect set.

### 12b. Go 1.27

`go.mod` went from `go 1.23.5` + `toolchain go1.24.1` to `go 1.27` (toolchain line dropped: a lower toolchain
than the go directive is noise). Everything compiled and every test passed before a line of code changed. What
the bump was worth, decided from the toolchain's own API lists (`$GOROOT/api/go1.2[4-7].txt`: 223, 111, 180 and
317 added std symbols since 1.23), not from memory:

- **Adopted.**
  - `errors.AsType[T]` (1.26) at both `errors.As` sites -- `pkg/config/applyTOML.go` (go-toml strict keys) and
    `pkg/config/profile.go` (`exec.ExitError`). Each loses its pre-declared `var x *T` line.
  - `testing.T.Chdir` (1.24) in `pkg/util/link_test.go`, replacing a hand-rolled `os.Getwd`/`os.Chdir`/
    `t.Cleanup` dance that existed only because the module was on 1.23.
- **Evaluated, rejected, with the reason** (so nobody re-does the survey):
  - `strings.Lines` / `SplitSeq` / `FieldsSeq` (1.24): `Lines` keeps the terminator and drops the trailing empty
    element, while the existing code (`cmdCrypt.go` gitignore scanning, `cmdTidy.go`, ~6 test helpers) splits on
    `"\n"` and compares bare lines. Converting would change semantics for no real gain.
  - `sync.WaitGroup.Go` (1.25): no `WaitGroup` in the program -- the apply IPC listener is a channel plus a
    `time.After` drain, so there is no `Add/go/Done` triple to collapse.
  - `os.Root` (1.24/1.25): a traversal-safe root directory. homebase deliberately walks the user's whole repo and
    creates symlinks out of it, so a sandboxed handle is the wrong tool.
  - `log/slog.DiscardHandler` (1.24) and `testing.T.Attr`/`ArtifactDir` (1.25/1.26): no call site; the log
    handler from finding 10 is already a `TextHandler` writing to an injected writer.
  - `testing/synctest` (1.25): tempting for the listener's 60-second drain timeout, which a bubble could make
    instant. Not taken: the bubble's virtual clock only advances when every goroutine in it blocks, and the
    drain sits around real `exec` children. Worth revisiting if a port wants deterministic timeout tests.
  - `encoding/json/v2` + `jsontext` (the 113-symbol block): homebase's JSON surface is `homebase modules` output
    and the render meta file. v2 would change formatting/number edge cases for a CLI nobody parses strictly.
  - `bytes.CutLast` (1.27): no `strings.CutLast` exists, and the one spot that strips an extension reads better
    as `strings.TrimSuffix(script, filepath.Ext(script))`.
  - `crypto/mldsa`, `mlkem`, `sha3`, `uuid`, `os.Root` churn: no fit.
- **Behaviour to know about when reading test failures on a bumped directive:** the go directive also selects
  GODEBUG defaults for the module, so runtime behaviour of stdlib (net/http, TLS, timing) shifts with it. This
  CLI has no HTTP/TLS surface, so it did not matter here -- but the port inherits the same question when it
  decides how much of `tracing`/`reqwest` behaviour to pin.
- Evidence: `go build`, `go vet`, `staticcheck`, `gofmt` clean; full suite green, plus `-race` across all
  packages; and against the installed release binary on the same seeded repo dir, `homebase modules` output is
  byte-identical (55,735 bytes each) and the generated `.generated/` trees are identical.

---

## Nice to have

### 13. `TemplateParam.ModuleGroups` shape forces four near-identical row builders

`cmd/cmdApply.go`: `TemplateParam`, `ModuleGroup`, `ModuleScript`; the builders inside
`buildModulesApplyer` (apply rows and env rows) and `buildShellLoader` (three roles)

- Fix: one `rowsFor(role, only, explicit) -> []*ModuleScript`; `ModuleGroups` becomes a map or three
  named fields. Deletes ~40 lines and the parallel `descriptions[]`/`scriptRoles[]` arrays in
  `buildShellLoader`.
- Meta-contract change: needs the same template commit as finding 4.
- [ ] done

### 14. Nits worth folding into the port rather than debating now

- `cmd/util.go`: `stripRendererExt` ranges over a map, so the trim order varies per run.
- `cmd/cmdCrypt.go`: `newModuleFileInfo` splits the same relative path twice, and its
  `HasPrefix(rel, ".")` check is a shallow escape test.
- `cmd/cmdApply.go`: `buildShellLoaders` re-applies `--ignore` (verified at L510) after its own loop has
  already restored the dialect and applied the same override.
- `cmd/cmdModules.go`: `moduleRows` scans all role rows once per module per role, so `homebase modules`
  is O(modules × rows × 4) where a grouped map (`group_by`) would do.
- `pkg/config/shellTOML.go`: `panic("load_profile template not found")` (verified at L75) where an error
  return belongs — Rust has no panic-recovery to lean on.
- `cmd/cli.go`: `PersistentPreRunE` assigns `cfg.RunShell = shellFlag` before `LoadShell` can fail, so a
  failed selection leaves the config half-changed.
- `stacklit.html` (189 KB) and `stacklit.json` are tracked in git and referenced by nothing except
  `DEPENDENCIES.md` — a candidate to leave out of the port repo.
- `cmd/cmdTidy_test.go` defines its own `runGit` next to the production `runGit` in `cmd/cmdTidy.go`
  (same package) — rename one to avoid confusion during the port.
- [ ] done

### 15. Config struct tags: the only written key list, and four stale rows in SPEC

- [x] done — two halves, both found while this was being worked and both worth keeping in the port.

- **The `comment:"..."` struct tags are gone (all 18).** Nothing in the tree read them — no
  `Tag.Get`, no `reflect` over config structs anywhere in `cmd/`, `pkg/` or `internal/` — and every one
  of them restated the Go doc comment sitting directly above the field, usually with less detail. Two
  fields had no doc comment at all, so the tag was their only written meaning and its text moved into a
  comment: `ApplyTOML.Version` (the key records the apply order render -> copy -> link) and
  `ApplyTOML.ExplicitApply`. The `Comment []string` fields this finding used to name were already
  deleted with finding 10. `default:` tags stay: SPEC §5.3 documents them as inert, and they are the one
  place the intended default sits beside the field.

- **`pkg/config/tomlkeys_test.go` is now the executable contract for key names.** `homebase.toml` and
  `shell.toml` are decoded by go-toml straight into these structs, and `apply.toml` decodes strictly into
  them (`dec.DisallowUnknownFields()`), so the `toml:` tags *are* the parser; nothing else writes the key
  names down. The test reflects the tags and cross-checks them against SPEC's tables, and refuses two
  things: a `comment:` tag returning, and an exported field with no `toml:` tag (which would quietly
  become an accepted key named after the Go field). It failed on its first run, which is the point:

  - SPEC §5.1 never listed `generated_dir` or `template_renderers`, both accepted and read by code.
  - SPEC §5.2 documented `extname` as a `shell.toml` key. It stopped being a key when the extension
    became derived from the dialect; nothing sets it in the reference or the real repo.
  - SPEC §5.2 omitted `apply_file_format`, which is the format the apply side actually runs module
    scripts with (the apply pass, `apply --toml`, the enable check), default `/usr/bin/env bash %s`
    applied in code.
  - SPEC §5.1 gave `templatize_ext`'s default as `.tmpl`; `config.DefaultTemplatizeExt` is `.j2`.

  A Rust port reading SPEC would have implemented two keys that do not exist and missed three that do, so
  this test is the thing to port alongside the structs.

- **Unknown keys in `homebase.toml` / `shell.toml`: warn, do not fail** (your call, implemented).
  `apply.toml` stays strict (`dec.DisallowUnknownFields()`), because a module's file is hand-written next to
  the module and an error there is cheap. The two repo-level files keep loading with extra keys, but now
  name every key they drop (stderr, so `modules --json | jq` is unaffected):

  ```
  WARN: .../homebase.toml: file_prefix (line 6) is not a homebase setting, ignoring it
  WARN: .../homebase.toml: scheme_templates_dir (line 9) is not a homebase setting, ignoring it
  WARN: .../homebase.toml: [profiles] (line 33) is not a homebase setting, ignoring it
  WARN: .../homebase.toml: [dependencies] (line 37) is not a homebase setting, ignoring it
  ```

  Those four are what this surfaced on the real repo — two keys and two tables (`[profiles]` 2 entries,
  `[dependencies]` 4) that nothing in Go, in the repo's own scripts, or in the shipped templates reads.
  They are not dead *weight*, but they are a trap: a run looks configurable through them, and the same
  silence would hide a typo in a live key. `[template_renderers]` deliberately does **not** warn, because a
  map-valued setting's keys are data — that asymmetry is the whole design of the scan.

- **How the check works, since the port has to reproduce it.** go-toml v2 has no undecoded-keys API (v1 did),
  so `pkg/config/unknownkeys.go` derives the accepted shape from the structs by reflection (`shapeOf`:
  top-level keys, plus per table either its sub-key set or nil for a map) and scans the document text for
  assignments and table headers the shape has no home for. Line numbers come from the scan, not the decoder.
  It is textual on purpose, for the reason `badPathValueMessage` gives — the decoder already accepted the
  file and said nothing, so the document is the only evidence — and it reads one entry per line, which means
  a key inside a multi-line array or inline table goes unexamined. That is the accepted trade: the question
  is whether a *setting name* is stale, not whether the file is valid TOML.
  Tests: `TestUnknownKeysAreNamedButStillAccepted` (load succeeds, three stale names printed, no
  false positive on a map's keys or on live keys) and `TestUnknownShellTOMLKeysAreNamed` (the old
  `module_templates.ignore` is named, `apply`/`config`/`prefix` are not).

---

## Port map (what each Go package becomes)

| Go | ~lines | Rust target | note |
| --- | --- | --- | --- |
| `pkg/config` | 1,388 + 1,161 test | `homebase::config` | serde structs; the strict unknown-key rejection in `NewApplyTOML` must survive |
| `cmd` | 2,338 + 2,542 test | `homebase::cli` | clap derive; keep the `registerFunc` list idea, not cobra |
| `pkg/util` | ~440 | `std::fs` + `fs_extra`/`walkdir` | copy/link/backup tree; collapse the duplicate predicates first |
| `pkg/cypher` | 52 | `age` crate | one-for-one |
| `pkg/envmap` | 34 | `std::env::vars` | trivial |
| `pkg/status` | 28 | `tracing`, or keep as-is | decide whether it merges with slog (below) |
| `pkg/core` | 122 | `tracing` formatter | `terminalHandler.go` is a hand-rolled slog handler |
| `internal/assets` | 37 + `_assets` | `include_dir!` / `rust-embed` | the `@`-prefix convention for embedded paths is worth keeping |
| `_assets/shell_templates` | 517 | stay jinja; no template engine inside homebase | the renderer is `walrus` (`packages/walrus`), already Rust — see *Renderer: walrus* below |

## Renderer: walrus — already Rust

The external renderer homebase spawns is `walrus`, the sibling package `packages/walrus`, written in Rust
(edition 2024, minijinja 2.14, clap 4.5, anyhow). The skeleton repo
(`internal/assets/_assets/skeletons/bash/homebase.toml`) and the live dotfiles repo
(`packages/dotfiles/homebase.toml`) configure the same command:

```toml
[template_renderers]
".j2" = "walrus render --trust-path $HB_REPO_DIR {{TARGET}}={{SOURCE}}"
```

Nothing in the non-test Go tree hardcodes walrus — it is one value in a config map — so the port keeps the
same shape and needs **no template engine of its own**: rendering stays an external process. The
`minijinja` in the port map above is walrus's engine, not a homebase dependency.

The contract the port must reproduce, all of it in `cmd/util.go` `renderExternal`:

- A template extension with no configured renderer is an error (`no renderer configured for template %s`).
- The command template is split with shlex **first**, then `{{SOURCE}}`/`{{TARGET}}` are substituted into
  single argv words — substituting before splitting turns a path with a space into two arguments (finding 2
  removed the same shape elsewhere). The result is read back from the temp file `{{TARGET}}` homebase
  creates; stdin/stdout/stderr are inherited and the command runs in the template's directory.
- `HB_GENERATED_DIR` (the render's generated dir, absolute) and `HB_REPO_DIR` (the resolved repo dir,
  absolute) are appended to the environment. The shipped templates depend on both: `--trust-path
  $HB_REPO_DIR` is what makes `x_parse` legal, and templates load render data with
  `{% set meta = "$HB_GENERATED_DIR/homebase_meta.json" | x_parse %}`.
- `homebase_meta.json` is written to `<genDir>` before spawning when the render carries data; renders
  without data (module `_apply.toml` tasks) read the meta a running apply already wrote and never
  overwrite it. Its key set is part of the generated-file contract (*Port map*).
- Embedded `@...` templates are materialized into a temp dir first — a renderer cannot read `embed.FS`,
  and the port's `include_dir!`/`rust-embed` assets have the same problem.
- `stripRendererExt` drops a configured renderer extension from generated script names (finding 14's
  map-iteration-order nit applies here).

What lives outside this tree: the custom filters (`o_*`, `s_*`, `x_parse`) and the `x_parse` path
allowlist are walrus's, not homebase's (side finding A), so a porter cannot read their contracts from this
repo. The `NOT TRUSTED` render flake (side finding E) is a renderer-side error label.

Test state: `cmd/templates_shells_test.go`, `templates_bash_test.go` and
`templates_loader_timings_test.go` already drive the real installed `walrus` binary, but **skip when it is
not on PATH** (`exec.LookPath`). The one end-to-end apply-profile run with walrus is recorded in *Not
checked*. Before the port, that skip should become a hard CI requirement — contract drift between the two
binaries (env vars, meta file, FD handshake) is the risk those tests exist to catch.

Things to carry over deliberately:

- The long "why" comments in `pkg/config` and `cmd` are the closest thing this repo has to a spec.
  Port them into the Rust source verbatim.
- Two error printers overlap: `status.Error`/`status.Warn` (`pkg/status/funcs.go`) plus slog in
  `cmd/cli.go`. One error currently reaches the terminal twice — `ERR <msg>` and
  `ERROR Unexpected error error=<msg>`. Pick one logger in the port.
- There is no import cycle: `pkg/config` does not import `cmd`. The architecture graph's
  `config → cmd: 9` boundary is a false positive (the local `os/exec` variable named `cmd` in
  `runCommand`, `pkg/config/profile.go`). Module boundaries in Rust follow the real edges:
  `cmd → config → util`, `cmd → util/assets/status`.
- Generated-file contract worth pinning before the port: `homebase_meta.json` keys, the `generated_dir`
  layout (`<generated_dir>/<shell>/` for loaders, flat for the apply pass), the `_`-prefixed role file
  names coming from `shell.toml`, and the FD numbering the templates depend on (FD 3 = apply request,
  FD 4 = ack — see finding 3's guard rails).

## Suggested order

1. Findings 1, 2, 3 — done (see Status). — correctness and safety; 3 is also the structural change that makes Rust's
   ownership model workable here.
2. Findings 5 and 7 are done. 4 and 11 remain — the duplication and the per-shell re-scan a port would
   otherwise copy faithfully; 11 rides along with 3's `applySession` refactor.
3. Findings 6, 8, 9, 10, 11 — shrink the surface before translating it.
4. Findings 13, 14 — while the code is being moved anyway.

Lean: `-700` lines, `-4` dependencies possible.

## Preparation before the rewrite

Consolidated "what is still missing before the Go tree can be rewritten", in dependency order. The
findings carry most of it; this is what remains, with the renderer items added 2026-12-15.

1. **Finish the open findings.** 3b (`init` bootstrap — a SPEC §5.1/§9.1 decision, not cleanup), 4
   (`matched_shells` as data, agreed 2026-11-14, not implemented), 6 (tidy's porcelain parsing), 13
   (`rowsFor`), 14 (nits — `stripRendererExt`'s trim order is the one that becomes real output
   nondeterminism once more than one renderer extension is configured). A port translating a tree with
   open findings copies them faithfully.
2. **Make the real-walrus tests mandatory.** They exist and skip when walrus is off PATH (*Renderer:
   walrus*); in CI, require walrus instead of skipping, so a contract change in either binary fails the
   build.
3. **Pin the generated-file and environment contracts.** `homebase_meta.json` keys, the `generated_dir`
   layout, the FD 3/FD 4 numbering (finding 3's guard rails), and the env publication the generated
   scripts depend on (`HOME`, `HOMEBASE_VAR`, `DOTFILES=<RepoDir>` — finding 8, SPEC §4 step 5). These are
   the interfaces between homebase and every process it spawns; both binaries must agree on them.
4. **Design hermetic apply tests into the port from the start.** A destination-prefix override
   (`--root` / `$HB_DEST_PREFIX`) applied to absolute link/copy targets — side finding F shows copying a
   real repo is not a sandbox. This is the one feature worth adding to the Rust design rather than
   porting around.
5. **Rebuild the apply IPC as a socketpair plus a per-run nonce** (finding 3's port note). Rust's
   `Command` closes inherited descriptors above 2, so the FD hand-off needs explicit non-CLOEXEC
   descriptors anyway; the nonce also closes the inherited-fd trust hole left open in Go on purpose.
6. **Port the pinned edge cases verbatim.** Passphrase whitespace trimming where U+000B survives
   (finding 12 — Rust's `char::is_whitespace` would silently break existing passphrases), the
   unknown-key warning scan for repo-level TOML (finding 15), the strict `_apply.toml` diagnostics
   (finding 5), the predicate truth table (finding 10). Each has a test that fails on the wrong
   implementation; keep those tests as the port's acceptance criteria.
7. **Pick one logger and one error printer** (*Port map* note: today an error reaches the terminal
   twice). `tracing` in Rust.
8. **Dependency map is done** (finding 12): age, serde + toml, clap, rpassword, rustix/libc, shlex
   crate. walrus stays external — the only open decision is whether the port pins a walrus version or
   keeps trusting `$PATH`; the config-driven contract above works either way.

## Side findings, from implementing 1-3, 5 and 7

- **`A.` reproduced: the generated `DOTFILES` fallback concatenates `$HOME` with an absolute path.** Both
  shipped templates (`internal/assets/_assets/shell_templates/*/{load_profile,apply_profile}.*.j2`) and the
  live copies under `packages/dotfiles/.homebase/*/` write
  `export {{ var }}="${ {{- var }}:-$HOME/{{ meta.repo_dir | o_relhome }}}"`, and the rendered line is
  `export DOTFILES="${DOTFILES:-$HOME//home/ccc/lab/homebase-repo/packages/dotfiles}"` — seen verbatim in
  `apply_profile_linux.sh`, from the old binary and the new one alike, so nothing here caused it. The
  fallback is dead in practice (`DOTFILES` is exported by the shell long before homebase runs), which is why
  it has never bitten. Either `o_relhome` does not shorten the way the template assumes, or the template must
  drop the `$HOME/` prefix when the value is absolute. Worth porting attention: `o_relhome` has no Go side in
  this repo at all — the `o_*`/`s_*`/`x_parse` filters belong to the external renderer — so a Rust port
  cannot read their contracts from this tree. Pin the expected rendered line with a test before porting.
- **`B.` not reproduced, recorded as a caveat about measuring:** while diffing old-binary against
  new-binary output on a copy of the real repo, one run produced a single extra module row in the generated
  loader. It did not survive control: four orderings of the same two binaries over the same seeded copies,
  and two clean single-pass runs, all agree with each other and with the pre-change binary. The comparison
  harness (reusing a repo dir that still holds the previous run's `.generated/`) is the likeliest cause, so
  the lesson is about measuring apply, not about discovery: compare two binaries in separate, freshly copied
  repo dirs, and normalise absolute paths before diffing. If it ever does reproduce, the first thing to test
  is whether discovery can read inside the generated dir.
  **Amendment, and it matters:** the "freshly copied repo dir" half of that advice is unsafe. Copying the real
  repo is fine for the *repo*; it is not a sandbox, because `apply` writes to absolute paths outside the repo by
  design. See Side finding **F** for what that cost.
- **`C.` `homebase info` printed the repo secret, and this audit's dead-code entry hid that it was in use.**
  Its output carried `"Secret": "YWdlLWVuY3J5cHRpb24ub3JnL3Yx..."` -- the age-encrypted form of the passphrase
  `cypher.EncryptByPassphrase` uses to encrypt module files (`cmdCrypt.go:99`) -- printed alongside config values
  that point at the repo holding the `*.crypt` files that secret protects. Ciphertext-of-the-key next to the
  ciphertexts it unlocks is an offline-cracking target for a weak passphrase, and an `info` dump is exactly what
  people paste into bug reports. Verified against the installed release binary; the live value came from
  `packages/dotfiles/homebase.toml`. Cause: `HomebaseTOML` guards those fields with `toml:"-"`, which
  `encoding/json` ignores. Fixed at the type: `Secret` and `plainRepoSecret` now carry `json:"-"`, and
  `Configuration.Redacted()` returns a copy with both zeroed for printing (it can reach the unexported decrypted
  cache, which is why the masking lives in the model package). `cmd/cmdInfo_test.go` and
  `pkg/config/redacted_test.go` pin both forms, and a fresh `info` dump is byte-identical to the release one
  except for the secret line. No dotfile consumes `homebase info`, so dropping the field breaks no consumer.
  **For the port:** every serialized config type needs its own explicit exclusion -- a toml skip does not carry
  over to JSON, and dumping a whole config type should be treated as a bug by default.
- **`D.` a process hazard, for anyone verifying these entries with git:** an early attempt at an old-vs-new
  binary comparison ran `git stash && go build && git stash pop` as one chain. Building the stashed
  (pre-refactor) tree failed, the chain stopped, and `git stash pop` never ran -- leaving every uncommitted
  change of the session parked in the stash while the working tree sat silently at HEAD. Recovered with
  `git stash pop`. Rule: never stash inside a chain that contains a command allowed to fail, and check
  `git stash list` before concluding a file has gone missing.
- **`E.` a real flake in the current apply, worth porting awareness of:** on a seeded copy of the real repo,
  `homebase apply` failed 6 renders in 3 of 8 runs, all with
  `Error: Failed to render template 'config/foot.ini.j2': invalid operation: x_parse: path
  '$DOTFILES/colortheme/combined.json' is NOT TRUSTED. Use --trust-path to permit access to parent dir or file.`
  The pre-change build (finding 11, 8 discovery passes per apply) hit it; the cached build (2 passes) did not hit
  it in 7 runs, and every clean run of both produced byte-identical stdout and identical `.generated/` files. Two
  facts point at the repo rather than at homebase: the failures clustered on a batch's *first* run after the seed
  copy (so system warm-up matters), and the file it names, `colortheme/combined.json`, is rewritten by that
  module's own `_apply-20.sh` while the pass runs — so a later module's render can read it mid-rewrite. Not
  reproduced on demand and not proven; it is recorded because a Rust port would otherwise inherit the behaviour
  blind, and because the external renderer's `x_parse` trust error is a confusing label for what may be a
  read-during-write. If it is ever chased properly, start by having `_apply-20.sh` write to a temp file and rename
  it into place, which removes the window entirely.
  Method caveat: those runs used seeded copies of the live repo — the unsafe method described in **F**. The
  observation stands (byte-identical clean output, flake only in the pre-change build), but chasing it further
  should not use that method.
- **`F.` `homebase apply` cannot be exercised against a copy of a real repo, because its targets are outside the
  repo.** While measuring findings 11 and 12, `apply` ran several times with `DOTFILES` pointing at temp copies of
  `packages/dotfiles`. Each run did exactly what apply is supposed to do: it re-linked and re-copied the repo's
  `[link]`/`[copy]`/`[render]` targets, which are **absolute paths in `$HOME`**, and it ran module apply scripts
  that write to real paths (`X` installs `~/.xinitrc`, a bin module writes desktop files, `colortheme/_apply-20.sh`
  rewrites a file inside the repo). When those temp dirs were deleted, the machine was left pointing at them: 19 of
  76 managed targets broken — `~/.config/nvim`, `~/.config/kitty`, `~/.config/rofi`, `~/.gitconfig`,
  `~/.gitignore`, `~/.inputrc`, `~/.xinitrc`, `~/.Xresources`, `~/.zshenv`, `~/.bashrc` and others. A new login
  shell then exported `DOTFILES=/tmp/rnd2` from the poisoned `.zshenv`, which is how it surfaced: `homebase apply`
  failed with `loading configuration: open /tmp/seedX/homebase.toml`.
  Two things made the repair non-obvious, and both deserve tests in the port:
  1. A second `apply` did **not** fix it. The link path prints `SKIP link already exists` for a destination that
     exists, and a **dangling symlink exists**. The dead links have to be removed first; the surgical version was
     `find ~ -maxdepth 4 -xtype l -lname '/tmp/*'`.
  2. Backup suffixes carry the program name, so the incident left ~39 files like
     `.zshenv.<ts>_hb_nocache_bak` in `$HOME` — noise from a test binary, not from the user's runs.
  Safe method for measuring apply: a **synthetic fixture repo** (the suite already builds them —
  `newApplyTestConfig`, `newMultiShellConfig`) or `apply --dry-run`, which writes nothing. Never point `DOTFILES`
  at a copy of a real repo. If real link/copy behaviour must be exercised, exercise it in the real repo, where the
  destinations are already correct — which is also the only honest test of the backup-then-link path.
  For the port this is a property of the design, not a bug: `"kitty/config" = "~/.config/kitty"` means "write
  here", and copying the repo cannot redirect that. Any Rust test harness that sandboxes by copying the repo
  inherits the same hazard. What would actually sandbox it is a destination-prefix override (`--root` or
  `$HB_DEST_PREFIX` applied to absolute link and copy targets), which homebase does not have; if hermetic apply
  tests are wanted in the port, that override is the feature to design in from the start.

## Not checked

- The apply profile was executed end to end once (walrus renderer, two modules, `homebase apply`):
  interception over FD 3/FD 4 worked and ordering was synchronous, so finding 4's template half is still
  read-and-grep evidence but finding 3's mechanism is runtime-verified. No generated **loader** was
  executed with an FD 3/FD 4 handshake, and no loader was run through the interception path.
- `SPEC.md` (56 KB) and `README.md` were read for commands, config keys and the shell-selection rules —
  not cover to cover.
- The three `cmd/templates_*_test.go` files were read only for helper signatures and the assertions cited
  above; `stacklit.html` and `internal/assets/_assets/skeletons/**` were not read.
- No benchmarks. The 8× profile-rebuild count is a subprocess count on a two-module repo, not a timing
  study.
- Line numbers marked "verified" were checked against the tree on 2026-11-14; everything else is anchored
  to a symbol name on purpose.
- Working-tree note at audit time: inside `packages/homebase` the only pre-existing change was
  `stacklit.json` (modified before this audit); the sibling `packages/dotfiles` tree also carried
  unrelated local edits. Nothing was changed by this audit except this file. The probe test that
  reproduced finding 3 lives in a scratch copy at `/tmp/hbprobe`, not in this repo.
