# backup — Implementation Specification

This document is the authoritative spec for the backup subsystem in `homebase`.
It records the decisions agreed through design iteration; the final section
lists what is still open.

Status: design, not started. This is a prerequisite for
`tasks/task-profiles.md`, whose `export` snapshot is one instance of the
mechanism specified here — that spec's §5.7 is now a pointer to this file.

## Goal

Every homebase operation that overwrites something the user has not versioned
must be undoable as a unit: one indexed snapshot per operation, listed by ID,
restored by ID.

Backups are taken during `apply`, `export` and `bootstrap`, through one
mechanism, into one store, under one ID space. Consistency is the point: three
commands, one `backup list`, one `backup restore ID`.

## Non-goals (deferred)

- Undoing what a module's `_apply.sh` writes. Those scripts run arbitrary
  commands that touch arbitrary paths. Only `_apply.toml` destinations are
  captured. See D13 — this is a declared limit, not an oversight.
- Undoing repo-internal changes: `add-to` scaffolds, `crypt` output,
  `tidy --fix` `.gitignore` edits, `.generated/`. Git already versions the repo;
  duplicating it makes snapshots big and makes "restore" ambiguous about which
  copy wins.
- Windows. Same open question as the apply IPC transport (multi-shell D6).
- Filesystem-level interception (`LD_PRELOAD`-style) or a per-module path
  allowlist that would close the `_apply.sh` blind spot. Open item 9.

## Agreed decisions

| # | Decision | Rationale |
|---|----------|-----------|
| D1 | **The operation is the unit, not the file.** One snapshot per run of `apply` / `export` / `bootstrap`, with an ID, listed newest-first, restorable as a whole. | Today's per-file backups carry no run identity, so "undo the last apply" is unanswerable, and 200 modules × 6 retained copies litter the user's config dirs with no way to list or clean them. |
| D2 | A snapshot is a **pre-image**: the state of every path the operation is about to change, with `absent` recorded explicitly for paths that did not exist. | Without `absent`, restore cannot delete what the operation created, so it is not an undo. |
| D3 | Scope rule: **snapshot every path the operation writes that git does not already version.** `apply` → every `[copy]`/`[link]`/`[render]` destination; `export` → the whole `DEST` tree including `.git`; `bootstrap` → the shell rc files it edits. | One sentence covers three commands. `.git` is in for `export` because `git init` and the first commit are exactly what has to be undone, and DEST may not be a repo at snapshot time. |
| D4 | **Capture happens at the write site and streams into one payload.** No upfront tree walk over the resolved destination set. | Destinations are only known when each module's `_apply.toml` is applied, through the FD3 IPC (`cmd/applysession.go:162`) or the `--toml` fast path (`cmd/applysession.go:224`). Resolving every pair in advance would duplicate `NormalizeSrcAndDest` (`pkg/util/link.go:103`) and could diverge from what the pass actually writes — a wildcard `[link] "src/*"` may match differently by then. Consequence: the payload digest is known only at close, so dedupe is post-hoc (write, hash at close, drop the duplicate, point at the survivor). |
| D5 | **Copy the pre-image, never rename the destination aside.** | `BackupFile` renames dest out of the way and the write happens after; if the copy or symlink then fails, the user's file sits under a new name and the original path does not exist. A failed operation must leave the tree as it was. |
| D6 | **Central store**: `${XDG_DATA_HOME:-~/.local/share}/homebase/backups/`. Never inside the repo, never inside DEST, never beside a destination. | Inside DEST, a later snapshot archives the earlier one and git sees it. Next to the destination is today's scheme and it is litter with no index. A sibling of `~/.dotfiles` is a new entry in `$HOME`. |
| D7 | **Content-addressed payloads.** `payloads/<digest>.tar.gz.enc`, digest over the sorted set of `(relpath, mode, symlink target, sha256(content))`, deliberately **excluding mtime**. | Two operations with the same pre-image share one payload, so retention is a refcount rather than a diff, and a `touch` never mints a snapshot. Excluding mtime is also what makes the digest stable: hashing the `.tar.gz` itself never repeats, because tar headers carry per-file `ModTime`. |
| D8 | **Payloads are encrypted** with `age` through the existing `cypher` package (`pkg/cypher/cypher.go:9,31`), keyed by the repo secret. | A snapshot of `~/.config/**` is a copy of private keys, tokens and ssh config, parked in a directory the user has never heard of. Plaintext there is a worse leak than the crypt'd plaintexts `export` would otherwise copy. |
| D9 | **Append-only `index.jsonl`** for operations, `ops/<id>/manifest.json` for the per-path records. | A run that dies mid-write leaves at worst one torn last line, never a corrupted table. It is also what makes "which operations touched this path" a scan instead of a search. |
| D10 | The walk **stores symlinks as links** and **skips sockets, fifos and devices**, reporting the skips. | A config directory may hold a link to a huge external tree, and `[link]` destinations are themselves links into the repo. `tar` on a fifo blocks forever, and application config directories are where sockets live. |
| D11 | **Restore writes the pre-image back and deletes what the operation created.** Deletes are gated behind `util.PromptCaptcha` (`cmd/cmdCrypt.go:81` already uses that primitive). If any operation newer than the restored ID touched a path this restore writes, it warns and requires `--force`. | Deleting is more dangerous than writing. Restoring an old pre-image over newer work is something a person may genuinely want and a bad thing to do by accident. |
| D12 | **`restore` records its own operation** (`cmd: "restore"`) before it writes. | Restore becomes undoable, which is what makes the subsystem safe to reach for. |
| D13 | `_apply.sh` side effects are out of scope, and `backup list` plus the docs say so. | "apply is undoable" is an overclaim unless the blind spot is stated where the user is looking at the list. |
| D14 | `[render]` is captured like `[copy]` and `[link]`. | `applyRender` (`cmd/applyTOML.go:166`) does `os.WriteFile` with no backup — the one apply phase that overwrites a user file with no pre-image. SPEC:796-798 documents backup-then-write for copy and link only, so the spec has the hole too. |
| D15 | `pkg/util.BackupFile` and the `<dest>.<timestamp>_<exe>_bak` artifact are **deleted**, not kept behind a flag. Existing strays are reported, never silently removed. | Two backup schemes in one codebase means every future writer has to choose, and the old one has no index to merge into. |

