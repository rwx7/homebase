# profiles — Implementation Specification

Authoritative spec for named module profiles, `homebase export`, and
`homebase bootstrap`. Records the decisions resolved through design iteration;
the last section lists what is still open.

## Status: tabled

Design is settled enough to build, but it is not next. The snapshot mechanism
this spec assumes (§5.7) is a shared subsystem, specified separately in
`tasks/task-backup.md`, and that comes first: backups must be consistent across
`apply`, `export` and `bootstrap` before `export` can promise one.

Deferred with this spec, carried forward as design work rather than code:

- The `Profile` → `ModuleSet` rename (§1). Mechanical, and every name in this
  spec depends on the word `profile` being free.
- `HomebaseTOML.Save()` destroying comments and map order (§2). A live bug today
  that `[profiles]` turns into data loss — worth fixing on its own, whether or
  not profiles ever ship.
- The crypt-plaintext leak a whole-directory copy causes (§5.1), and the
  git-aware copy filter that fixes it. Independent of profiles.
- `bootstrap`, and where the machine's profile selection persists (§6).
- Everything in §8.

## Goal

Let one homebase repo hold more modules than any single machine wants, and let a
machine say which subset it wants.

```toml
# homebase.toml
[profiles]
console = ["zsh", "zoxide", "starship", "fzf"]
work = ["zsh", "docker", "gh", "git"]
```

Plus two commands that turn a profile into a standalone repo:

- `homebase export PROFILE DEST` — copy a profile's modules into a new homebase
  repo, initialize it as a git repository, and commit the result.
- `homebase bootstrap [DIR]` — make a specific homebase repo the active one for
  this machine.

## Non-goals (deferred)

- Loading two homebase repos in one shell at once. `apply` stays driven by the
  repo the environment resolves; two bootstrapped repos mean two loader source
  lines and last-writer-wins on any shared `~/.config/...` target. Documented,
  not solved.
- Re-export as a sync. `export` is one-shot create, plus `--merge` and
  `--overwrite` for the collision cases. A three-way update of an existing
  export is a separate feature.
