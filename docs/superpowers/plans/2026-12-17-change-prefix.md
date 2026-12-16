# `homebase change-prefix` Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `homebase change-prefix <new>` that renames every homebase-known file in every module from the current leader to the new one, rewrites the `prefix` key, the `[priority]` keys, the `enabled_script` value, and in-file references, so the repo keeps working in one run.

**Architecture:** Pure read/compute helpers first (read the on-disk `shell.toml` prefixes, validate, enumerate the rename set), then the mutation (rename, token-replace, edit `prefix` lines), then the cobra command with `--dry-run` and a stale-reference warning scan. The enumeration mirrors discovery's own rules (immediate subdirs skipping `_`/`.`, role glob `<baseNoExt>*<ext>`) without running enable checks, so the command has no side effects beyond the rename.

**Tech Stack:** Go 1.27, cobra, go-toml/v2. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-17-change-prefix-design.md`

## Global Constraints

- Go 1.27 (`go.mod`); no new dependencies.
- `go test ./...`, `go vet ./...`, `gofmt -l .` clean.
- Commits path-scoped from repo root: `git add -- <paths> && git commit -m "homebase: <summary>" -- <paths>`. The working tree carries unrelated `Makefile`/`Runtfile.sh` edits — never commit them.
- Textual edits only: `shell.toml` and `_apply.toml` are edited in place, never re-marshaled, so comments and formatting survive (e.g. mango's `#enabled_script`).
- Never overwrite: a rename whose target path already exists fails the run.
- The new prefix must be non-empty, contain no `*`, `?`, `[`, and no `/`.
- Module enumeration mirrors discovery: immediate subdirs of the repo whose name does not start with `_` or `.`; a role file matches `<baseNoExt>*<ext>` where `base` is `ShellTOML.Spec(role).Out`.
- Only files discovery matches are renamed. Vendored `_`-prefixed files (`zsh/.antidote/...`), `.zwc` artifacts, and root-level `_`-prefixed entries are left alone.

## Review Focus

Input classes the spec implies whose failure would bite a user, each pinned by the named test in its owning task:

1. A `_`-prefixed file that is **not** a homebase script (vendored `zsh/.antidote/functions/_antidote`, a `.zwc` artifact) must not be renamed — only discovery-matched files change. Task 2, `TestEnumerateRenamesSkipsNonRoleFiles`.
2. Numbered variants and their `[priority]` keys must both move together (`_apply-00.sh` → `+apply-00.sh`, and `"_apply-00.sh" = 0` → `"+apply-00.sh" = 0`). Task 2 enumeration test + Task 3 `TestReplaceTokensUpdatesPriorityKeys`.
3. Token replacement must not corrupt a longer filename that contains a renamed one as a prefix (`_config.bash` must not be hit inside `_config.bashrc`). Task 3, `TestReplaceTokensBoundary`.
4. A rename whose target already exists must fail, not clobber. Task 3, `TestApplyRenamesRefusesCollision`.
5. Disagreeing prefixes across `shell.toml` files, or zero on-disk `shell.toml`, must error naming the shells. Task 1, `TestCurrentPrefixRejectsDisagreement` / `TestLoadShellDialectsErrorsWhenNone`.

---

### Task 1: Read and validate the prefixes

**Files:**
- Create: `cmd/cmdChangePrefix.go`
- Test: `cmd/cmdChangePrefix_test.go`

**Interfaces:**
- Consumes: `config.NewShellTOML(repoDir, shellDir string) (*config.ShellTOML, error)`, `config.ShellTOML.Prefix`, `config.ShellTOML.Dir()`.
- Produces:
  - `func loadShellDialects(templatesDir string) ([]*config.ShellTOML, error)` — one `*config.ShellTOML` per subdirectory of `templatesDir` that holds a `shell.toml`; errors when none exist.
  - `func currentPrefix(dialects []*config.ShellTOML) (string, error)` — the shared prefix; errors naming the disagreeing shells when they differ.
  - `func validateNewPrefix(newPrefix, currentPrefix string) error` — non-empty, no `*?[`, no `/`, different from current.

- [ ] **Step 1: Write the failing tests**

In `cmd/cmdChangePrefix_test.go`, table-driven tests over a temp templates dir built with `writeFile`:
- `TestLoadShellDialects`: two shell dirs (`zsh`, `bash`) each with a `shell.toml` carrying `prefix = "_"` → returns 2 dialects; a templates dir with no `shell.toml` → error.
- `TestCurrentPrefixRejectsDisagreement`: dialects with `_` and `+` → error naming both shells; all `_` → returns `_`.
- `TestValidateNewPrefix`: `""`, `"a*b"`, `"a?b"`, `"a[b"`, `"a/b"` all error; `"+"` with current `"_"` passes; `"_"` with current `"_"` errors (same).

