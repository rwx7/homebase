# Design: close the open RUST-PORT-AUDIT findings

## Intent

`RUST-PORT-AUDIT.md` is the spec for the Rust rewrite. Its open findings are the
remaining preparation debt, and the document itself has gone stale: finding 3b was
implemented on 2026-12-14 (`4b0ee791`, bootstrap dispatch) but is still marked
"not done", and the audit predates the whole pointer/`use` feature (seven commits,
2026-12-14) — it mentions the pointer file nowhere. A porter reading it today would
rebuild repo resolution wrong. Two stale artifacts found while verifying 3b:

- The zsh skeleton is from the old codebase: it ships `dotshell.toml` instead of
  `homebase.toml` (homebase reads only `HomebaseTOMLBase = "homebase.toml"`), so
  `homebase init --shell zsh` creates a repo that fails on the next command
  (verified: `open <repo>/homebase.toml: no such file or directory`, rc=1). Its
  config files hardcode `$HOME/.dotshell`, while commit `f686dc8d` moved the live rc
  to derive `DOTFILES` from the pointer. The bash skeleton is current.
- SPEC §9.1's note "the embedded skeletons dir is currently **empty**" is false.

Close the open findings (3b verify-and-mark, 4, 13, 6, 14) and refresh the audit and
skeleton so the port spec is true when the rewrite starts.

## Goals

- `init --shell zsh` creates a repo every command can load; the skeleton stops using
  the old `dotshell` naming.
