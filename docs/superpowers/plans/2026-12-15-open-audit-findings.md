# Open Audit Findings Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close the open findings of `RUST-PORT-AUDIT.md` (3b verify-and-mark, 4, 13, 6, 14), fix the stale zsh skeleton that breaks `init --shell zsh`, and refresh the audit so the Rust-port spec matches the tree.

**Architecture:** Doc-first (commit the design/plan, refresh the audit), then behavior changes test-first per finding. Finding 4 adds a per-row `matched_shells` payload field computed by one Go helper; templates read it as data instead of re-deriving the intersection in four spellings. Finding 13 is a Go-only reshape behind that payload. Finding 6 deletes tidy's git porcelain surface. Finding 14 folds the cheap nits.

**Tech Stack:** Go 1.27, cobra, go-toml/v2, test/walrus/zsh (installed: `walrus` at `~/.local/DOTFILES/bin/walrus`, `zsh` at `/usr/bin/zsh`). No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-15-open-audit-findings-design.md` (in this package; repo root is `/home/bbb/lab/homebase-repo`, package dir `packages/homebase`).

## Global Constraints

- Go 1.27 (`go.mod`); no new dependencies.
- `go test ./...`, `go vet ./...`, `staticcheck ./...`, `gofmt -l .` clean; `-race` on packages touched.
- Commits from repo root, path-scoped: `git commit -m "homebase: <lowercase summary>" -- <paths>`. Never stash inside a chain that can fail (audit side finding D). The working tree carries unrelated `packages/dotfiles` edits — commit by path only.
- Apply-equivalence checks only on synthetic fixture repos or `apply --dry-run`; never point `DOTFILES` at a copy of the real repo (audit side finding F).
- Template edits land in BOTH `internal/assets/_assets/shell_templates/` and `/home/bbb/lab/homebase-repo/packages/dotfiles/.homebase/` — `Runtfile.sh install()` syncs live → embedded at build time and would overwrite an embedded-only edit.
- `homebase_meta.json` key set changes only additively (`matched_shells`); the `modules --json` `moduleRoles` contract (always the four keys) is unchanged.
- Tests needing walrus/zsh follow the existing `exec.LookPath` skip convention (`cmd/templates_shells_test.go`).

## Review Focus

Input classes the spec implies whose failure would bite a user, each pinned by the named test in its owning task:

1. `init --shell fish` (unknown shell) must error cleanly naming the valid shells, not crash on an embedded-path miss — Task 2, `TestInitUnknownShellErrors`.
2. Explicit-module apply runs (`served = ["ALL"]`) must still apply every named module after the `matched_shells` switch — Task 4, ALL-served render test.
3. The unmatched-shell warning must keep its `module=shell,shell` entry shape and stay silent for modules naming unknown shells after `UnmatchedShells` is deleted — Task 4, warning tests.
4. `tidy --fix` must stay idempotent on already-ignored targets once `check-ignore` (and the `ignored` state) is gone — Task 6, `ensureLineInFile` dedupe test.
5. `homebase modules --json` output must be byte-stable across Tasks 4 and 5 — Task 5, golden-JSON equivalence test.

---

### Task 1: Commit the design doc and plan

**Files:**
- Create (already written, uncommitted): `docs/superpowers/specs/2026-12-15-open-audit-findings-design.md`, `docs/superpowers/plans/2026-12-15-open-audit-findings.md`

- [ ] **Step 1: Commit both docs, path-scoped**

```bash
cd /home/bbb/lab/homebase-repo
git add -- packages/homebase/docs/superpowers/specs/2026-12-15-open-audit-findings-design.md \
         packages/homebase/docs/superpowers/plans/2026-12-15-open-audit-findings.md
git commit -m "homebase: open-audit-findings design doc and implementation plan" -- \
  packages/homebase/docs/superpowers/specs/2026-12-15-open-audit-findings-design.md \
  packages/homebase/docs/superpowers/plans/2026-12-15-open-audit-findings.md