## What exists today

`pkg/util/link.go:13` `BackupFile(dest, suffix)`, documented at SPEC §10.6:

- dest missing → nothing.
- dest is a symlink → `os.Remove(dest)`, no backup.
- otherwise → `rename(dest, "<dest>.<YYYYMMDDHHMMSS><suffix>")`, in dest's own
  directory.
- keep at most **6** per dest: glob `dest.*<suffix>`, sort descending, delete
  oldest regular files only; a prune error is fatal.

Callers: `Backup()` at `cmd/applyTOML.go:38`
(`util.BackupFile(dest, "_"+exeName+"_bak")`), reached from `applyLink`
(`cmd/applyTOML.go:107`) and `applyCopy` (`cmd/applyTOML.go:152`).

Five defects, all closed by the decisions above:

1. `[render]` has no backup at all — D14.
2. Rename-then-write leaves a hole when the write fails — D5.
3. The cap is per destination, so the total is unbounded: 200 modules × 6 ≈
   1200 stray files scattered through config directories, with no list and no
   way to know which run made them — D1.
4. The suffix is the executable's basename (`exeName` from `os.Executable()`,
   `cmd/applyTOML.go:28-34`). Rebuild or rename the binary and the prune glob
   stops matching: the cap silently resets and the old strays are orphaned
   forever.
5. No operation identity, so nothing can answer "what did that apply change" or
   "put it back" — D1, D9.

## Store layout

```
${XDG_DATA_HOME:-~/.local/share}/homebase/backups/
  index.jsonl                       # one line per operation, append-only
  payloads/<digest>.tar.gz.enc      # content-addressed, shared across ops
  ops/<op-id>/manifest.json         # per-path records for one operation
```

`index.jsonl` line shape:

```json
{"id":"20261113-060931-4f2a","ts":"2026-11-13T06:09:31Z","cmd":"apply",
 "repo":"/home/ccc/.dotfiles","profile":"console","shells":["zsh","bash"],
 "dests":184,"bytes":248115,"payload":"<digest>","encrypted":true,
 "complete":true}
```

`ops/<op-id>/manifest.json`:

```json
{"id":"20261113-060931-4f2a","dest":[
  {"path":"/home/ccc/.config/cava","kind":"symlink","target":"/home/ccc/.dotfiles/cava/config"},
  {"path":"/home/ccc/.config/nix","kind":"dir","mode":"0755","entries":3},
  {"path":"/home/ccc/.config/fish/config.fish","kind":"file","mode":"0644","bytes":812},
  {"path":"/home/ccc/.profile","kind":"absent"}
]}
```