Build the dialect fixtures with `config.NewShellTOML` against written `shell.toml` bodies that include `load_profile`/`apply_profile` (required by `NewShellTOML`).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./cmd/ -run 'TestLoadShellDialects|TestCurrentPrefix|TestValidateNewPrefix' -v`
Expected: FAIL — functions not defined.

- [ ] **Step 3: Implement the three functions in `cmd/cmdChangePrefix.go`**

`loadShellDialects` lists `templatesDir` subdirectories, keeps those with a `shell.toml`, and calls `config.NewShellTOML("", dir)` for each (repoDir `""` is fine since the dirs are absolute). `currentPrefix` collects `dialects[i].Prefix` and errors with the shell names when they are not all equal. `validateNewPrefix` checks the four rules. Use `strings.ContainsAny` for the metacharacter set.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./cmd/ -run 'TestLoadShellDialects|TestCurrentPrefix|TestValidateNewPrefix' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- cmd/cmdChangePrefix.go cmd/cmdChangePrefix_test.go
git commit -m "homebase: change-prefix prefix reading and validation" -- cmd/cmdChangePrefix.go cmd/cmdChangePrefix_test.go
```

---

### Task 2: Enumerate the rename set

**Files:**
- Modify: `cmd/cmdChangePrefix.go`
- Test: `cmd/cmdChangePrefix_test.go`

**Interfaces:**
- Consumes: Task 1's `[]*config.ShellTOML`; `config.ShellTOML.Roles()`, `config.ShellTOML.Spec(role)`, `config.NewApplyTOML(path)` and its `.EnabledScript`.
- Produces:
  - `type renamePlan struct { oldPath, newPath string }`
  - `func moduleDirs(repoDir string) []string` — immediate subdirs whose name does not start with `_` or `.`.
  - `func enumerateRenames(repoDir string, dialects []*config.ShellTOML, oldPrefix, newPrefix string) ([]renamePlan, error)` — every module file that must change name.

- [ ] **Step 1: Write the failing tests**

Fixture repo via `writeTestModule` + `writeFile`:
- `TestEnumerateRenamesRoles`: a module `m` with `_apply.sh`, `_apply-00.sh`, `_env.sh`, `_env-10.sh`, `_config.zsh`, `_completion.zsh`, `_apply.toml`; dialects for zsh (`config.zsh`, `completion.zsh`) and bash (`config.bash`, `completion.bash`). Assert the rename set contains each `_`-prefixed role file mapped to its `+` name, and `_apply.toml` → `+apply.toml`.
- `TestEnumerateRenamesSkipsNonRoleFiles`: a module holding `_antidote` (no role extension), `_config.zsh.zwc`, and a plain `notes.txt` → none of these appear in the rename set.
- `TestEnumerateRenamesEnabledScript`: a module whose `_apply.toml` has `enabled_script = "_enabled.sh"` and a matching `_enabled.sh` file → `_enabled.sh` → `+enabled.sh` is in the set. A module whose `enabled_script` does not start with the old prefix → not renamed.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./cmd/ -run 'TestEnumerateRenames' -v`
Expected: FAIL — `renamePlan`, `moduleDirs`, `enumerateRenames` not defined.

- [ ] **Step 3: Implement in `cmd/cmdChangePrefix.go`**

`moduleDirs` reads `repoDir`, keeps subdirs whose first byte is not `_` or `.`. `enumerateRenames` for each module dir: list entries once; build the deduped role base names from every dialect's `Spec(role).Out` for `role` in `Roles()`; for each base, `ext := filepath.Ext(base)`, pattern `strings.TrimSuffix(base, ext) + "*" + ext`, and `path.Match` each entry, skipping directories; `newPath = newPrefix + name[len(oldPrefix):]`. Separately, collect the apply-toml base names from each dialect's `Spec(config.ApplyRole).TOML` and rename that exact file when present. Then parse the module's apply toml with `config.NewApplyTOML`; if `EnabledScript`'s base name starts with `oldPrefix`, rename that file (preserving any subdirectory) and add it to the set. Dedup by `oldPath`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./cmd/ -run 'TestEnumerateRenames' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- cmd/cmdChangePrefix.go cmd/cmdChangePrefix_test.go
git commit -m "homebase: change-prefix rename enumeration" -- cmd/cmdChangePrefix.go cmd/cmdChangePrefix_test.go
```

---

### Task 3: Apply renames, replace tokens, edit the prefix lines

