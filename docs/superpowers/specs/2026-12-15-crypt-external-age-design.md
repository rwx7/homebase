# Design: crypt as an external utility, defaulting to age

Date: 2026-12-15
Status: proposed

## Intent and why

`homebase crypt` does its crypto in-process (`pkg/cypher`, age scrypt) keyed by
the repo secret stored in homebase.toml. Refactor it so the actual
encrypt/decrypt work is delegated to an external command configured in
homebase.toml — mirroring how `template_renderers` externalizes rendering —
defaulting to the `age` CLI. The user is prompted for the passphrase at most
once per run.

This is a greenfield project: there are no existing repos or encrypted files to
protect, so no migration or fallback machinery is built, and the repo-secret
layer — whose only consumer was crypt — is removed.

## Goals

- crypt's three modes (encrypt in place, `--decrypt`, `--diff`) keep their
  current CLI surface and behavior.
- The encrypt/decrypt commands are configurable per mode, defaulting to `age`.
- At most one passphrase prompt per crypt invocation.
- The repo-secret layer is removed: the passphrase guards the identity file
  directly.

## Non-goals

- No changes to `diff_cmd` or shell templates.
- No multi-recipient support (self-encryption only).
- No migration machinery of any kind: no fallback, no repo walk, no
  `--migrate`.

## Anti-goals

- No passphrase in argv or in the external command's environment (visible via
  `ps`).
- No plaintext identity persisted on disk.
- The external tool must never prompt: if `age` prompts per invocation, the
  prompt-once guarantee is broken.

## Constraints

- The age CLI has no non-interactive passphrase input; the external tool must
  receive an identity file, never a passphrase.
- `filippo.io/age` is already a dependency; in-process work is limited to
  unlocking the identity and the legacy fallback.
- External invocation follows `renderExternal`'s quoting rule: shlex-split the
  command first, substitute placeholders second, so paths with spaces or quotes
  stay in one argv word.

## Approaches considered

1. **Passphrase-gated identity file (chosen).** The repo gains an age keypair.
   The identity file is stored encrypted with the user's passphrase. Homebase
   prompts once, unlocks the identity in-process, writes it to a 0600 temp file,
   and passes `{{IDENTITY}}`/`{{RECIPIENT}}` to the external command. The tool
   never prompts.
2. **Plaintext identity, no passphrase (rejected).** Zero prompts, least code,
   but drops the passphrase gate entirely — anyone with repo read access
   decrypts every file. Contradicts the current secret design.
3. **Hand the legacy repo secret to external age (rejected).** The age CLI
   cannot take a passphrase non-interactively, so the current key model cannot
   be given to an external tool cleanly.

## Decisions (my calls, flagged for review)

- **Key layout.** Per-repo keypair under `<repo>/.age/`: `identity.age` (the
  age identity file, itself encrypted with the passphrase via the existing scrypt
  path) and `identity.pub` (plaintext public key). Fixed paths, no config key —
  the external part is the command, not the key location.
- **Config shape.** A `[crypt]` table in homebase.toml with `encrypt` and
  `decrypt` command templates. Placeholders: `{{SOURCE}}`, `{{TARGET}}`,
  `{{IDENTITY}}`, `{{RECIPIENT}}`. Defaults:
  - `encrypt = "age --recipient {{RECIPIENT}} --output {{TARGET}} {{SOURCE}}"`
  - `decrypt = "age --decrypt --identity {{IDENTITY}} --output {{TARGET}} {{SOURCE}}"`
- **Prompt-once.** Homebase prompts once per run and caches the unlocked
  identity (same shape as `plainRepoSecret`), writes the plaintext identity to a
  0600 temp file removed on exit. Every crypt or diff invocation in the run
  reuses it.
- **Behavior change.** Encrypt no longer prompts: it needs only the recipient
  from `identity.pub`. Today's encrypt prompts via `GetPlainSecretInteractive`.
- **Bootstrap.** First crypt use with no `identity.age`: prompt passphrase once,
  generate an X25519 keypair, write `identity.pub` and the passphrase-encrypted
  `identity.age`.
- **Repo-secret layer removed (greenfield).** The `secret` field, `GetPlainSecretInteractive`,
  `SetSecretInteractive`, `changeRepoSecretInteractive`, and the Redacted masking
  of `Secret` are deleted. Crypt was their only consumer; the passphrase now
  guards `identity.age` directly.
- **`homebase set passphrase` is repurposed, not removed.** First run generates
  the keypair and encrypts the identity with the passphrase (the same bootstrap
  crypt triggers on first use). Later runs change the passphrase by
  re-encrypting `identity.age` — reusing the existing prompt-twice flow and
  passphrase rules (`cleanPassphrase`, `minPassphraseLength`).
- **`--decrypt` output.** The external decrypt writes to a temp `{{TARGET}}`;
  homebase prints the existing header and contents. Today's mode already buffers
  the whole file, so behavior is unchanged.

## Left to the builder

- `pkg/cypher`: identity helpers — keypair generation, parse the public key from
  an identity file. The scrypt encrypt/decrypt wrappers stay: `identity.age`
  itself is scrypt-encrypted with the passphrase, which is exactly what they do.
- `pkg/config`: delete the secret-layer functions and the `Secret` field; fix
  `Redacted`; keep the passphrase helpers (`cleanPassphrase`, `minPassphraseLength`,
  the prompt-twice flow) for identity bootstrap/change.
- `cmdSet.go`: repoint `set passphrase` at identity bootstrap/change.
- `cmdCrypt`: identity unlock + cache, temp-file lifecycle, external command
  invocation reusing `renderExternal`'s split/substitute logic (extract a shared
  helper or duplicate the small part).
- Tests: bootstrap, encrypt/decrypt round-trip through a fake external command,
  prompt-once (a fake command plus the identity cache proves no second prompt),
  passphrase change re-encrypts the identity.
- Docs: SPEC.md §13 rewritten for the identity model (the `secret` config-table
  row and the crypt section's secret steps go with it); the new homebase.toml
  keys documented where `template_renderers` is documented (bash skeleton).