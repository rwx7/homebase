# homebase

homebase is a CLI to manage your dotfiles and shell. It is an amalgamation of
the ideas from

- pragmatic dotfile management (copy vs symlink per file, per module)
- stow-style symlinking
- shell profiles from working in ssh terminals and desktops

Features

- module-based dotfiles: each module applies itself (binaries, rendered
  templates, symlinks) and loads itself into your shell (env, config,
  completion)
- plain generated bash/zsh scripts — no runtime dependency once generated
- prioritized loading via `[priority]` slots in `_apply.toml`
- `.j2` templates (walrus/minijinja) rendered by external renderer commands
- passphrase-protected file encryption (age)

## Concurrency

homebase holds an exclusive `flock` on `$DOTFILES/.homebase.lock` for the whole
run and says so — with the holder's PID — when a second instance starts while one
is active. The kernel releases the lock when the holder exits, crash or no, so a
stale lock file never blocks a run and homebase never signals another process. The
refused second run exits 1, so it cannot overwrite the first run's generated files.
The one command that runs unlocked is `homebase apply --toml`, the child side of
the apply-pass IPC: it applies a single module and never touches another run's
generated files.

## Commands

| command                        | description                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| ------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `init [--shell bash\|zsh]`     | Initialize a new dotfiles directory from an embedded skeleton.                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `add-to MODULE FILE [file...]` | Copy file(s) into a module (creating it if needed) and register them as `[link]` entries in `_apply.toml`. A newly created module also gets its `_apply.sh`. `--scripts {apply,env,config,comp}` additionally creates the named module load scripts; `--scripts enabled` also creates the enable check and records `enabled_script` in `_apply.toml`. `--as ALIAS` renames the source within the module (`.` = module root); a single source with a trailing slash (`dir/`) is added at the module root, rsync-style.                                                                              |
| `apply [module...]`            | Run the apply step for all modules, or only the named modules.                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `templatize FILE`              | Convert a module file into a template (extension from `templatize_ext`, default `.j2`), add a `[render]` entry to `_apply.toml` and inject `homebase apply --toml .` into the module's `_apply.sh`.                                                                                                                                                                                                                                                                                               |
| `crypt FILE`                   | Encrypt a module file (see Encryption). `-d`/`--decrypt` decrypts to stdout; `--diff` diffs the decrypted file against the plain one.                                                                                                                                                                                                                                                                                                                                                             |
| `tidy [module...]`             | Print the targets of a module's `_apply.toml` (the left hand side key of each `render`/`copy`/`link` entry) that git already knows about — committed or staged — with a note that they are auto-created by `homebase apply` and should not be added to git. Keys outside the repo (e.g. `~/.zshrc`) are skipped. `--fix` idempotently adds the targets to the module's `.gitignore` and removes tracked targets from the git index (`git rm --cached`), since `apply` regenerates them. |
| `set passphrase`               | Set or change the repository passphrase (prompted, must be ≥ 16 chars).                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `info`                         | Print environment and configuration. `try` is an identical dev-only command.                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `modules --json`               | Print the resolved module profile as JSON: which modules are on, why a disabled one is off, each module's own normalized `shells` list (`["ALL"]` when it named none), and the shells this run builds output for at the top level. Read-only: it never writes, renders or applies anything. |

Global flags: `--debug`, `--shell SHELL` (run one shell's templates and narrow
the run to that shell), `--templates-dir DIR`. Without
`--shell`, the templates a run reads are the `shell_templates_dir` of
`homebase.toml` when it names one outright, else `HOMEBASE_TEMPLATES_DIR/<shell>`
(default container `.homebase`), else the templates built into homebase — and
`<shell>` is the first entry of `homebase.toml shells`, else `default_shell`, else
every shell homebase has templates for, else `bash`. `$SHELL` decides nothing: the
same command has to produce the same output from a zsh session, a bash session and
a cron job. `--shell ALL` (any case) says do not narrow this run, and it never asks
for templates for a shell called `ALL`. `--shell '*'` is an error — a bare `*` is
expanded by your own shell before homebase sees it, so the spelling for every shell
is `ALL`. A shell name homebase has no templates for is an error naming the shells
that do exist, and the same error greets a `shells` or `default_shell` entry that
names none of them.