**Files:**
- Modify: `cmd/cmdChangePrefix.go`
- Test: `cmd/cmdChangePrefix_test.go`

**Interfaces:**
- Consumes: Task 2's `[]renamePlan` and `moduleDirs`.
- Produces:
  - `func applyRenames(renames []renamePlan) error` — `os.Rename` each, failing when the target exists.
  - `func renameTokens(renames []renamePlan) map[string]string` — `filepath.Base(oldPath)` → `filepath.Base(newPath)`.
  - `func replaceTokensInModules(repoDir string, tokens map[string]string) error` — replace each token in every regular text file directly inside a module dir.
  - `func updateShellPrefixes(dialects []*config.ShellTOML, newPrefix string) error` — rewrite the `prefix` line in each on-disk `shell.toml`.

- [ ] **Step 1: Write the failing tests**

- `TestApplyRenamesRefusesCollision`: two plans whose `newPath` already exists → error, and neither source is moved.
- `TestApplyRenamesMoves`: sources become targets, sources gone.
- `TestReplaceTokensBoundary`: a module file containing `_config.bashrc` and `_apply-100.sh` alongside `_config.bash` and `_apply-10.sh` → only the exact tokens change; the longer names are untouched. Tokens are applied longest-first.
- `TestReplaceTokensUpdatesPriorityKeys`: an `_apply.toml` with `"_apply-10.sh" = 10` and `enabled_script = "_enabled.sh"` → both become `+` names; surrounding comments survive.
- `TestReplaceTokensSkipsBinary`: a file containing a NUL byte is left byte-for-byte unchanged.
- `TestUpdateShellPrefixes`: a `shell.toml` with `prefix = "_"` and comments → value becomes `+`, comments intact; a `shell.toml` with no `prefix` key → `prefix = "<new>"` appended.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./cmd/ -run 'TestApplyRenames|TestReplaceTokens|TestUpdateShellPrefixes' -v`
Expected: FAIL — functions not defined.

- [ ] **Step 3: Implement in `cmd/cmdChangePrefix.go`**

`applyRenames` stats each target and errors if it exists, else `os.Rename`. `renameTokens` maps basenames. `replaceTokensInModules` walks `moduleDirs(repoDir)`, and for each immediate regular file reads it; skips files containing `\x00`; sorts tokens longest-first; replaces each token only where the surrounding characters are not filename characters (`[A-Za-z0-9._-]`) or are start/end of file; writes back only when changed. `updateShellPrefixes` reads each `dialects[i].Dir()/shell.toml`, replaces the value on the line matching `^\s*prefix\s*=\s*"..."` with the new prefix, or appends `prefix = "<new>"` when no such line exists; preserves all other lines.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./cmd/ -run 'TestApplyRenames|TestReplaceTokens|TestUpdateShellPrefixes' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- cmd/cmdChangePrefix.go cmd/cmdChangePrefix_test.go
git commit -m "homebase: change-prefix rename, token and prefix application" -- cmd/cmdChangePrefix.go cmd/cmdChangePrefix_test.go
```

---

### Task 4: Command, dry-run, warnings, registration

**Files:**
- Modify: `cmd/cmdChangePrefix.go`
- Modify: `cmd/cli.go` (register the command)
- Test: `cmd/cmdChangePrefix_test.go`

**Interfaces:**
- Consumes: Tasks 1–3 functions; `config.Configuration` (`RepoDir`, `TemplatesDir`).
- Produces:
  - `func scanStaleRefs(repoDir string, tokens map[string]string) []string` — repo-root regular files plus files nested in module dirs (skipping `.git`, `.generated`, dot-dirs) that still contain a token; returns `path: token` lines.
  - `func newChangePrefixCmd(parent *cobra.Command, cfg *config.Configuration) error`.

- [ ] **Step 1: Write the failing integration test**