`kind` is `file` | `dir` | `symlink` | `absent`. `absent` is what makes restore
an undo (D2).

IDs are `<yyyymmdd>-<hhmmss>-<4 hex>`. `last` is an alias for the newest entry;
`restore` accepts any unique prefix. The timestamp prefix keeps IDs sortable and
readable; the hex suffix survives two operations inside one second.

## Operation lifecycle

```
open(op)      assign ID, open tar.gz→age writer, start manifest
capture(op,path)   Lstat; record kind/mode/link-target; stream the previous
                   bytes into the payload (copy, never move — D5)
close(op)     finish payload, digest it, dedupe against payloads/, append the
              index line with complete:true
```

- `open` happens before the first write of the operation, and **a failure here
  stops the operation**: a destructive run with no undo is not a destructive run.
- `capture` failure is fatal for the operation, and happens before that one
  write, so the tree is untouched up to that point.
- A run that dies mid-operation leaves `complete:false` (or no index line at all,
  if it died before `close`). `restore` on such an op restores what was recorded
  and says the operation was interrupted, so the user knows the undo is partial.
- Pruning runs **after** `close`, so a prune failure is a warning and never
  aborts work. Today a `BackupFile` prune error is fatal mid-apply (SPEC §10.6).

## Command reference

```
homebase backup list [--json] [--limit N] [--cmd apply|export|bootstrap|restore]
homebase backup show ID
homebase backup restore ID [--dry-run] [--force]
```

`list` — newest first: ID, timestamp, command, repo, profile, destination count,
payload bytes, encrypted yes/no, and the total bytes the store holds. Two things
it must also say, every time, because they are the limits of what restore
protects:

```
note: files written by module _apply.sh scripts are not backed up
found 41 stray files matching the pre-backup-subsystem pattern (<dir>/*_bak)
```

`show ID` — the manifest: every recorded path, its kind, mode, and where it came
from. This is the command that answers "what would restore change".

`restore ID` —

1. print the plan: files replaced, links recreated, directories' modes set,
   paths deleted. `--dry-run` prints it and exits.
2. take its own snapshot of the state it is about to overwrite (D12).
3. write the pre-image back: content and mode for files, links as links, modes
   for directories.
4. delete every path recorded `absent`, after `util.PromptCaptcha`
   (`cmd/cmdCrypt.go:81`).
5. refuse without `--force` if an operation newer than `ID` touched any path it
   writes, naming those operations.
6. a payload is readable only with the repo passphrase. A wrong or changed
   passphrase fails with the message `GetPlainSecretInteractive` already
   produces (`pkg/config/homebaseTOML.go`), naming the operation it was trying
   to read.

Exit codes: `0` success, `1` failure. A restore blocked by the conflict rule is
`1` with the plan printed, not a distinct code — the plan is the answer.

## Encryption consequences

- `apply` may prompt for the repo passphrase before it writes anything. The
  passphrase is cached per run (`plainRepoSecret`), so it is one prompt per run,
  not one per module.
- Lose the passphrase and the backups are gone with the repo's ciphertexts. For
  dotfiles that is the right trade, and it has to be in the docs.
- A repo with no secret set has nothing to encrypt with. Do not silently write
  plaintext snapshots of the home directory. Open item 1.

## Retention

- Keep the last N operations per command. Starting guess: 20 for `apply`, 5 for
  `export` and `bootstrap`.
- Pruning removes `ops/<id>` records; a payload with no remaining reference is
  deleted. Content addressing (D7) makes that a refcount.
- `backup list` prints the total bytes held and the store path, so the cost is
  visible. A repo holding wallpapers is gigabytes, so `--no-backup` has to exist
  for someone who knows their run is safe.
- Dedupe removes exact repeats only; near-identical pre-images still
  accumulate. That is what the cap is for.

## Code changes

### New: `pkg/backup`