```

---

### Task 2: zsh skeleton fix + init hardening (audit 3b remainder)

**Files:**
- Rename: `internal/assets/_assets/skeletons/zsh/dotshell.toml` → `internal/assets/_assets/skeletons/zsh/homebase.toml` (`git mv`)
- Modify: `internal/assets/_assets/skeletons/zsh/zsh/config/zshenv` (line 6), `.../zshrc` (line 41), `.../zshenv_wrapper` (line 7)
- Modify: `cmd/cmdInit.go` (`Short`, shell validation)
- Modify: `SPEC.md` §9.1 (drop the stale "skeletons dir is empty" note)
- Test: `cmd/cmdInit_test.go`

**Interfaces:**
- Produces: a skeleton `homebase.toml` loadable by `config.NewHomebaseTOML`; `cmdInit` rejects shells other than `bash`/`zsh`.

- [ ] **Step 1: Write the failing tests**

In `cmd/cmdInit_test.go`, mirroring `TestBashSkeletonSelectsBash`:

```go
func TestZshSkeletonSelectsZsh(t *testing.T) {
    // copy skeletons/zsh via assets into t.TempDir()/repo
    // config.NewHomebaseTOML(dest) must succeed (today it fails: the file is dotshell.toml)
    // shells == ["zsh"]; shell_templates_dir == "@shell_templates/zsh";
    // TemplateRenderers[".j2"] contains "walrus render"
    // walk the skeleton tree: no file contains ".dotshell";
    // zsh/config/zshenv, zshrc and zshenv_wrapper contain "$HOME/.config/homebase/dotfiles"
}

func TestInitUnknownShellErrors(t *testing.T) {
    // cmdInit with --shell fish returns an error naming bash and zsh
}
```

- [ ] **Step 2: Run them, verify they fail**

Run: `go test ./cmd/ -run 'TestZshSkeleton|TestInitUnknownShell' -v`
Expected: FAIL (no `homebase.toml` in the zsh skeleton; unknown shell currently proceeds to an embed-path miss).

- [ ] **Step 3: Fix the skeleton config file**

`git mv` `dotshell.toml` → `homebase.toml`; content mirrors the bash skeleton with zsh values:

```toml
shells = ["zsh"]
shell_templates_dir = "@shell_templates/zsh"
[template_renderers]
".j2" = "walrus render --trust-path $HB_REPO_DIR {{TARGET}}={{SOURCE}}"
```

- [ ] **Step 4: Replace the three `$HOME/.dotshell` lines**

In `zshenv` (line 6), `zshrc` (line 41), `zshenv_wrapper` (line 7), replace the `DOTFILES` export with the pointer-derived pattern from commit `f686dc8d`:

```sh
_p="$(cat "$HOME/.config/homebase/dotfiles" 2>/dev/null || true)"
export DOTFILES="${_p:-$HOME/dotfiles}"
```

`zshenv_wrapper`'s unconditional export becomes the same guarded form.

- [ ] **Step 5: `cmdInit` wording + validation**

`Short` → `"Initialize a new dotfiles directory"`. In the run body, before `assets.Resolve`: if `skeleton` is not `bash` or `zsh`, return `fmt.Errorf("unknown shell %q: skeletons exist for bash, zsh", skeleton)`.

- [ ] **Step 6: SPEC §9.1**

Delete the paragraph "Note: the embedded skeletons dir is currently **empty** … ship skeletons." Keep the SKIP-then-copy contract.

- [ ] **Step 7: Run tests, full suite, lint**

Run: `go test ./cmd/ -run 'TestZshSkeleton|TestInitUnknownShell|TestBashSkeleton' -v` → PASS; `go test ./...`, `go vet ./cmd/`, `gofmt -l cmd internal` clean.
Manual re-check: fresh dir, isolated HOME (no pointer), `DOTFILES=<fresh>/repo /tmp/hb-audit init --shell zsh` then `info` → rc=0.

- [ ] **Step 8: Commit**

```bash
git add -- packages/homebase/internal/assets/_assets/skeletons packages/homebase/cmd/cmdInit.go \
         packages/homebase/cmd/cmdInit_test.go packages/homebase/SPEC.md
