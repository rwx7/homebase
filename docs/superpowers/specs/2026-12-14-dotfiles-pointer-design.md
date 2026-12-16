# Design: dotfiles dir pointer (`homebase use` / `homebase apply`)

## Intent

Switching the active dotfiles repo today means `DOTFILES=DIR homebase apply`, which
conflates two operations — *which dir to use* and *sync from it* — and gets clobbered:
`~/.bashenv` / `~/.zshenv` unconditionally `export DOTFILES=<hardcoded path>`, and those
rc files are sourced by homebase's non-interactive child shells (`BASH_ENV`, `.zshenv`),
so the override is overwritten and the one-shot apply runs against the old repo.

Introduce a pointer file as the single source of truth for the active dotfiles dir, and
split the two operations into `homebase use` (choose) and `homebase apply` (sync).

## Goals

- A pointer file records the active dotfiles dir and is the source of truth.
- `homebase use DIR` writes the pointer and then applies — one command switches dirs.
- `homebase apply` syncs from the pointer; errors when the pointer is missing/empty.
- Shell rc files derive `DOTFILES` from the pointer, so new shells and homebase child
  scripts agree with the pointer.
- Dropping the `DOTFILES=DIR` env override ends the use/apply conflation and the
  rc-clobber leakage.

## Non-goals

- Fresh-box deployment of the refactored rc files (`~/.zshenv`, `~/.bashenv`) is a
  separate task — out of scope here.
- No change to template resolution inside a repo beyond the existing embedded fallback.
- `HOMEBASE_VAR` naming stays as-is; only the *value source* (the pointer) changes.

## Decisions (approved)

- **Pointer path:** `~/.config/homebase/dotfiles` (XDG). Holds the absolute path of the
  active dotfiles dir.
- **Default dir:** `$HOME/dotfiles` everywhere — the rc fallback and `config.RepoDirDefault`
  both use it. `.dotfiles` is hidden from file managers, so the visible dir wins.
  `RepoDirDefault` changes `~/.dotfiles` → `~/dotfiles` to match.
- **`use` = set + apply:** `homebase use DIR` writes the pointer, then applies. One
  command to switch dirs.
- **`apply` guard:** missing or empty pointer → error "run `homebase use` first". Fail
  fast; never apply against an unset/blank dir.
- **rc line:**
  ```sh
  _p="$(cat "$HOME/.config/homebase/dotfiles" 2>/dev/null || true)"
  export DOTFILES="${_p:-$HOME/dotfiles}"
  ```
  Pointer authoritative; the `:-default` guards a missing/zero-byte pointer so a fresh
  box never exports an empty `DOTFILES`. Verified in both bash and zsh.
- **Drop the env override:** `DOTFILES=DIR homebase apply` is removed as a workflow; the
  pointer is the only way to change the dir. An explicit `DOTFILES` env no longer wins.
- **`.homebase` absent → embedded:** if the target dir lacks `.homebase` (TemplatesDir),
  template resolution falls back to the embedded `shell_templates` (existing `config.go`
  behavior), so a bare repo keeps working. `use` does not refuse.
- **Why pointer, not rc rewrite:** `use` writes one small file; the rc files stay
  untouched after the one-time install; revert is editing/deleting the pointer;
  homebase never regex-edits shell config. Precedence falls out: pointer > fallback.

## How it fits the existing code

- `.homebase` is `config.TemplatesDir` — per-shell template dirs inside the repo.
- Embedded fallback already exists: `internal/assets` (`//go:embed all:_assets`) plus the
  `config.go` "embedded templates so bare repos keep working" ladder. Reuse, don
  reimplement.
- `DOTFILES` is `HOMEBASE_VAR` (default `DOTFILES`). The pointer replaces the *hardcoded*
  rc export that fed it.
- `config.RepoDirDefault` is currently `~/.dotfiles`; it changes to `~/dotfiles` to match
  the rc default (ripple tracked below).

## Open points / left to the builder

- **RepoDirDefault change ripple:** switching it to `~/dotfiles` also touches
  `pkg/config/envcontract_test.go:114` (asserts `~/.dotfiles`), `SPEC.md`, and `README.md`.
  Update all three alongside the code change.
- **`use` with a missing DIR:** decide whether `use DIR` errors when DIR does not exist,
  or creates a skeleton (ties into the `init` skeleton idea).
- **`apply` source of truth:** whether `apply` reads the pointer file directly or relies
  on `DOTFILES` env set by the rc. Pick one; the "error if pointer missing" guard implies
  `apply` reads the pointer file.
- **Absolute path:** `use ~/x` must expand `~` before writing the pointer.
- **rc template files:** which `zshenv`/`bashenv` templates carry the new line, and the
  one-time install that writes them (separate task).

## Constraints

- Pointer read must tolerate a missing/zero-byte file (`|| true`, `:-` guard).
- No new dependencies.
- Existing embedded-template fallback is reused, not reimplemented.

## Testing

- `use` writes the pointer with an absolute path; a second `use` overwrites it.
- `apply` with no pointer errors with the "run `homebase use` first" message.
- rc line: pointer set → `DOTFILES`=pointer; pointer missing/empty → `DOTFILES`=default;
  checked in both bash and zsh.
- `.homebase` absent → templates resolve from embedded (bare repo still applies).