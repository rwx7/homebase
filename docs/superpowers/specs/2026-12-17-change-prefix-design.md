# Design: `homebase change-prefix` — rename the leader across the repo

Date: 2026-12-17
Status: proposed

## Intent and why

The leader character that prefixes homebase script names (`_apply.sh`, `_env.sh`,
`_apply.toml`, ...) is set per shell in `shell.toml` (`prefix = "_"`). Changing it
today means renaming every known file in every module by hand, then updating the
`prefix` key, the `[priority]` keys, and the `enabled_script` values inside each
`_apply.toml` — miss one and discovery goes blind to the module. This command does
the whole sweep in one run: `homebase change-prefix '+'` turns `_env.sh` into
`+env.sh` repo-wide and leaves the repo working.

## Naming decision (settled with the user)

The command is `change-prefix` and the config key stays `prefix`. "prefix" is the
established vocabulary (~80 references in code, README, SPEC, shell.toml comments;
"leader" appears nowhere). Renaming the key would be a schema change: old repos
carry `prefix = "_"`, the reader ignores unknown keys, so new code expecting
`leader` would silently fall back to empty prefix and blind discovery. A compat
shim for a cosmetic rename is not worth it.

## Goals

- Rename every homebase-known file in every module from the current prefix to the
  new one, including numbered variants (`_apply-00.sh` → `+apply-00.sh`).
- Keep the repo functional afterward: `prefix` in every `shell.toml`, `[priority]`
  keys, `enabled_script` values, and in-file references to renamed files.
- `--dry-run` prints the full plan and changes nothing.
- Report every rename and edit; warn about old-prefix references left untouched.

## Non-goals

- No `git mv` and no git staging: no homebase command uses `git mv`, and git
  detects renames by content similarity at commit time.
- No regeneration of `.generated/`: the run ends by telling the user to run
  `homebase apply`.
- No renaming of files that are not homebase-known (vendored `zsh/.antidote`
  files, `.zwc` artifacts, root-level `_completion.zsh`, the `_misc/` dir).
- No change to the module-skip rule (dirs starting with `_` or `.` stay skipped,
  hardcoded in `NewProfile`): after the change `_misc` stays a non-module and a
  `+foo` dir would become one.

## Anti-goals

- Never overwrite: if a rename target already exists, the run fails.
- Never re-marshal `shell.toml` or `_apply.toml`: comments and formatting must
  survive (e.g. mango's commented-out `#enabled_script`).
- Never touch files outside module dirs as renames; out-of-scope references are
  warnings, not edits.

## Constraints

- The prefix is used in `path.Match` patterns, so the new prefix must not contain
  glob metacharacters (`*`, `?`, `[`) or `/`.
- All shell.toml files must currently agree on the prefix; disagreeing prefixes
  make "the current prefix" undefined, so the run errors.
- Textual edits only: replace whole filename tokens, longest-first, so
  `_apply-10.sh` is never hit inside `_apply-100.sh`.

## Approaches considered

1. **Filenames + homebase metadata only (rejected).** Rename known files, rewrite
   `prefix`, `[priority]` keys, `enabled_script`. Simple, but `fzf/_apply.sh` and
   `runt/_apply.sh` write `>_completion.zsh` / `>_completion.bash`; the next
   `homebase apply` would recreate old-named files discovery no longer sees —
   silent breakage the user must fix by hand.
2. **Also rewrite in-file references (chosen).** Same as 1, plus exact-token
   replacement of each renamed filename inside files directly in module dirs.
   fzf and runt keep working; the command prints every edit and offers
   `--dry-run` (precedent: `homebase apply --dry-run`).

## Design

Command surface: `homebase change-prefix <new-prefix> [--dry-run]`, registered
alongside the other subcommands in `cmd/cli.go`, running on the full config.

1. Validate the new prefix: non-empty, no `*?[`, no `/`, different from current.
2. Read every `shell.toml` under the templates dir; all must carry the same
   `prefix`, else error naming the shells.
3. Enumerate renames, reusing discovery's own rules: modules are immediate
   subdirs not starting with `_` or `.`; per shell dialect and role, files match
   `<old><baseNoExt>*<ext>` (the `resolveRoleScripts` pattern); plus each module's
   `<old>apply.toml`; plus the file named by `enabled_script` when present.
4. Rename with `os.Rename`, old → new keeping the suffix; fail if the target
   exists.
5. Rewrite metadata textually: the `prefix` line in each `shell.toml` (append the
   key when absent); in each apply.toml, replace old filename tokens (priority
   keys, enabled_script values, commented lines included).
6. Rewrite content references: every regular file directly in a module dir that
   contains an exact old-filename token gets the token replaced.
7. Warn, do not edit: repo-root files and nested module files still containing
   old-prefix tokens (scan skips `.git`, `.generated`, dot-dirs) — e.g.
   `bootstrap.sh` sourcing `$DOTFILES/$dir/_env.sh`; root-level entries named with
   the old prefix are listed as left alone. End with the hint to run
   `homebase apply` to regenerate `.generated/`.

My calls (settleable without the user): warning-scan scope as above; an empty
current prefix works too (glob without prefix, looser matching); output prints
every rename/edit old → new plus counts; exit 0/1 per codebase convention.

## Testing

- Unit: validation rules; plan computation; textual rewrites (shell.toml line,
  toml keys, content tokens, longest-first); target-exists error; prefix-mismatch
  error.
- Integration: a fixture repo in a temp dir (modules with numbered variants,
  apply.toml with priority + enabled_script, two shell.tomls); run the command;
  assert renames, metadata, and that `homebase modules` still discovers every
  script.
- Manual, on the real repo shape: copy `$DOTFILES` to a temp dir and run against
  it. The pointer file `~/.config/homebase/dotfiles` wins over `$DOTFILES`, so the
  test moves `HOME` to a temp dir and sets `DOTFILES=<copy>`; verify with
  `homebase modules` on the copy.