git commit -m "homebase: init zsh skeleton is a homebase repo it can read" -- <same paths>
```

---

### Task 3: Audit refresh (audit 3b + pointer/use staleness)

**Files:**
- Modify: `RUST-PORT-AUDIT.md` only.

- [ ] **Step 1: Mark 3b done in Status**

Record: implemented by `4b0ee791` (bootstrap dispatch, `NewBootstrap`, cli dispatch for `use`/`init`); verified 2026-12-15 — `init --shell zsh` on a nonexistent dir creates the skeleton (rc=0), an existing dir SKIPs per SPEC §9.1; the zsh skeleton's `dotshell.toml` (old codebase name) renamed to `homebase.toml` this session, closing the "repo init creates is unloadable" half.

- [ ] **Step 2: Record pointer-first resolution and `use`**

In the port map's `pkg/config` row and finding 8's env-contract text: repo resolution is pointer-first (`ResolveRepoEnv`: `~/.config/homebase/dotfiles` beats `HOMEBASE_VAR`/`$DOTFILES`, SPEC §4 step 2); `homebase use DIR` writes the pointer then applies; `apply` errors "run `homebase use` first" without a pointer; `use`/`init` run on bootstrap config. Port note: the port must reproduce pointer-first plus the apply gate.

- [ ] **Step 3: Pin finding 4's semantics in the audit**

Record the implemented helper semantics (Task 4): served contains `ALL` → `["ALL"]` for every row; row claims `ALL` → clone of served; otherwise the intersection in served order. Loader templates test two literals (`"ALL"` or the loader's shell); the apply pass tests non-empty. Note this refines the 2026-11-14 decision's wording, which idealized a single literal for the apply pass.

- [ ] **Step 4: Pin finding 13's no-contract-change**

Record that `ModuleGroups` keeps its `[]*ModuleGroup` JSON shape; `rowsFor` is Go-only, so no template commit is needed for it.

- [ ] **Step 5: Header note + commit**

Add an updated line for 2026-12-15 (refresh after the pointer/use work and 3b verification). Verify every claim against the tree before committing (re-grep, re-read).

```bash
git add -- packages/homebase/RUST-PORT-AUDIT.md
git commit -m "homebase: audit records pointer-first resolution and closes 3b" -- packages/homebase/RUST-PORT-AUDIT.md
```

---

### Task 4: Finding 4 — `matched_shells` as data

**Files:**
- Modify: `pkg/config/shells.go` (helper), `pkg/config/profile.go` (delete `UnmatchedShells`), `cmd/cmdApply.go` (field, emission, warning), templates ×6
- Test: `pkg/config/config_multi_shell_test.go` (helper table; replace `UnmatchedShells` assertions at 322-326), `pkg/config/profile_test.go` (replace `TestUnmatchedShells` 557-605), `cmd/templates_shells_test.go` (render tests), `cmd/cmdApply_test.go` (warning tests)

**Interfaces:**
- Consumes: `config.AllShells` ("ALL"), `Profile.Modules`, `Profile.UnknownShells`, `Configuration.SelectedShells()` (never returns `["ALL"]` — it expands `ALL` to known shells).
- Produces: `config.MatchedShells(rowShells, served []string) []string`; `ModuleScript.MatchedShells []string` with json tag `matched_shells`.

- [ ] **Step 1: Write the failing helper test**

Table test for `config.MatchedShells` in `pkg/config/config_multi_shell_test.go`:

| rowShells | served | want |
|---|---|---|
| `["ALL"]` | `["bash"]` | `["bash"]` |
| `["bash"]` | `["bash"]` | `["bash"]` |
| `["zsh"]` | `["bash"]` | `[]` |
| `["ALL"]` | `["ALL"]` | `["ALL"]` |
| `["zsh"]` | `["ALL"]` | `["ALL"]` |
| `["zsh","bash"]` | `["bash","zsh"]` | `["bash","zsh"]` (served order) |

Run: `go test ./pkg/config/ -run TestMatchedShells -v` → FAIL (undefined).

- [ ] **Step 2: Implement `MatchedShells` in `pkg/config/shells.go`**

```go
// MatchedShells returns the shell names rowShells claims among served: the
// shells this row contributes to a script serving `served`. A script serving
// ALL stands for every shell, so every row matches and the sentinel says why;
// a row claiming ALL matches every served shell; otherwise the intersection,
// in served order. Empty means the row belongs to no shell this script serves.
func MatchedShells(rowShells, served []string) []string
```

Behavior: `slices.Contains(served, AllShells)` → `[]string{AllShells}`; else `slices.Contains(rowShells, AllShells)` → `slices.Clone(served)`; else intersection filtering `served` by membership in `rowShells`. Run Step 1 test → PASS.

- [ ] **Step 3: Write the failing payload test**

In `cmd/cmdApply_test.go` (or `templates_shells_test.go`): marshal a `ModuleScript` and assert the JSON contains `"matched_shells"`. Run → FAIL (field missing).

- [ ] **Step 4: Add the field and emit it**

`ModuleScript` gains:

```go
// MatchedShells is the shell names this row claims among the shells the
// script it sits in serves: the decision the templates used to re-derive.
MatchedShells []string `json:"matched_shells"`
```

In `buildModulesApplyer`: move the `served` computation above the row builders; after building module and env rows, set `r.MatchedShells = config.MatchedShells(r.Shells, served)` for every row. In `buildShellLoader`: `served` is already computed first; set `MatchedShells` on each loader row the same way. Run Step 3 test → PASS.

- [ ] **Step 5: Write the failing template render tests**

Using `renderPayload` (walrus-backed) with rows built through the helper:
- zsh loader, served `["zsh"]`, rows allmod/bashonly/zshonly: allmod and zshonly present in the mods list, bashonly commented out.
- zsh loader, served `["ALL"]` (sentinel): all three present.
- apply profile, served `["zsh","bash"]`: module and env rows filtered by non-empty `matched_shells`.
These pin equivalence with the old predicate; they may pass before the template edit (old templates read `shells`/`meta.shells`) — that is the point: the render tests must pass identically before and after.

- [ ] **Step 6: Edit the six templates**

In BOTH trees (`internal/assets/_assets/shell_templates/` and `packages/dotfiles/.homebase/`):
- `zsh/load_profile.zsh.j2` (lines 59-60) and `bash/load_profile.bash.j2` (lines 61-62): replace the two predicate lines with one literal test — zsh: `{%- if "ALL" in m.matched_shells or "zsh" in m.matched_shells %}`, bash: same with `"bash"`. Drop the `{%- set shells = m.shells | default(["ALL"]) %}` line.
- `zsh/apply_profile.sh.j2` (bash shares this file): env row (line 136) → `{% if e.enabled and e.matched_shells %}`; module row (151-152) → `{%- if m.matched_shells %}`; explicit row (183-184) → `{%- if m.enabled and not m.explicit_apply and m.matched_shells %}`. Drop the `default(["ALL"])` set lines (136's `eshells`, 151, 183).
Keep `shells` and `meta.shells` in the payload (live repos keep rendering).

- [ ] **Step 7: Write the failing warning tests, then rewrite the warning**

Tests: a module tagged `["zsh"]` in a bash run produces `no shell this run builds serves these modules, so they are in no generated file: zshonly=zsh. Write "ALL" …` (message text unchanged); a module naming an unknown shell stays silent (UnknownShells reports it); a module claiming ALL never warns; `modules --json` unaffected.

Then replace the `cmd/cmdApply.go:225` block: iterate `ac.config.Profile.Modules`, compute `config.MatchedShells(module.Shells, ac.config.SelectedShells())`; a module is unmatched when the result is empty AND at least one of its shells is not in `Profile.UnknownShells`; entry format stays `module=shell,shell` (the module's own unserved wants, comma-joined). Delete `Profile.UnmatchedShells` (`pkg/config/profile.go:450`) and its tests (`profile_test.go:557-605`, `config_multi_shell_test.go:322-326`), replaced by the helper table.

- [ ] **Step 8: Full verification**

`go test ./...` (walrus/zsh present, template tests run), `go test -race ./cmd/ ./pkg/config/`, `go vet ./...`, `staticcheck ./...`, `gofmt -l .` clean. Equivalence: build pre-change and post-change binaries, run `apply --dry-run` on the same synthetic fixture repo, diff generated output with absolute paths normalised — identical.

- [ ] **Step 9: Commit (spans both packages)**

```bash
git add -- packages/homebase/cmd packages/homebase/pkg/config \
         packages/homebase/internal/assets/_assets/shell_templates \
         packages/dotfiles/.homebase
