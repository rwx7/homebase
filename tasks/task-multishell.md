# multi-shell — Implementation Specification

This document is the authoritative spec for multi-shell support in `homebase`,
resolved through design iterations. It records the decisions that were agreed;
the final section lists what is still open.

## Goal

Make the shell a **data-driven axis** instead of a Go code path, so that
**zsh, bash, fish and powershell** work out of the box. Adding a shell should
mean adding a template directory, not editing Go.

Today: exactly one shell template set exists (embedded `shell_templates/zsh`),
the apply path is bash-shaped (`RunMinimalBashWithFD` falls back to
`/bin/sh --noprofile --norc --`), and the repo's shell dir is named ad hoc
(`homebase_zsh/`).

## Non-goals (deferred)

- Windows IPC transport.
- Any change to FD3/FD4.

One active shell per repo was a non-goal until D7 was superseded: `shells =
["zsh", "bash"]` now generates a loader for each entry in one apply.

## Agreed decisions

| # | Decision | Rationale |
|---|----------|-----------|
| D1 | Per-shell config lives in each shell template dir's `shell.toml`; `homebase.toml` only *selects* shells. | The shell dir owns its dialects and templates. Centralizing would make `homebase.toml` a second source of truth. |
| D2 | The **extension is the `module_templates.*` basename**. Optional `[discovery]` override only for a kind that must match more than one extension. Delete `ShellTOML.Extname`. | One source of truth. `getPrioritizedFile` already derives the discovery pattern from the template base name (`profile.go:141`), so `Extname` is already dead weight. |
| D3 | The **apply dialect is declared by the shell template** via a new `apply_file_format` key. Apply dialect is independent of the interactive/load shell. | fish/zsh dirs apply with bash on Linux; a powershell dir applies with `pwsh`. `exec_file_format` is the *load/helper* dialect and is the wrong key for apply. |
| D4 | **No `Executor`/`BashExecutor` interface yet.** The only variation today is a command *string*. | Everything else in `RunMinimalBashWithFD` (env, `exec.Cmd`, `ExtraFiles`, error wrapping) is shell-agnostic. An interface earns its keep only when a *behavior* forks — the transport — which is deferred. |
| D5 | **No `prioritize` config list.** | Would duplicate `module_templates` + `discover` priority. |
| D6 | **IPC transport is per-platform:** FD3/FD4 on Unix, a named pipe on Windows. Not implemented now. | `os/exec.ExtraFiles` is unsupported on Windows and pwsh has no bash-style FD3 redirection. |
| D7 | **v1 = one active shell per repo.** | Multi-shell-per-repo needs per-shell `Profile`s and non-colliding generated output names — the real cost of that work. **Superseded** by `docs/superpowers/specs/2026-11-03-bash-shell-support-design.md`: one apply builds one loader per shell in `homebase.toml shells`, each loader in `<generated_dir>/<shell>/`, discovery re-run per shell and the module apply pass run once under the primary. |
| D8 | **Directory convention `.homebase/<shell>`** (`zsh`, `bash`, `fish`, `powershell`). | Dot-prefixed dirs are skipped by module discovery (`profile.go:73`), so the templates dir stops showing up as an ignored "module". |
| D9 | **`HOMEBASE_TEMPLATES_DIR`** env var, default `.homebase`, resolved to the absolute `$DOTFILES/.homebase` in `Init()` against `cfg.RepoDir`. `homebase.toml` still wins over the env default. | `$DOTFILES` is not a literal — it is `os.Getenv(HOMEBASE_VAR)`, already absolutized into `cfg.RepoDir` by `Init()`. |
| D10 | **Selection is config-first**: `homebase.toml` is the source of truth, `--shell` is a per-run override, `$SHELL` only informs `init`. **Amended 2026-08-10:** `$SHELL` now also selects the shell a run *applies* with, in the ladder `--shell` > `homebase.toml shell_templates_dir` > `basename($SHELL)` > `homebase.toml default_shell` > `bash` (`config.FallbackShellName`). A second amendment the same day made the last step configurable: `default_shell` is the floor, and the code floor behind it moved from `zsh` to `bash`. `shells` keeps its generation duty only: one apply writes one loader per listed shell, and the module apply pass runs under the selected shell even when it is outside that list. | `$SHELL` is the login shell and says nothing about the apply dialect; wrong detection silently generates the wrong profile. The amendments keep the guard intact — config still wins whenever it says anything, every shell homebase has no templates for is `WARN`ed and skipped rather than guessed at, and the apply dialect still comes from the selected dir's `apply_file_format` (D3), so detection chooses which template dir is read, not how commands are executed. `bash` won the code floor because it is the most portable thing homebase can exec. `init` still consults neither `$SHELL` nor `default_shell`. |
| D11 | **`.env` is not the env module format.** Keep `_env.<ext>` as the env dialect; **emit** a `.env` for CI instead (see below). A declarative `_env.toml` may be added later as an *additive* kind. | The repo's env scripts use conditionals, command substitution, `source`, `:-` defaults and PATH-prepend. `.env` can express none of those, and its expansion semantics are tool-dependent. |