- `RUST-PORT-AUDIT.md` matches the tree: 3b marked done with evidence, pointer/`use`
  changes recorded where a porter would look (port map, finding 8's env contract).
- Finding 4 implemented per its agreed 2026-11-14 decision: per-row `matched_shells`
  as data, templates read literal membership, `Profile.UnmatchedShells` deleted.
- Finding 13 implemented in the same template commit as 4 (`rowsFor`).
- Finding 6: tidy's git surface cut per the audit's fix (one porcelain pass + one
  `ls-files` pass; `gitStateLabel`/`gitWord`/`gitIgnoredPaths` deleted).
- Finding 14: the cheap nits folded in; perf-only and repo-hygiene nits skipped and
  recorded.

## Non-goals

- Prep items 2-7 from the audit's "Preparation before the rewrite": CI test workflow,
  generated-file/env contract pinning tests, `$HB_DEST_PREFIX` override, socketpair+nonce
  IPC, logger consolidation. Follow-up work, not this session.
- Removing `stacklit.html`/`stacklit.json` from the repo (a port-repo choice).
- The Rust port itself.
- Regenerating shell templates from the live repo wholesale (the skeleton is
  hand-built and small; align it, don't regenerate it).

## Constraints

- Behaviour preservation is the bar, verified the audit's way: synthetic fixture repos
  and `apply --dry-run`; never `DOTFILES` at a copy of the real repo (side finding F —
  apply writes absolute paths outside the repo). Where generated output must be
  compared, compare in separate freshly seeded fixture dirs and normalise absolute paths.
- Template rollout: `Runtfile.sh install()` syncs `$DOTFILES/.homebase/*/` into the
  embedded assets at build time. Finding 4/13 template edits must land in
  `packages/dotfiles/.homebase/<shell>` and the embedded copy stays consistent; per the
  agreed design, `shells`/`meta.shells` stay in the render payload so live repos keep
  rendering while templates update one at a time.
- Commit discipline: one commit per item, path-scoped (`git commit -- <paths>`); the
  working tree carries unrelated `packages/dotfiles` edits. Never stash inside a chain
  that can fail (side finding D). Message style: `homebase: <lowercase summary>`.
- Tests first where behaviour is testable; `walrus` and `zsh` are installed here, so the
  real-renderer template tests run locally.
- Work stays on `feat/module-shell-scope` (the branch already names finding 4's work);
  no worktree — the unrelated edits live in a sibling package and commits are by path.

## Approaches

- **Dependency order, refresh first (chosen):** A (skeleton + audit refresh) → 4 → 13
  (rides 4's template commit) → 6 → 14. The audit is the spec for everything else;
  refreshing it first means the findings are implemented against a true document, and
  3b's evidence lands in it while fresh.
- **Easy findings first (6, 14 before 4):** rejected — 4 is this branch's namesake and
  13 depends on it; deferring it risks another stale audit.
- **Skeleton fix by regenerating from the live repo:** rejected as overreach — the
  skeleton is a small hand-built starting point; aligning it with the bash skeleton and
  the live repo's `homebase.toml` shape is the smallest complete fix.
- **Finding 4 without the `matched_shells` data design (just dedupe the four template
  copies):** rejected — violates the agreed 2026-11-14 decision recorded in the audit.

## Items

### A1. zsh skeleton fix

- `skeletons/zsh/dotshell.toml` → `skeletons/zsh/homebase.toml`, mirroring the bash
  skeleton: `shells = ["zsh"]`, `shell_templates_dir = "@shell_templates/zsh"`, the
  walrus `[template_renderers]` line. Keys the live repo carries beyond these (version,
  follow_symlinks) are the builder's call — keep the skeleton minimal.
- The skeleton's zsh config files (`zshrc`, `zshenv`, `zshenv_wrapper`) hardcode
  `$HOME/.dotshell`; replace with the pointer-derived pattern from `f686dc8d`
  (`_p="$(cat "$HOME/.config/homebase/dotfiles" ...)"`, `:-` guard) so a fresh repo
  agrees with the pointer design.
- `cmdInit`'s `Short` ("Initialize new .dotshell directory") → homebase wording.
- SPEC §9.1: delete the stale "skeletons dir is empty" note; keep the SKIP-then-copy
  contract.
- Test: `init --shell zsh` into a fresh dir (isolated HOME so no pointer interferes),
  then a command that loads config succeeds (rc=0) — pins the skeleton/config agreement.

### A2. audit refresh

- Status section: mark 3b done with the verified evidence (bootstrap dispatch
  `4b0ee791`; init on a nonexistent dir creates the skeleton, rc=0; existing dir SKIPs
  per SPEC §9.1). Note the skeleton fix that closed the zsh half.
- Port map and finding 8's env contract: record pointer-first resolution
  (`ResolveRepoEnv`, pointer beats env, SPEC §4 step 2), the `use` command, and the
  apply gate ("run `homebase use` first"). These are interfaces the port must reproduce.
- Header date note: record the refresh.

### B. Finding 4 — `matched_shells` as data

Per the agreed decision in the audit (2026-11-14), unchanged:

- One Go helper emits per-row `matched_shells` (the shell names the row claims among
  the shells the script serves); `ALL` appears only when the script stands for every
  shell and the row claims every shell.
- Templates read literal membership (`{% if "bash" in m.matched_shells %}`,
  `if "ALL" in m.matched_shells` for an every-shell pass); `default(["ALL"])` drops
  from the shipped templates once they read the new field.
- `shells` and `meta.shells` stay in the payload (live repos keep rendering).
- `Profile.UnmatchedShells` deleted; the warning reads rows with empty
  `matched_shells` and keeps the module's own `shells` in the message.
- Templates land in `packages/dotfiles/.homebase/<shell>` and the embedded copy.
- Tests: the intersection cases — named-shell match, every-shell pass vs unmatched
  row, `ALL` sentinel emission, disabled-module rows — plus the warning message shape.

### C. Finding 13 — `rowsFor`, same template commit as B

- One `rowsFor(role, only, explicit) -> []*ModuleScript`; `TemplateParam.ModuleGroups`
  becomes a map or three named fields (builder's call); the parallel
  `descriptions[]`/`scriptRoles[]` arrays in `buildShellLoader` go.
- Meta-contract change only if the row shape changes — it must not; this is a Go-side
  reshaping riding B's template commit.

### D. Finding 6 — cut tidy's git surface

- One `git status --porcelain -z` pass plus one `git ls-files -z` answers "is this
  target known to git"; delete `gitStateLabel`, `gitWord`, `gitIgnoredPaths` (~90
  lines) and the XY label table. The `--fix` behaviour (`git rm --cached` on tracked
  targets, `.gitignore` addition) must not regress.
- The end-to-end tests (`runTidy`) carry the behaviour; adjust expectations for the
  simplified output wording. The test-local `runGit` duplicate gets renamed here
  (finding 14's nit, same files).

### E. Finding 14 — fold the cheap nits

Fix: `stripRendererExt` deterministic trim order (sorted extensions);
`shellTOML.go` `panic("load_profile template not found")` → error return;
`cli.go` `PersistentPreRunE` assigns `RunShell` only after `LoadShell` succeeds;
verify finding 14's `buildShellLoaders` re-apply nit still exists after finding 11's
`SetIgnoredModules` consolidation and remove it if so; the crypt overwrite-path escape
test (`HasPrefix(rel, ".")`) hardened if cheap.
Skip and record: `moduleRows` perf (O(modules × rows × 4)), stacklit removal,
`newModuleFileInfo` double-split if not cheap.

## Left to the builder

- Exact code shape per item; test placement and names.
- Skeleton `homebase.toml` key set beyond the three mirroring keys.
- `ModuleGroups` target shape in C (map vs named fields).
- Commit granularity inside an item (one commit per item is the floor, not the cap).

## Testing summary

- A1: init-then-load test (fresh dir, isolated HOME); bash skeleton untouched.
- B/C: template render tests with the real walrus where they already exist; new
  intersection/warning tests; byte-compare of generated loaders before/after on a
  fixture repo where the payload is unchanged (it is — additive field).
- D: existing `runTidy` end-to-end tests pass with the cut surface; `--fix` still
  removes tracked targets and adds gitignore entries.
- E: each nit gets its pinning test where behaviour is observable (panic→error path,
  RunShell ordering, trim order).
- Whole session: `go test ./...`, `go vet`, `staticcheck`, `gofmt` green; `homebase
  apply` on a fixture repo produces the same generated tree as before the session
  (normalised paths).