```go
type Kind string

const (
    File    Kind = "file"
    Dir     Kind = "dir"
    Symlink Kind = "symlink"
    Absent  Kind = "absent"
)

// Entry is one recorded destination: what it was before the operation touched
// it. Absent is a recorded state, not a missing row.
type Entry struct {
    Path   string `json:"path"`
    Kind   Kind   `json:"kind"`
    Mode   string `json:"mode,omitempty"`
    Target string `json:"target,omitempty"`
    Bytes  int64  `json:"bytes,omitempty"`
    Entries int   `json:"entries,omitempty"` // dirs only, for the listing
}

// Op is one operation's index row.
type Op struct {
    ID        string `json:"id"`
    TS        string `json:"ts"`
    Cmd       string `json:"cmd"` // apply | export | bootstrap | restore
    Repo      string `json:"repo"`
    Profile   string `json:"profile,omitempty"`
    Shells    []string `json:"shells,omitempty"`
    Dests     int    `json:"dests"`
    Bytes     int64  `json:"bytes"`
    Payload   string `json:"payload"`
    Encrypted bool   `json:"encrypted"`
    Complete  bool   `json:"complete"`
}

// Session is one operation in progress: open before the first write, closed
// after the last.
type Session struct{ ... }

func Open(cfg *config.Configuration, cmd string) (*Session, error)
func (s *Session) Capture(path string) error   // records + streams pre-image
func (s *Session) Close() (*Op, error)         // digest, dedupe, index append
func List(dir string, limit int, only string) ([]Op, error)
func Manifest(dir, id string) ([]Entry, error)
func Restore(dir, id string, dryRun, force bool) (Plan, error)
```

Stdlib only for the mechanics: `archive/tar`, `compress/gzip`,
`crypto/sha256`. Encryption reuses `pkg/cypher`. No new module dependency.

### `cmd/applyTOML.go`

- Delete `Backup()` (line 38) and the `exeName`/`init()` pair (lines 28-34) that
  exists only to name the old artifact.
- `applyLink` (line 95): replace `Backup(sd.Dest)` with
  `sess.Capture(sd.Dest)`, keeping the `isSameSymlink` skip so an up-to-date
  destination is not captured at all.
- `applyCopy` (line 139): same replacement, keeping the `sameRegularFile` skip.
- `applyRender` (line 166): **add** the capture before `os.WriteFile` (D14).
- `applyTOML` (line 190) takes the session: `applyTOML(cfg, moduleDir, sess)`.

### `cmd/applysession.go`

- `applySession` gains the `*backup.Session`. It is opened in `startSession()`
  (line 54) and closed in `close()` (line 107), so the FD3 apply pass is one
  operation.
- `listenFD3` (line 162) passes the session into `applyTOML`.
- `tomlIPC` (line 222-224) — the `homebase apply --toml .` fast path — opens and
  closes its own single-destination operation.

### `cmd/cmdApply.go`

- `runE` (line 132): for the `--toml` fast path and the full pass, the session
  belongs to the apply session rather than to `runE`, so `runE` only surfaces
  the closing summary: `backed up 184 paths → homebase backup restore <id>`.
- `--no-backup` flag.
- `--dry-run`: must not open a session. It writes nothing, so it snapshots
  nothing — verify rather than assume, because `buildShellLoaders` runs before
  the dry-run check and does write into `.generated/`.

### `pkg/util/link.go`

- Delete `BackupFile` (line 13). `Symlink`, `NormalizeSrcAndDest` and
  `SrcDest` stay.

### New: `cmd/cmdBackup.go`

`list`, `show`, `restore`, registered in `cmd/cli.go`'s `registerSubCommands`
list. `--json` on `list`, matching `modules --json` (README §Commands).

## SPEC.md changes in the same change

- §10.5 (SPEC:793-798): the render bullet gains backup-before-write; the copy
  and link bullets stop saying "backup dest" in the old per-file sense and point
  at the new section.
- §10.6 "Backup policy (`BackupFile`)" is replaced by a "Backup policy
  (operations)" section carrying D1-D12.
- Artifact table (SPEC:1173): delete the `<dest>.<timestamp>_<exe>_bak` row; add
  the store paths under `${XDG_DATA_HOME:-~/.local/share}/homebase/backups/`.
- §9 Command reference: `backup list`, `backup show`, `backup restore`.
- The `_apply.sh` blind spot (D13) belongs wherever apply's contract is
  described, not only in the backup section.

## Migration

`<dest>.<YYYYMMDDHHMMSS>_<exe>_bak` files already exist in users' trees.

- `backup list` counts and locates them (the count line above).
- A `backup migrate` verb, or a one-time prompted sweep, folds them into an
  initial operation or deletes them after listing them. Never silently.