## Shell template schema (`shell.toml`)

Current keys (`pkg/config/shellTOML.go`): `load_profile`, `apply_profile`,
`module_templates.{apply,completion,config,env,ignore}`, `extname` (**to
delete**), `exec_file_format`, `exec_string_format`, `prefix`.

**Added:** `apply_file_format`.

### `zsh/shell.toml`

```toml
load_profile = "load_profile.zsh"
apply_profile = "apply_profile.sh"
apply_file_format = "/usr/bin/env bash %s"
exec_file_format   = "/usr/bin/env zsh %s"
exec_string_format = "/usr/bin/env zsh -c %s"
prefix = "_"

[module_templates]
apply      = "module/apply.sh"
env        = "module/env.sh"
config     = "module/config.zsh"
completion = "module/completion.zsh"
ignore     = "module/ignore.sh"
```

### `fish/shell.toml`

```toml
load_profile = "load_profile.fish"
apply_profile = "apply_profile.sh"
apply_file_format = "/usr/bin/env bash %s"
exec_file_format   = "/usr/bin/env fish %s"
exec_string_format = "/usr/bin/env fish -c %s"
prefix = "_"

[module_templates]
apply      = "module/apply.sh"
env        = "module/env.fish"
config     = "module/config.fish"
completion = "module/completion.fish"
ignore     = "module/ignore.sh"
```

### Extension matrix

The basename extension is what discovery matches (`_config*.<ext>`):

| shell      | env     | config  | completion | apply   | ignore  |
|------------|---------|---------|------------|---------|---------|
| zsh        | `.sh`   | `.zsh`  | `.zsh`     | `.sh`   | `.sh`   |
| bash       | `.sh`   | `.bash` | `.bash`    | `.sh`   | `.sh`   |
| fish       | `.fish` | `.fish` | `.fish`    | `.sh`   | `.sh`   |
| powershell | `.ps1`  | `.ps1`  | `.ps1`     | `.ps1`  | `.ps1`  |

Bash took `.sh` in the original matrix, which made a bash module script
indistinguishable from a zsh one in a repo holding both, and let the same file
be picked up by two shells' loaders. `env`, `apply` and `enabled` keep `.sh`
because homebase runs them itself through the apply dialect (`apply_file_format`
= bash), not through the load shell.

Apply on Linux stays bash/POSIX in every non-Windows shell dir; on Windows the
apply script must be `_apply.ps1`.

## Environment files (`.env`)

**Decision:** `.env` is a CI-facing *output*, not a homebase *input*.

What `.env` cannot express, and what the repo already relies on:

| file | needs |
|------|-------|
| `unixy/_env.sh` | `if [[ "$OSTYPE" == darwin* ]]` **and** `$(id -u)` |
| `node/_env.sh` | `case ":$PATH:" in ... esac` guard against double-prepend |
| `00_pre/_env-00.sh` | `source .os-release`, `source ~/.github_token`, `[ -n "$WAYLAND_DISPLAY" ] && …` |
| `aqua/_env.sh` | `${AQUA_ROOT_DIR:-$HOME/…}` defaults |
| nearly all | `PATH="$X:$PATH"` — expand + prepend |

A second trap independent of conditionals: `.env` has no standard semantics
(`docker --env-file` does not expand `${...}`; compose and direnv do), so a
`.env` that appends to `$PATH` behaves differently per consumer.

**CI interop:** add an export command (name TBD, e.g. `homebase env > .env`).
It runs the generated load profile / `_env` scripts under the shell template's
dialect, diffs against the baseline, and prints `KEY=VALUE`. Conditionals are
honoured because they run *at export time*; the output is the format CI tools
already consume. One command, no schema change.

**Multi-shell note:** the temptation is that fish cannot `source` `_env.sh`, so
a fish repo would duplicate env files. A declarative env kind covers only the
static subset (~half of the files above), and each shell template still needs
"export KEY=VALUE" glue (bash `set -a; . f; set +a`, fish `set -gx`, pwsh a
read loop). It is therefore *additive*, never a replacement — see open item 6.

## Directory layout & resolution

```
$DOTFILES/
  homebase.toml
  .homebase/                  # templates SOURCE (committed, user-editable)
    zsh/         shell.toml + load_profile.zsh + apply_profile.sh + module/*
    bash/        ...
    fish/        ...
    powershell/  ...
  .generated/                 # OUTPUT (gitignored)
    apply_profile_linux.sh    # one apply pass, primary shell only
    homebase_meta.json        # its render data
    env                       # concatenated _env scripts, shared by all shells
    zsh/                      # one dir per shell in `shells`
      load_profile_linux.zsh
      homebase_meta.json
    bash/
      load_profile_linux.bash
      homebase_meta.json
  <modules...>
```

Shell dir precedence:

1. `--shell` / `--templates-dir` flag — per-run override.
2. `homebase.toml` `shell_templates_dir` — repo source of truth, back-compat
   (`@`-prefix means embedded).