### apply flags

| flag                         | description                                                                                                 |
| ---------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `--dry-run`                  | Print generated scripts instead of running them.                                                            |
| `--toml`                     | Apply only the current directory's `_apply.toml`. Intended to be called from within a module's `_apply.sh`. |
| `--ignore MODULE`            | Switch a module off for this run. It only ever turns modules off; enabling is automatic.                     |
| `-e, --env KEY=VALUE`        | Set an environment variable for the apply scripts. Repeatable; the last value for a key wins.               |

`homebase apply -e HB_MODE=bootstrap` runs the apply pass with `HB_MODE` set to
`bootstrap` in the generated profile and every module apply script it runs. The
profile still defaults `HB_MODE` to `apply` when the flag does not name it.

## Configuration

### Environment

- `HOMEBASE_VAR` — name of the env var pointing at the repo (default `DOTFILES`).
- `$DOTFILES` (or whatever `HOMEBASE_VAR` names) — path to your dotfiles repo (default `~/dotfiles`). The pointer file (`~/.config/homebase/dotfiles`, written by `homebase use`) is the source of truth when present.

### homebase.toml

Lives at the repo root. Recognized keys:

| key                   | description                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| --------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `version`             | config version                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `shell_templates_dir` | directory (in repo) holding `shell.toml`, used as-is; overrides `HOMEBASE_TEMPLATES_DIR` (default `.homebase`, one subdir per shell). Naming one directory outright declares one dialect and one body, so such a repo is one module apply pass whatever `shells` says (see Which shells a module belongs to). |
| `shells`              | list of shells a run builds apply and load output for, in generation order. One apply writes one loader per shell, each in its own directory under `generated_dir`; `ALL` means every shell homebase has templates for, and a shell named twice is generated once. An empty list is an error, and so are a blank entry, a bare `*` and an entry holding a path separator — the same shapes a module's `shells` list is refused for. A name homebase has no templates for is allowed and fails the run that reaches it, naming the shells which do exist. The first entry also names the dialect the run's module apply pass reads, unless `--shell` or `shell_templates_dir` settles it, so order is not cosmetic. `--shell` narrows one run to a single shell. One apply pass applies every module it serves whatever shell it belongs to, so this key never stops installing another shell's module by accident; which modules land in the output is each module's own `shells` key (see Which shells a module belongs to). |
| `default_shell`       | the shell a run resolves to when neither `--shell` nor `shells` names one. It is read only when `shells` is empty, so a repo that lists shells never reaches it. Unset means `bash`; the same shape rules apply, and an unknown name fails the run naming the shells which do exist. |
| `follow_symlinks`     | when adding files, copy the real file instead of the symlink                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `secret`              | repo secret, encrypted with your passphrase                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `diff_cmd`            | diff command template used by `crypt --diff` (default `git diff --no-index --color {{ .file1 }} {{ .file2 }}`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `templatize_ext`      | template extension used by `templatize` (default `.j2`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `default_file_priority` | slot (int) a module file sorts at when its module has no `[priority]` entry for it (default `99`); `0` is a slot, not an unset marker |
| `template_renderers`  | map of template extension → external render command, e.g. `".j2" = "walrus render --trust-path $HB_REPO_DIR {{TARGET}}={{SOURCE}}"`; `{{SOURCE}}`/`{{TARGET}}` are replaced with absolute paths (the result is read back from `{{TARGET}}`). The command is split into program and arguments with POSIX quoting rules, not run through a shell, and each placeholder is substituted into the single argument it was written in, so a path containing a space stays one argument and the placeholders need no quoting (`cp "{{SOURCE}}" "{{TARGET}}"` works too, and two placeholders in one word stay in it). The load/apply profile renders write their data to `<generated_dir>/homebase_meta.json` and set `HB_GENERATED_DIR` (absolute, the generated dir) and `HB_REPO_DIR` (absolute, the resolved dotfiles repo) on the renderer, so templates load data via `{% set meta = "$HB_GENERATED_DIR/homebase_meta.json" \| x_parse %}` and can use `$HB_REPO_DIR` directly; renders without data (module`_apply.toml` render tasks) read that meta and never overwrite it. Source extensions not listed cause an error. |

### shell.toml

Lives in the selected template dir (see the `shell_templates_dir` and
`HOMEBASE_TEMPLATES_DIR` rows above: default `.homebase/<shell>`). It names the
load/apply profile templates and
the per-module script templates (`module_templates`: `apply`, `completion`,
`config`, `env`, `enabled_script`), the `prefix` for homebase files (typically
`_`), and the commands used to execute scripts (`exec_file_format`,
`exec_string_format`). Each `module_templates` value is `output=source` (or
just `source`, whose base name becomes the output name); a source whose
extension is configured in `template_renderers` is rendered, any other is
copied verbatim.

`module_templates.enabled_script` names the template `add-to --scripts enabled`
copies (`_enabled.sh` with the usual prefix). It is only the file to scaffold:
discovery never reads it, because a module names its own enable script in
`_apply.toml`.

## Modules

A module is a subdirectory of the repo that applies and/or loads itself.
Homebase scripts inside a module carry the configured prefix (usually `_`):

| file              | purpose                                                                           |
| ----------------- | --------------------------------------------------------------------------------- |
| `_apply.sh`       | imperative apply step (install binaries, call `homebase apply --toml .`, ...)     |
| `_apply.toml`     | declarative apply: `[render]`, `[copy]`, `[link]` maps of dest → src        |
| `_env.sh`         | environment variables (PATH, ...)                                                 |
| `_config.<ext>`   | shell configuration                                                               |
| `_completion.<ext>` | shell completion                                                                |
| `shells` (in `_apply.toml`) | which shells this module belongs to (see below); absent means every shell |

The config and completion roles are dialect-specific, so they carry the shell's
own extension: `_config.zsh` and `_completion.zsh` for zsh, `_config.bash` and
`_completion.bash` for bash. `apply`, `env` and `enabled` stay `.sh`, because
homebase runs them itself through the module's apply dialect.

`_apply.sh` and `_apply.toml` may appear together; both run. Any role may hold
more than one file, and every file gets its slot from the module's own
`[priority]` table, not from its name (see Priorities).

### Which shells a module belongs to

A module that only makes sense in one shell's world says so in `_apply.toml`:

```toml
shells = ["zsh"]   # belongs to zsh and to nothing else
shells = ["ALL"]   # every shell homebase can build output for -- the same thing
                   # as leaving the key out, and the value homebase stores for it
```

No Go code decides whether a module belongs to this run. The loader and the module
apply pass ask one question of each row, in the template:

```jinja
{%- if "ALL" in shells or "ALL" in meta.shells or shells | select("in", meta.shells) | list | length %}
```

`meta.shells` is the list that one file stands for — the single shell a loader is
named for, or every shell a module apply pass deduped — and `shells` is the
module's own list, normalized once at discovery, so an untagged module says
`["ALL"]` everywhere it is read. Shell names match exactly: `zsh` never matches
`ZSH`, and `fish` never matches `fishrc`.

Worked example, from a two-shell repo (`shells = ['zsh', 'bash']`) with a module
named `bashonly` that declares `shells = ["bash"]` and owns an `_env.sh`:

- `homebase --shell zsh apply --dry-run` warns once —
  `WARN no shell this run builds serves these modules, so they are in no generated file: bashonly=bash. Write "ALL" in a module's shells to mean every shell, or name a shell this run builds (shells = [zsh]).` —
  then comments the module out of both files it is writing:
  `# skipped bashonly: shells bash, this loader serves zsh` in the loader,
  `# skipped bashonly: shells bash, this pass serves zsh` in the apply pass. Its
  `_env.sh` stays out of the concatenated env file.
- `homebase --shell bash apply --dry-run` takes it: `cat bashonly/_env.sh >
  "$DOTFILES/.generated/env"`, and its apply script is called.
- `homebase modules --json` reports `"shells": ["bash"]` for it whatever shell you
  ask about, plus the run's own list at the top level. It states the data and never
  grades it: comparing the two is the reader's one-line `jq`.
- `homebase --shell zsh apply bashonly` applies it anyway — naming a module is you
  asking for it, and the pass written for named modules stands for every shell —
  while the zsh loader still comments it out. Applying a bash module from a zsh run
  does not make it load in zsh.

One module apply pass per apply output name, not one per shell. The shipped zsh and
bash dialects deliberately share `apply = "apply.sh=../zsh/module/apply.sh"` and
`apply_profile = "../zsh/apply_profile.sh.j2"`, so a run with
`shells = ['zsh', 'bash']` writes one pass and that pass applies the `bashonly`
module; `shells = ['zsh']` or `--shell zsh` is what takes it out. A future dialect
whose apply body needs a different interpreter has to give that slot a different
output name as well (`apply = "apply.fish=module/apply.sh"`), or its modules would
be applied by another shell's pass under the wrong interpreter.

`shells = []`, a bare `*` entry, a blank entry and an entry holding a path separator
are errors at discovery, on a disabled module too — one repo is synced onto
machines that do and do not have a given shell, and reading "no entries" as
"belongs nowhere" would uninstall a module over a stray comma. A shell homebase has
no templates for is legal: it parses, and `homebase apply` says so once
(`WARN no shell templates for fish: modules declaring it load in no run this
homebase can build: fishy=fish`), because such a module is invisible in every run
this homebase can build.

### Priorities

Load order is metadata. A module says which slot each of its files claims in
its own `_apply.toml`:

```toml
[priority]
"_env-10.sh" = 10   # a leading dash in the name is part of the name, not a number
"_env.sh" = 900     # after the repo default
```

Keys are exact file names including prefix and extension, so a file is anything
you can name. Files sort ascending by `(slot, lowercased path)` across modules,
so one module's file sits inside another module's, and a file with no entry
sorts at `default_file_priority` (`homebase.toml`, default `99`).

A `[priority]` key that names nothing real — a missing file, the module's own
`_apply.toml`, or a path outside the module dir — is an error at discovery even
on a disabled module, so a typo says so before it can hide something.

A number in a file name means nothing: `[priority]` is the only source of a
slot, so `_env-10.sh` sorts at `99` unless the table says `10`.

## Applying

`homebase apply` renders and runs `apply_profile_<os>.sh`; `_apply.toml` files
are applied in order render → copy → link. Running `homebase apply`
also regenerates the shell loader (below). Generated scripts are written to
`.generated/` in the repo.

Run `homebase apply` whenever any of these change:

- `_apply.toml` or `_apply.sh` files
- a module's `[priority]` entries
- modules were added or removed
- freshly cloned/pulled repo

`homebase apply` runs the generated script with a minimal environment (PATH
reset to defaults, only `HOMEBASE_VAR`/repo set) and hands it two pipes: the
request pipe as FD 3 and the ack pipe as FD 4. `homebase apply --toml .` inside a
module writes one JSON line to FD 3 and waits for the parent's single-line reply
on FD 4, so the module's `_apply.toml` is applied by the parent — synchronously,
in sequence, before the next module's apply script starts — and the passphrase
stays in the parent's memory rather than in an env var or argv. Running
`homebase apply --toml` outside an apply pass applies the module directly. Those
fds exist only while an apply pass runs; no other command opens a pipe or an fd
in the range 3-9.

Some module apply steps take a long time. Set `explicit_apply = true` in a
module's `_apply.toml` to only apply it when named explicitly:

```sh
homebase apply long_running_module
```

## Loading Modules in Your Shell

`homebase apply` writes one loader per shell in `shells`, each in its own
directory under `.generated/`. Source the one for the shell you use from its rc
file:

```sh
source $DOTFILES/.generated/zsh/load_profile_linux.zsh    # os is the Go GOOS, e.g. linux, darwin
source $DOTFILES/.generated/bash/load_profile_linux.bash
```

The bash loader is meant to be *sourced*, not executed: it changes no shell
options, leaves `IFS` alone and puts the working directory back where it found
it.

It loads all modules in three phases:

1. all `_env.sh`, in slot order
2. all `_config.<ext>`, in slot order
3. all `_completion.<ext>`, in slot order

## Enabling and disabling modules

Enabling is automatic: a module is on unless it says otherwise. What answers
the question, in order:

1. `enabled = false` in `_apply.toml` — the whole answer, and no script runs.
2. `enabled_script = "_enabled.sh"` in `_apply.toml` — homebase runs that
   script through the module's apply dialect and reads only its exit code:
   **exit 0 means enabled**. What it
   prints is thrown away, and a script that cannot run at all is disabled with
   its error rather than silently enabled.
3. `homebase apply --ignore MODULE` switches named modules off for that run.
   It can never turn one on.
4. A module with no homebase scripts and no `_apply.toml` does nothing, for a
   reason.

```toml
# _apply.toml: a module that needs a tool it may not have
enabled_script = "_enabled.sh"
```

```bash
# _enabled.sh: the check itself. exit 0 means "run this module".
command -v age >/dev/null || exit 1
```

`homebase modules --json` reports the resolved answer for every module: the
`disabled_reason` of the ones that are off, and `script_shadowed` when an
`enabled` key sits above an `enabled_script` that is therefore not running.

Nothing in a module's file names enables or disables it — a name like
`_ignore` or `_ignore.sh` is an ordinary file, kept as data and never read.

## Encryption

`homebase crypt FILE` encrypts a module file with your passphrase (age +
scrypt), writing `FILE.age` (committed) and adding the plain file to the
module's `.gitignore`.

Set the repository passphrase once with `homebase set passphrase`. The
passphrase itself is never stored; only a passphrase-encrypted repo secret
lives in `homebase.toml`. Nothing decrypts during `apply`: read an encrypted
file with `homebase crypt FILE -d`, or diff it with `--diff`.

## Templates

Templates are rendered by the external command configured for their
extension in `template_renderers` — walrus with minijinja syntax, `.j2` by
convention. A source extension without a configured renderer is an error.
Renders that carry data write it to a `homebase_meta.json` in the directory
they generate into — `HB_GENERATED_DIR`, which is the shared generated dir for
the apply profile and one shell's own dir while that shell's loader is rendered
— for templates to load with
`{% set meta = "$HB_GENERATED_DIR/homebase_meta.json" | x_parse %}`;
`HB_GENERATED_DIR` and `HB_REPO_DIR` are set on the renderer.
`homebase templatize` converts a plain module file into a template.

The apply and load payloads carry `module_groups` (rows of `name`, `script`,
`enabled`, `disabled_reason`, `explicit_apply`, `shells` and `priority` — the slot
that ordered the row, so the ordering is readable in the file), `env_modules` (the env
rows, decided by the apply template rather than pre-filtered by Go), `shells`
(the list that one file stands for, which a row's own `shells` is tested
against), `default_file_priority` (the slot a file with no `[priority]` entry sorts
at, so a template can state the number it actually used), `homebase_var`,
`repo_dir` and `generated_dir`. Every key is snake_case and is spelled by a tag
in the payload structs, so the document does not depend on how the code names
its fields. `homebase modules --json` (§Commands) spells the same facts in the
same case; the two documents differ in shape — a discovery view with `scripts`
keyed by role and a `slot` number, against one pass's row list with a `priority`
number — so a `jq` filter compares them by name, not by case.

## TODO

- [ ] profiles (selecting a subset of modules per shell)
- [ ] shell completion for homebase itself