- The old pattern must be matched by more than the current `exeName`, because
  defect 4 means strays from an older binary name exist under a different
  suffix. Match `*_[0-9]{14}_*_bak` rather than `*_<exe>_bak`.

## Test plan

- Capture fidelity: file content+mode, symlink stored as a link (not its
  target), directory modes, `absent` recorded, socket/fifo skipped and reported.
- Restore round-trip: apply → restore → tree byte-identical to before, including
  paths the apply created and now must be deleted, and including a 0700
  directory coming back 0700.
- The render hole: a `[render]` destination that already exists is captured —
  the regression that exists today.
- Failure mid-operation: kill the pass after N captures; `restore` of the partial
  op succeeds and reports itself partial; no destination is left missing.
- Dedupe: two applies with an unchanged pre-image share one payload; touching a
  captured file produces a new payload.
- Encryption: a payload written with the repo secret fails to read with a wrong
  passphrase and names the operation.
- Conflict rule: apply twice, restore the older ID, expect the refusal and the
  naming of the newer operation; `--force` proceeds.
- No `BackupFile` left: grep for the symbol, and assert no `*_bak` file appears
  under a destination during an apply.

## Work breakdown

- [ ] **P0 — `pkg/backup`.** Types, store layout, `Open`/`Capture`/`Close`,
      digest and dedupe, `index.jsonl` append. Unit-testable with a temp store
      and no repo.
- [ ] **P1 — apply integration.** Session on `applySession`; capture in
      `applyLink`/`applyCopy`/`applyRender`; the `--toml` fast path; delete
      `Backup`/`exeName`/`BackupFile`; `--no-backup`.
- [ ] **P2 — `backup list` / `show` / `restore`.** Plan, captcha on deletes,
      conflict rule, restore-records-its-own-op.
- [ ] **P3 — retention.** Per-command cap, payload refcounting, prune-after-close,
      total-bytes line.
- [ ] **P4 — SPEC.md and README.** §10.5, §10.6, artifact table, command
      reference, the `_apply.sh` blind spot.
- [ ] **P5 — migration.** Stray detection and `backup migrate`.
- [ ] **P6 — `export` and `bootstrap` capture points.** Both land with their
      own commands (`tasks/task-profiles.md`); the session API is what they
      reuse.

## Open items (not yet agreed)

1. A repo with no secret set: generate an age keypair under the backups dir with
   mode 0600, require a passphrase before any snapshot, or snapshot nothing and
   warn. Each is defensible; pick one deliberately.
2. Cost of capture for large `[copy]` destinations — a `fonts/` module is tens
   of megabytes per apply. Hashing content is what makes dedupe exact; hashing
   size+mtime+mode is cheaper but weaker. Decide whether to size-gate, and
   whether a skipped-large-file capture must be reported in `list`.
3. Whether `restore` should also offer the post-image (state after the
   operation) alongside the pre-image. It doubles what a payload must record and
   what the plan must explain.
4. `backup prune --keep N` and `backup delete ID` as explicit verbs, or
   retention as automatic policy with no CLI surface.
5. The retention numbers (20 / 5 are guesses) and whether they belong in
   `homebase.toml` — which raises the `Save()` problem noted in
   `tasks/task-profiles.md` §2.
6. Whether `apply --dry-run` truly writes nothing. `buildShellLoaders` runs
   before the dry-run branch and writes into `.generated/`, so "dry run" is
   already not write-free; the backup decision depends on what that means for
   the promise.
7. Whether `.generated/` should ever be captured. It is regenerable and
   gitignored, so no — but a restore that leaves a stale loader behind is a
   second, quieter bug, and staleness detection is where
   `tasks/task-profiles.md` §3.4 says the profile name gets stamped.
8. Cross-repo collisions: two bootstrapped repos with a `[link]` destination in
   common. The store is per machine, so the second repo's snapshot is the
   undo of the first repo's state. Correct, but the plan output has to say which
   repo the pre-image came from.
9. Whether the `_apply.sh` blind spot deserves a real guard — a per-module path
   allowlist in `_apply.toml`, or a filesystem interposer — or stays a
   documented limit forever.
10. Whether the store belongs under `XDG_DATA_HOME` or beside the repo lock in
    some per-machine homebase state dir, given `HOMEBASE_VAR` lets one person
    hold several repos and the store is shared by all of them.