In `cmd/cmdChangePrefix_test.go`, build a repo with `newMultiShellConfig(t, "zsh", "bash")`, add a module `m` with `_env.sh`, `_apply-00.sh`, `_apply.toml` (`[priority]` `"_apply-00.sh" = 0`, `enabled_script = "_enabled.sh"`), and `_enabled.sh` (content `exit 0`, so the discovery check's enable run passes); add a root `bootstrap.sh` sourcing `_env.sh`. Run `cliCommand([]string{"change-prefix", "+"}, cfg)` under `captureStdout`. Assert:
- Files renamed on disk (`+env.sh`, `+apply-00.sh`, `+apply.toml`, `+enabled.sh` exist; `_` versions gone).
- `+apply.toml` content has `"+apply-00.sh" = 0` and `enabled_script = "+enabled.sh"`.
- Both `.homebase/{zsh,bash}/shell.toml` now carry `prefix = "+"`.
- Output lists the renames and warns about `bootstrap.sh`.
- `--dry-run` leaves every file unchanged.

Discovery check: re-read the dialect with `config.NewShellTOML(repo, filepath.Join(repo, ".homebase", "zsh"))`, build `config.NewProfile(shell, repo, 0, []string{"zsh","bash"})`, and assert module `m`'s env/apply scripts carry the `+` names.

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./cmd/ -run 'TestChangePrefix' -v`
Expected: FAIL — unknown command `change-prefix`.

- [ ] **Step 3: Implement `cmd/cmdChangePrefix.go` and register it**

`newChangePrefixCmd` defines `Use: "change-prefix <new-prefix>"`, a `--dry-run` bool flag, and `Args: cobra.ExactArgs(1)`. `runE` order: `loadShellDialects(cfg.TemplatesDir)` → `currentPrefix` → `validateNewPrefix(arg, current)` → build dialects → `enumerateRenames` → `renameTokens` → if `--dry-run`, print the planned renames, token edits, prefix edits and `scanStaleRefs` warnings and return; else `applyRenames`, `replaceTokensInModules`, `updateShellPrefixes`, print each rename/edit old → new plus a count line, print `scanStaleRefs` warnings, list root-level entries whose name starts with the old prefix as left alone, and end with a hint to run `homebase apply`. Register `newChangePrefixCmd` in the `registerSubCommands` list in `cmd/cli.go`.

`scanStaleRefs` walks repo-root regular files and, for each `moduleDirs` entry, nested files skipping any path segment that is `.git`, `.generated`, or starts with `.`; reports `path: token` for each token found.

- [ ] **Step 4: Run the test to verify it passes**

Run: `go test ./cmd/ -run 'TestChangePrefix' -v`
Expected: PASS.

- [ ] **Step 5: Run the full suite and commit**

Run: `go test ./... && go vet ./... && gofmt -l .`
Expected: all pass, no gofmt output.

```bash
git add -- cmd/cmdChangePrefix.go cmd/cmdChangePrefix_test.go cmd/cli.go
git commit -m "homebase: change-prefix command" -- cmd/cmdChangePrefix.go cmd/cmdChangePrefix_test.go cmd/cli.go
```

---

### Task 5: Manual verification on a copy of `$DOTFILES`

**Files:** none (verification only; the real repo is never touched).

- [ ] **Step 1: Copy the repo to a temp dir and isolate the environment**

```bash
TMP="$(mktemp -d)"
cp -a "$DOTFILES" "$TMP/dotfiles"
export HOME="$TMP/home"          # pointer file lives under HOME; a temp HOME hides the real pointer
mkdir -p "$HOME"
export DOTFILES="$TMP/dotfiles"
```

- [ ] **Step 2: Dry run, confirm nothing changes**

```bash
cd /home/bbb/lab/homebase
go run . change-prefix '+' --dry-run
```
Expected: prints the rename plan and warnings; `find "$DOTFILES" -name '_*.sh'` still lists the `_` files.

- [ ] **Step 3: Run for real and verify**

```bash
go run . change-prefix '+'
grep -h '^prefix' "$DOTFILES/.homebase/zsh/shell.toml" "$DOTFILES/.homebase/bash/shell.toml"   # both prefix = "+"
find "$DOTFILES" -name '+env.sh' -o -name '+apply.sh' | head                                   # renamed files exist
grep -rn '"_apply-' "$DOTFILES"/*/_apply.toml 2>/dev/null | head                               # no stale priority keys
go run . modules | head -30                                                                     # discovery still finds the modules
```
Expected: prefixes are `+`, `+`-prefixed files exist, no stale `_`-prefixed priority keys, `modules` lists the modules with `+` scripts.

- [ ] **Step 4: Restore the environment and clean up**

```bash
unset DOTFILES HOME
rm -rf "$TMP"
```

The real `$DOTFILES` and its pointer are untouched throughout.

## Done criteria

- `homebase change-prefix '+'` renames every discovery-matched module file, rewrites both `shell.toml` prefixes, the `[priority]` keys, the `enabled_script` value, and in-file references, and warns about untouched references like `bootstrap.sh`.
- `--dry-run` changes nothing.
- Non-role `_`-prefixed files, `.zwc` artifacts, and root-level `_` entries are left alone.
- `go test ./...`, `go vet ./...`, `gofmt -l .` clean.
- Verified on a temp copy of the real `$DOTFILES` with `homebase modules` still discovering every module.