git commit -m "homebase: shell membership ships as per-row matched_shells" -- \
  packages/homebase/cmd packages/homebase/pkg/config \
  packages/homebase/internal/assets/_assets/shell_templates \
  packages/dotfiles/.homebase/zsh/load_profile.zsh.j2 \
  packages/dotfiles/.homebase/bash/load_profile.bash.j2 \
  packages/dotfiles/.homebase/zsh/apply_profile.sh.j2
```

---

### Task 5: Finding 13 — one `rowsFor` builds every row

**Files:**
- Modify: `cmd/cmdApply.go` only (`buildModulesApplyer`, `buildShellLoader`).
- Test: `cmd/cmdApply_test.go` (golden payload).

**Interfaces:**
- Consumes: Task 4's `config.MatchedShells`, `ModuleScript.MatchedShells`, `Profile.RoleScripts(role, explicitModules)`.
- Produces: `rowsFor(role config.Role, explicitModules []string) []*ModuleScript` — every row with Name/Script/Enabled/DisabledReason/ExplicitApply/Shells/Priority/MatchedShells filled (`ExplicitApply: row.ExplicitApply && explicitModules == nil`); disabled rows included (callers filter).

- [ ] **Step 0: Capture the golden payload**

Before refactoring, add a test that builds a `TemplateParam` through `buildShellLoader` and `buildModulesApplyer` on the existing fixture config and marshals it; commit the golden JSON as a testdata constant (or inline string). This pins Review Focus line 5.

- [ ] **Step 1: Implement `rowsFor`**

One function builds rows from `ac.config.Profile.RoleScripts(role, explicitModules)`, applying the MatchedShells emission from Task 4. `buildModulesApplyer` becomes `rowsFor(ApplyRole, flags.explicitModules)` + `rowsFor(EnvRole, nil)`; `buildShellLoader` loops `[]struct{role config.Role; description string}{...}` for the three loader roles, filtering `!row.Enabled` as today. `ModuleGroups` stays `[]*ModuleGroup` — no JSON contract change, no template commit.

- [ ] **Step 2: Run the golden test + full suite**

Run: `go test ./cmd/ -run TestTemplatePayload -v` → PASS (golden identical); `go test ./...` green; `-race ./cmd/`; vet/staticcheck/gofmt clean.

- [ ] **Step 3: Commit**

```bash
git add -- packages/homebase/cmd
git commit -m "homebase: one rowsFor builds every module script row" -- packages/homebase/cmd
```

---

### Task 6: Finding 6 — cut tidy's git surface

**Files:**
- Modify: `cmd/cmdTidy.go`, `cmd/cmdTidy_test.go`

**Interfaces:**
- Keeps: `gitToplevel`, `gitDirtyPaths` (one `git status --porcelain -z` pass), `gitTrackedPaths` (one `git ls-files -z` pass), `isIndexChange`, `runGit`.
- Deletes: `gitIgnoredPaths`, `gitStateLabel`, `gitWord` (~90 lines). `tidyTarget.state` reduces to `"committed"` / `"untracked"`.

- [ ] **Step 1: Verify `ensureLineInFile` dedupes**

Read `cmd/cmdTidy.go:229`; confirm it leaves an already-present line alone. If it does not, write a test pinning idempotency first (`fix` twice → one line) and fix it before cutting. This is Review Focus line 4.

- [ ] **Step 2: Update the end-to-end expectations (red)**

In `cmdTidy_test.go`: state column now shows `committed`/`untracked` only; an ignored target now reports as `untracked`; the hint count (`%d target(s) are not yet ignored`) counts every non-tracked target. Rename the test-local `runGit` duplicate to `runGitForTest` (finding 14's nit, same files). Run: `go test ./cmd/ -run TestTidy -v` → FAIL against current code.

- [ ] **Step 3: Cut**

`markStates`: drop the `check-ignore` pass and the ignored branch; `state = "committed"` when `tracked`, else `"untracked"`. `report`: `notIgnored` becomes every non-tracked target. `fix`: drop the `state == "ignored"` skip. Delete `gitIgnoredPaths`, `gitStateLabel`, `gitWord`. `--fix` behaviour (`git rm --cached` on `inIndex` targets, gitignore additions) must not regress — the runTidy end-to-end tests carry it.

- [ ] **Step 4: Full verification + commit**

`go test ./cmd/ -v` green; `go vet`, `staticcheck`, `gofmt` clean; `-race ./cmd/`.

```bash
git add -- packages/homebase/cmd
git commit -m "homebase: tidy answers git-known targets with two git passes" -- packages/homebase/cmd
```

---

### Task 7: Finding 14 — fold the cheap nits

**Files:**
- Modify: `cmd/util.go`, `pkg/config/shellTOML.go`, `cmd/cli.go`, `cmd/cmdCrypt.go` (harden only if the semantics are clear on reading), `cmd/cmdApply.go` (verify-and-remove if the re-apply still exists)
- Test: `cmd/util_test.go`, `pkg/config/shellTOML_test.go` (or existing NewShellTOML tests), `cmd/cli_test.go`, `cmd/cmdCrypt_test.go`

- [ ] **Step 1: `stripRendererExt` deterministic trim**

Sort extensions before `TrimSuffix` (`slices.Sorted(maps.Keys(renderers))` or build a sorted slice). Test: two configured extensions on one name trim in sorted order, stable across runs.

- [ ] **Step 2: `NewShellTOML` panics → errors**

`pkg/config/shellTOML.go:80,84`: both `panic(...)` become `fmt.Errorf` naming the shell dir and the missing role (`load_profile`/`apply_profile`). The function already returns `error`. Test: a `shell.toml` with no `load_profile` returns an error, not a panic.

- [ ] **Step 3: `PersistentPreRunE` ordering**

`cmd/cli.go:94`: move `cfg.RunShell = shellFlag` below the successful `cfg.LoadShell(shellFlag)` call. Test: a failed `LoadShell` (bad dialect) leaves `cfg.RunShell` empty and returns the error.

- [ ] **Step 4: Verify the `--ignore` re-apply nit**

Read `buildShellLoaders`/`buildShellLoader` for the audit's "re-applies `--ignore`" (old L510). Finding 11's `SetIgnoredModules` consolidation likely removed it; if gone, record in the audit (one line in Task 3's file if not yet committed, else a note in this commit message). If still present, remove it with a test pinning `--ignore` reaching every loader (an existing test, `TestIgnoreFlagCarriesToEveryLoader`, may already cover).

- [ ] **Step 5: Crypt escape test — judge on reading**

`cmd/cmdCrypt.go:297`: `strings.HasPrefix(rel, "..") || strings.HasPrefix(rel, ".")` also rejects legitimate dotfile targets. Read the caller context (line 50, the overwrite prompt). If the check guards path traversal, narrow it to a real escape (`rel == ".." || strings.HasPrefix(rel, "../")`) and pin both directions (dotfile allowed, traversal rejected). If the intent is unclear beyond the cheap fix, skip and record.

- [ ] **Step 6: Full verification + commit**

`go test ./...`, vet/staticcheck/gofmt clean.

```bash
git add -- packages/homebase/cmd packages/homebase/pkg/config
git commit -m "homebase: fold port nits (deterministic ext trim, no panics, RunShell ordering)" -- packages/homebase/cmd packages/homebase/pkg/config
```

---

## Done criteria

- Every task's tests green; `go test ./...`, `go vet`, `staticcheck`, `gofmt -l` clean at the end.
- `RUST-PORT-AUDIT.md`: findings 3b, 4, 6, 13, 14 marked done with evidence; pointer/use recorded; header refreshed.
- `init --shell zsh` produces a repo every command loads (verified manually with isolated HOME).
- `homebase apply --dry-run` output on a fixture repo identical before and after the session (paths normalised).
- Working tree left with only the unrelated `packages/dotfiles` edits it started with.