- Per-shell profiles. `shells` is already a module's statement of where it is
  valid; a profile is a machine's statement of what it wants. The two axes stay
  orthogonal. Update the README TODO wording ("selecting a subset of modules per
  shell") when this lands.

## 1. Naming: rename the existing `Profile` first

`Profile` is already taken, in a different sense, in the same package:

- `pkg/config/profile.go` — `type Profile struct { Modules []*Module; ... }`,
  `NewProfile(shell, repoDir, defaultPriority, known)`
- `pkg/config/config.go` — `cfg.Profile`, `cfg.LoadProfile()`, and the
  per-shell-dir discovery cache `cfg.profiles map[string]*Profile`
- generated artifacts `apply_profile_<os>.sh` and `load_profile_<os>.<ext>`,
  which are shell profiles in the POSIX sense

Adding `[profiles]` to homebase.toml makes one word mean three things in one
package. Rename before anything else, as its own mechanical commit, no behavior
change:

| now | after |
|---|---|
| `config.Profile` | `config.ModuleSet` |
| `NewProfile(...)` | `DiscoverModules(...)` |
| `cfg.Profile` | `cfg.Modules` |
| `cfg.LoadProfile()` | `cfg.LoadModules()` |
| `cfg.profiles` (cache) | `cfg.moduleSets` |

`ModuleSet`/`modules` is the natural noun because `modules` is already the CLI
verb that prints it. `group` is unavailable: the apply payload already ships
`module_groups` for explicit-apply batching.

The generated file names `apply_profile_*` / `load_profile_*` stay as they are —
they are POSIX shell profiles and renaming them would break every repo's
`source` line.

## 2. Definitions are repo state, selection is machine state

This split is the reason the precedence ladder is shaped the way it is.

- `[profiles]` in `homebase.toml` — version-controlled, shared by every machine,
  the vocabulary of names.
- `--profile` / `HOMEBASE_PROFILE` — per machine, never committed.

There is deliberately **no** `default_profile` key. A repo that names a default
is a repo deciding what a machine wants.

### Precedence

1. `--profile NAME` (persistent flag, `cmd/cli.go`, beside `--shell`)
2. `$HOMEBASE_PROFILE`
3. no profile — every module in the repo, which is today's behavior exactly

`ALL` is a legal profile name to pass and a legal member of a profile list,
reusing the `config.AllShells` sentinel convention. An unknown profile name
errors and lists the profiles that exist, mirroring `LoadShell`'s
`no shell templates for %q; homebase has templates for ...`.

### Environment variable family

The existing split is between what the CLI reads and what it exports to children:

- read: `HOMEBASE_VAR`, `HOMEBASE_TEMPLATES_DIR` → so the CLI reads
  `HOMEBASE_PROFILE` (a caarlos0/env tag on `Configuration`)
- export to child processes: `HB_REPO_DIR`, `HB_GENERATED_DIR` → so children get
  `HB_PROFILE`, letting an `enabled_script` branch on the active profile

### homebase.toml shape

```go
Profiles map[string][]string `toml:"profiles"`
```

- `shapeOf` (`pkg/config/unknownkeys.go`) derives accepted keys by reflecting
  `HomebaseTOML`, so the field must be added or every repo that writes
  `[profiles]` gets an unknown-key warning. A `map[string][]string` maps to
  "any sub-key is the file's own content", which is what we want.
- Profile names are validated like `shells` entries are: reject a blank name, a
  bare `*`, and a name containing a path separator. Quote names in the file —
  an unquoted `[profiles.a.b]` is TOML nesting, not a name with a dot.

### `Save()` must be fixed first

`HomebaseTOML.Save()` (`pkg/config/homebaseTOML.go`) does a whole-struct
`toml.Marshal` + `WriteFile`, and `crypt` calls it. It already discards every
comment in homebase.toml and orders maps nondeterministically. Once `[profiles]`
exists, that turns comment loss into data loss: a `homebase crypt` would rewrite
a person's profile table.

Build a read-merge-write that patches individual keys and preserves the rest of
the file. `export` needs the same machinery for `DEST/homebase.toml` (§5), so
build it once and use it twice.

## 3. Filtering happens at discovery

`DiscoverModules` skips a module directory whose name is not in the active
profile. This is a decision with four consequences, each with a rule.

### 3.1 An explicitly named module outranks the profile

`cmd/cmdApply.go:157` fails with `module not found: %s` when
`cfg.Modules.GetModule(name)` is nil. Without a rule, `homebase apply
colortheme` under a console profile would report "module not found" for a
directory that exists — contradicting SPEC §8, where naming modules outranks the
`shells` tags.

Rule: a module named on the command line is always discovered, whatever the
profile, plus

```
WARN colortheme is not in profile "console"
```

### 3.2 `modules --json` says which profile is active, and what the cut removed

The omitted modules have no rows, so the document explains the cut at the
profile level instead. The names are free: discovery already does
`os.ReadDir(repoDir)` and collects every directory name before the cut.

```json
{
  "profile": { "name": "console", "source": "HOMEBASE_PROFILE" },
  "excluded": ["colortheme", "firefox", "LazyVim"],
  "modules": [ ...in-profile rows only... ]
}
```

`source` is `flag` | `HOMEBASE_PROFILE` | `default`. `excluded` is names only —
no `_apply.toml` parse, no `enabled_script` fork.

### 3.3 `tidy` ignores the profile

`cmd/cmdTidy.go:78,174,216` iterate `cfg.Modules`. `tidy` is repo hygiene: a
machine-scoped filter must not narrow it, or an out-of-profile module's
untracked or un-ignored `~/.config/...` target silently stops being reported,
which is the exact failure `tidy` exists to catch.

Rule: `tidy` discovers the full module set regardless of `--profile`, and prints

```
N modules are out of profile "console" and were still scanned
```

`crypt`, `add-to` and `templatize` are path-based and never consult the profile.

### 3.4 A generated loader carries the profile it was built under

`.generated/<shell>/load_profile_<os>.<ext>` is the module list, so switching
profile rewrites it: last writer wins, and a stale loader silently loads
yesterday's module set into every new shell.

Do not put the profile in the file name — the `source` line in a person's
`.zshrc` must not change per profile. Instead stamp the profile name into
`homebase_meta.json` and into a header comment of the generated script, and have
a run whose profile differs from the file's print

```
loader was generated under profile "work", this run is "console" — re-run homebase apply
```

### 3.5 Two SPEC warnings narrow

`ModuleSet.UnknownShells` and `UnmatchedShells` are documented as repo-wide.
After the cut they cover only in-profile modules, which is correct — do not warn
about a module this machine did not ask for. This is a SPEC wording change, not
a code change.

## 4. `profile_dependencies` — a module's files outside itself

Real cases in the reference repo:

```
colortheme/_apply-20.sh:26  local wp="$DOTFILES/wallpaper.png"
colortheme/_apply-20.sh:51  jq -r '.regions.center.base' "$DOTFILES/wallpaper.json"
funcs/_env.sh:1             export HOMEBASE_FUNCS="$DOTFILES/funcs/homebase"
local/_config.zsh:4         source "$DOTFILES/local/$USER@$(hostname -s).sh"
```

`wallpaper.png`, `wallpaper.json` and `wallpaper_downsampled.png` sit loose at
the repo root: not in any module, invisible to discovery, and therefore lost on
export.

```toml
# colortheme/_apply.toml
shells = ["ALL"]
profile_dependencies = ["../wallpaper.png", "../wallpaper.json", "../funcs"]
```

- A top-level array key, not a table. `ApplyTOML` decodes with
  `DisallowUnknownFields`, so the field must be added or every use errors.
- Named `profile_dependencies`, not `dependencies`: bare `dependencies` is
  ambiguous about whose dependencies, and this key belongs to the profile export
  story.
- Paths are module-relative, `../` for outside, matching the `[link]`/`[copy]`/
  `[render]` source convention. `cmd/cmdTidy.go:196` already reports `../` keys.
- Validated at discovery, like `enabled_script`: reject an absolute path, reject
  anything escaping the repo (`relTo`, `cmd/cmdTidy.go:275`, is that exact
  check), and a missing path is an error, not a warning. Otherwise a typo is
  invisible until an export produces a repo that breaks at login.
- File versus directory is decided at export time by `os.Stat`. A directory
  copies its subtree, honoring `follow_symlinks`.
- A normal apply reads the key and does nothing with it. It is a declaration for
  export. `[copy]` is the action key; do not blur the two.
- Export resolves the closure transitively. `../funcs` is itself a module, so a
  dependency that names a module directory must land as a module directory, or
  the new repo's discovery will not see it.
- The dynamic case (`$DOTFILES/local/$USER@$(hostname -s).sh`) has no literal
  answer. No globs — `shells` already rejects `*` as "a glob, not a shell". When
  a dependency names a directory, the whole directory is copied, and the command
  says so.

Adoption needs a detector. `tidy` already enumerates module files and knows
about `../` keys, so add a report mode that greps `$DOTFILES/` and
`$HB_REPO_DIR/` in module scripts and prints candidate entries. Declaration stays
explicit; filling it in stops being manual.

## 5. `export PROFILE DEST`

`PROFILE` is positional. `ALL` is legal (the sentinel). If `--profile` and the
positional both appear and disagree, error.

### 5.1 The file set is git-aware

`crypt` keeps ciphertext in git and hides the plaintext: `cmd/cmdCrypt.go:104-107`
appends `fileInfo.RestPath` — the original file's repo-relative path — to the
module's `.gitignore`. (The code comment says "add the encrypted file to
.gitignore"; the line added is the plaintext's path. Fix the comment.) The
reference repo shows how much lives under those rules:

```
aqua/.gitignore:      policy.yaml
atuin/.gitignore:     generated-atuin.zsh
direnv/.gitignore:    .hook.zsh
fastfetch/.gitignore: config.jsonc
```

A whole-directory copy therefore drags machine-local plaintexts — a policy file,
a hook, a generated config — into a new repo that the same command then commits.
That is a secret leak on the happy path.

Rule: the copied set is what git would include.

```
git -C <src> ls-files --cached --others --exclude-standard -- <module-dir>
```

Tracked work plus fresh untracked files, minus `.generated/*`, `.homebase.lock`,
every crypt'd plaintext, and whatever the repo ignores. No hardcoded deny list,
and a repo's own negations are honored — the reference repo tracks
`!/.generated/load_profile*`, which a deny list would get wrong.

Symlinks are materialized per `follow_symlinks`, as `add-to` does.

### 5.2 Collision modes

| flag | DEST absent or empty | DEST exists, files collide |
|---|---|---|
| none | init + copy + commit | error, list every collision, write nothing |
| `--merge` | init + copy + commit | copy only files absent at DEST, skip existing, report each skip |
| `--overwrite` | init + copy + commit | replace the files export targets, leave everything else |

- `--overwrite` is not a sync. Files at DEST that export does not target survive,
  including stale files from a module that no longer belongs to the profile. Say
  so in the help text.
- `--merge` is the retry path. A mid-copy failure leaves a half-written DEST with
  no rollback in v1, and re-running with `--merge` fills exactly the gap,
  because its rule is "skip what exists". Document the pairing.
- `--merge` can produce a mixed module directory. Report per file, and when a
  module directory ends up partially merged:
  `MERGE zsh: 4 new files, 3 existing kept — this module is now mixed`.

### 5.3 Two files are never clobbered, in any mode

`homebase.toml` is merged key by key:

- `secret` — never overwrite DEST's. DEST's ciphertexts decrypt with DEST's
  secret, and replacing it makes them unrecoverable. Keep DEST's, and warn when
  it differs from the source's.
- `[profiles]` — clobbering deletes the destination repo's own profiles. Add
  missing entries. On a same-named entry with a different module list: `--merge`
  keeps DEST's and warns, `--overwrite` replaces that one entry only.
- `shells` — union, not replace.
- `default_shell`, `follow_symlinks`, `diff_cmd`, `templatize_ext`,
  `template_renderers`, `generated_dir`, `default_file_priority` — absent at DEST
  means copy, present means leave, unless `--overwrite`.

`.gitignore`, at the repo root and per module — append with `ensureLineInFile`
(`cmd/cmdTidy.go:417`), never rewrite. DEST's root `.gitignore` must contain
`.homebase.lock` and the generated dir before the first commit, so the first
commit contains no build artifacts.

When copying from a repo whose secret is being reused, print it explicitly:
exporting ciphertext and the matching secret means both repos share key
material. That is a decision to state, not an accident.

### 5.4 Git state

`gitToplevel` (`cmd/cmdTidy.go:476-484`) fails with `tidy requires a git
repository`, so `git init` is load-bearing: without it, `tidy --fix` — which is
what writes the moved modules' ignore lines — is dead in the new repo.

- DEST absent or empty → `git init -b <source's current branch, else git's
  default>`, then commit.
- DEST exists, non-empty, not a git repo → error, hint `git init`. Do not
  silently take ownership of an unversioned directory.
- DEST is a repo with a clean tree → commit, message naming the profile and the
  file count.
- DEST is a repo with a dirty tree → `--merge` writes but does **not** commit
  (an auto-commit would sweep unrelated work into the export commit); print
  `git add -A && git commit -m ...`. `--overwrite` into a dirty tree is a hard
  error: tracked files about to be replaced have no undo path.
- Commit identity is pre-flighted in the plan phase (`git config user.email`).
  Missing identity errors with the two commands to set it, before anything is
  written. Do not fall back to a synthetic `homebase@localhost` author — that
  writes an unattributable commit into a person's personal dotfiles history.

### 5.5 Order of operations

Plan phase, no writes:

1. resolve the profile and the module set
2. walk the `profile_dependencies` closure transitively
3. expand the file set with `git ls-files`
4. diff against DEST and classify collisions per mode
5. check DEST's git state and commit identity

Every refusal happens here, with the full collision list.

Write phase:

1. back up DEST if it exists and is non-empty (§5.7) — hard error if the backup
   fails
2. copy files
3. write/append `.gitignore`s
4. merge `homebase.toml`
5. `git init` if needed
6. self-test: `DOTFILES=DEST homebase modules` and `apply --dry-run` (both write
   only into the gitignored `.generated/`)
7. commit

### 5.6 What is never copied

`.git`, `.generated/` (except entries the source repo explicitly tracks),
`.homebase.lock`.

`.homebase/` is copied only for the shells the new repo will build. Compute the
new `shells` list by intersecting the source repo's `shells` with the exported
modules' `shells` tags. A repo that never customized its templates still works
from the embedded tree, so copying `.homebase` is a judgment about what is
present, not a requirement.

### 5.7 Back up an existing DEST first

Superseded by `tasks/task-backup.md`. When `export` writes into an existing
DEST it takes a snapshot through the shared backup subsystem, the same one
`apply` and `bootstrap` use, addressed by operation ID and restorable with
`homebase backup restore ID`.

The conclusions that survive, now owned by that spec:

- The snapshot is a pre-image of the whole DEST tree, `.git` included, taken
  before the first write. Snapshot failure stops the export.
- It lives in a central store: never inside DEST, never beside it, never inside
  the source repo.
- Identity is a digest of the tree, not of the archive. tar headers carry
  per-file `ModTime`, so a `.tar.gz` of an unchanged tree hashes differently
  every run and an archive-level dedupe test never fires. Content-addressing the
  payload makes the dedupe free and removes the create-then-hash-then-delete
  step.
- The walk stores symlinks as links and skips sockets, fifos and devices: `tar`
  on a fifo blocks forever, and config directories are where sockets live.
- Payloads are encrypted. A snapshot of a home directory is a copy of private
  keys and tokens, so leaving it in plaintext would be a worse leak than the
  crypt'd plaintexts §5.1 already avoids.
- Retention is a cap per command, plus `--no-backup` for a tree too large to
  snapshot.

## 6. `bootstrap [DIR]`

`apply` is unchanged: it works on the repo the environment resolves
(`HOMEBASE_VAR` naming the variable holding the path, default `DOTFILES`).

`DIR` is required; `.` means the repo already resolved from the environment. No
implicit default — a command whose whole job is "which repo is active" must
never guess.

What it does: resolve `DIR` as the active repo, run apply for it, and install the
loader source line into the user's shell rc, using `ensureLineInFile`
(`cmd/cmdTidy.go:417`) so it stays idempotent.

The machine's profile selection travels with it: bootstrap writes
`export HOMEBASE_PROFILE=<name>` beside the source line. Selection lives in the
rc, visible and editable. It does not go in `homebase.toml` (shared, committed)
and it is not inferred from `HOMEBASE_VAR` alone, which says which repo, not
which profile.

Two bootstrapped repos then mean two source lines and two apply passes, and any
module present in both writing the same `~/.config/x` target resolves
last-writer-wins. Documented, not solved.

## 7. Implementation order

1. Rename `Profile` → `ModuleSet` and friends (§1). Mechanical, no behavior
   change, unblocks every name below.
2. Fix `HomebaseTOML.Save()` to patch individual keys and preserve the file
   (§2). Its own commit.
3. `HomebaseTOML.Profiles` + name validation + `shapeOf` coverage.
4. Profile resolution: `--profile` > `HOMEBASE_PROFILE` > all. `DiscoverModules`
   takes an allow-set. `modules --json` gains `profile` and `excluded`.
5. The four cut consequences: explicit-module bypass, `tidy` full scan, loader
   staleness stamp, SPEC wording for the two warnings.
6. `profile_dependencies` field, validation, and the detector.
7. `export`: plan/collision phase, git-aware copy, the three modes, the
   `homebase.toml` merge, `git init` + commit, and the DEST snapshot.
8. `bootstrap`.

Docs to update alongside: `SPEC.md` (§8 warnings scope, §9 command reference,
`_apply.toml` key table), `README.md` (the profiles TODO at line 342, the new
commands, the new `_apply.toml` key).

## 8. Open

- Whether `bootstrap` should also accept `--profile` explicitly rather than only
  recording what the environment already says.
- Whether `export` should prune `[profiles]` entries in the written
  `homebase.toml` to the exported profile, or keep every profile whose modules
  all survived the export.
- Whether `homebase modules` grows a `--all` to print the full module set with
  the profile cut shown per row, for people who want the per-module explanation
  the discovery cut removes.
- The snapshot retention count (5 is a guess) and whether `--no-backup` should be
  the default above some tree size, with the size printed so the choice is
  informed.
- Whether `homebase export --restore` ships in v1, reading `index.json`, or
  whether printing the `tar` command is enough until someone asks.