3. `basename($SHELL)`, then `homebase.toml default_shell`, then `bash` — each
   skipped with one `WARN` when homebase has no templates for it — giving
   `filepath.Join(cfg.TemplatesDir, shell)` → `$DOTFILES/.homebase/<shell>`.
   The `shells` list is not in this ladder: it only picks the loaders one apply
   writes (D10 amended 2026-08-10).
4. `@shell_templates/<shell>` — embedded fallback, so `init` works with no repo
   templates.

## Code changes

### `pkg/config/config.go`

- Add to `Configuration`:
  ```go
  // TemplatesDir holds the per-shell template dirs, e.g. $DOTFILES/.homebase.
  // A relative value is resolved against RepoDir in Init.
  TemplatesDir string `env:"HOMEBASE_TEMPLATES_DIR" envDefault:".homebase"`
  ```
- In `Init()`, **after** the `RepoDir` `Abs` loop (RepoDir must be absolute
  first):
  ```go
  cfg.TemplatesDir = util.Untildify(cfg.TemplatesDir)
  if !filepath.IsAbs(cfg.TemplatesDir) {
      cfg.TemplatesDir = filepath.Join(cfg.RepoDir, cfg.TemplatesDir) // → $DOTFILES/.homebase
  }
  ```
  Cannot reuse the existing `pProps` loop — that `Abs()`-es against CWD.
- In `New()`, resolve the shell dir with the precedence above, replacing the
  bare `cfg.HomebaseTOML.ShellTemplatesDir` at line 70.

### `pkg/config/shellTOML.go`

- Delete `Extname`.
- Add `ApplyFileFormat string \`toml:"apply_file_format" default:"/usr/bin/env bash %s"\``.
- (Proposed) `[groups]` load order — see open items.

### `cmd/util.go`

- `RunMinimalBashWithFD`: replace the hardcoded `/bin/sh --noprofile --norc -- '%s'`
  fallback with `cfg.ShellTOML.ApplyFileFormat`.
- Rename `RunMinimalBashWithFD` to a dialect-neutral name (e.g. `RunApplyProfile`).

### `pkg/config/profile.go`

- (Proposed) run the `ignore` script with `ApplyFileFormat` instead of
  `ExecFileFormat` (line 82) — otherwise a fish/pwsh dir launches a bash
  `_ignore.sh`.

### Tests / assets

- `cmd/cmdAddTo_integration_test.go:39` calls `config.NewShellTOML("shell_templates")`
  — update once the signature changes.
- `internal/assets/_assets/shell_templates/zsh/shell.toml` still uses stale keys
  (`load_all`, `apply_all`, `exec_file_cmd`) — rename to the runtime keys.
- Author `shell_templates/{bash,fish,powershell}/` + matching `skeletons/`
  (the `bash` skeleton exists but is a stub).

## Work breakdown

- [x] **P0 — schema.** Add `apply_file_format`; delete `Extname`; fix the stale
      embedded `zsh/shell.toml` keys. (empty `apply_file_format` defaults to
      `/usr/bin/env bash %s` for back-compat)
- [x] **P1 — templates dir.** `TemplatesDir` field + `Init()` resolution +
      `New()` precedence; `--shell` flag (`--templates-dir` optional).
- [x] **P2 — move.** `homebase_zsh/` → `.homebase/zsh/`; update `homebase.toml`.
- [x] **P3 — apply dialect.** `RunApplyProfile` reads `apply_file_format`; rename.
      Ignore scripts also run with the apply dialect (open item 2 resolved).
- [x] **P4 — other shells.** Author `bash` template dir (landed). `fish`,
      `powershell` still open.
- [x] **P5 (partly)** — multi-shell per repo: `homebase.toml shells`, one loader
      per shell under `<generated_dir>/<shell>/`. Windows transport (named pipe)
      stays open.

## Landed groundwork (this session)

- `perf(apply)` — debug gating, buffered status channel, single-loop copy, stdlib
  copy replacing `otiai10/copy`.
- FD4 ack IPC — synchronous, in-sequence TOML apply with `ERR` propagation.
- Lazy profile — `Profile` loaded only by commands that need it.
- Dead-code deletion — `Render` stub, `areSameFile`, pre/post apply stubs,
  socket leftovers, `cmd/profile/`.

## Open items (not yet agreed)

1. `[groups] load = ["env", "config", "completion"]` replacing the hardcoded
   loader order in the shell-loader builder.
2. Whether the `ignore` script runs under the apply dialect (flagged as a
   consequence of D3; needs confirmation).
3. `init`: copy templates into `.homebase/` vs keep `@embedded` +
   `--copy-templates` opt-in.
4. Shape of the `[discovery]` multi-extension override.
5. ~~Generated output naming (`[outputs]`) for multi-shell.~~ Resolved without
   a config surface: one directory per shell, `<generated_dir>/<shell>/`.
6. A declarative `_env.toml` as an additive discovery kind (via the `[discovery]`
   override), and the name/behaviour of the `.env` export command.
