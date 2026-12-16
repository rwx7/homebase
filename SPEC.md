# homebase — Porting Specification

This document is a behavioral specification of the Go implementation of
homebase, written so the utility can be reimplemented in Rust. It describes
what the program does, in what order, with what exact values and messages.
Where behavior is accidental (a bug or a dead flag), it is listed in the
"Quirks" section so the port can make a deliberate choice to preserve or fix
it.

Reference implementation: `packages/homebase` in this monorepo.

> **Outdated:** this porting spec predates the external-renderer refactor
> (`9874bd3`). Sections describing `homebase render`, `.tmpl` files, Go
> `text/template`, and the built-in template engine are historical. Use
> `README.md` for current behavior.

---

## 1. Purpose

homebase is a CLI that manages a dotfiles repository. The repo is a directory
of **modules**; each module can *apply* itself (install binaries, render
templates, symlink files into `$HOME`) and *load* itself into the shell (env
variables, zsh config, completion). Applying and loading are driven by
generated shell scripts, so the running shell has no dependency on the
homebase binary except for one IPC call during `apply`.

The utility has two faces:

- **Engine**: discovers modules, renders templates, writes generated scripts,
  executes them.
- **Authoring tool**: `add-to`, `templatize`, `crypt` mutate module contents
  and their `_apply.toml` so that files/templates/encryption are registered.

## 2. Terminology

| term | meaning |
| ---- | ------- |
| repo | the dotfiles directory, `$DOTFILES` by default |
| module | an immediate subdirectory of the repo containing homebase scripts |
| homebase script | a file in a module with the configured prefix, e.g. `_apply.sh`, `_env.sh` |
| prefix | string prepended to homebase file names (from `shell.toml`), typically `_` |
| apply step | run the module's `_apply.sh` and/or `_apply.toml` |
| load step | source the module's `_env.sh`, `_config.<ext>`, `_completion.<ext>` |
| generated dir | `$REPO/.generated/`, holding `apply_profile_*`, `env` and `homebase_meta.json` for the apply pass, plus one subdirectory per shell holding that shell's `load_profile_*` and its own `homebase_meta.json` |

## 3. Process lifecycle and concurrency

### 3.1 Startup

1. Parse `os.Args[1:]`.
2. Take the instance lock (§3.2/§3.3) at `$<repo>/.homebase.lock`, unless the
   first two arguments are `apply --toml` (§3.2): open the
   file `0644`, `flock(fd, LOCK_EX|LOCK_NB)`, and on success truncate and write
   the PID (decimal, no newline) into the file, then hold the descriptor for the
   whole run — never remove the file. On `EWOULDBLOCK`: print
   `Another homebase instance is running` plus, when the file names one,
   ` (PID <n>)`, then
   `The lock clears by itself when that process exits.` and exit 1. Any other
   open error: print `Could not take the homebase lock at <path>: <err>` and
   exit 1.
   - Truncating only after the lock is held is load-bearing: truncating on open
     erases the running holder's PID before the attempt, and the refusal message
     loses the PID it promises. Test:
     `TestAcquireLockLeavesTheHoldersPIDReadable`.
   - Lock path: `$<HOMEBASE_VAR-or-DOTFILES>/.homebase.lock`, resolving the repo
     dir the same way as §4 (one reader, `config.ResolveRepoEnv`: variable named
     by `HOMEBASE_VAR`, default name `DOTFILES`, default path `~/dotfiles`).
     If that yields no existing directory, homebase runs **unlocked** rather than
     dying on an empty path — the missing repo is §4 step 4's error to report, and
     locking there would only report it later and less clearly. The lock never
     creates the repo
     directory: creating it turned a typo into a stray empty directory and made
     the run fail reading `homebase.toml` inside it instead of reporting step 4.
     Test: `TestLockDoesNotCreateAMissingRepo`.
3. Initialize logging: `slog` at debug level with a pretty terminal handler.
4. Start a status-printer goroutine consuming a channel of status packets
   (§14), install it as the global printer, `defer` close.
5. Load configuration (§5). Any error: log `Error loading configuration` and
   exit 1.
6. Execute the CLI. Any command error: exit 1 (usage suppressed). Any
   uncaught error from `Run`: log `Unexpected error` and exit 1.

Exit codes are 0 on success, 1 on every failure path.

### 3.2 Lock purpose

Prevents two homebase processes from running against the same repo at once, so
a second run cannot overwrite the first one's generated files. The lock is held
by the kernel for the lifetime of the descriptor, so it is released on exit,
crash or no — there is no stale-lock state to clear and no repair command.
homebase never signals another process: a run that cannot take the lock reports
the holder's PID and exits 1.

`homebase apply --toml` runs **without** the lock. It is the child side of the
apply-pass IPC (§10.3) and applies one module's `_apply.toml`, never another
run's generated files, so it has nothing to contend for. In the normal case it
never starts at all, because the generated apply profile's `homebase()` wrapper
answers the call over FD 3; the exemption is what still works when a module names
the binary instead of the shell function (`/usr/local/bin/homebase apply --toml .`,
or through `command`/`env`/`sudo`) — inside a live apply pass that process would
otherwise meet its parent's lock, exit 1, and fail the module under `set -e`.
Test: `TestSkipLockArgs`.

### 3.3 Lock file contents

The file is a diagnostic, not the lock: it holds the holder's decimal PID and no
newline, so a refused run can name the process. Its contents are never parsed
and a stale PID (recycled, or a process that is not homebase) has no effect on
anything. There is no flag that kills anything; the former `--kill-others` was
removed with this scheme.

## 4. Environment and path resolution

Resolved once at startup, by one reader (`config.ResolveRepoEnv` and
`Configuration.Init`), in this order:

1. `HOMEBASE_VAR` = env `HOMEBASE_VAR`, default `DOTFILES`.
2. `RepoDir` = the pointer file (`~/.config/homebase/dotfiles`) when present,
   else env value of `HOMEBASE_VAR`, default `~/dotfiles` (leading `~`
   expanded), made absolute. The pointer is the source of truth.
3. `HOME` = env `HOME`, else the OS user home dir (`util.Home()`). No home from
   either is an error naming the fix (`cannot determine your home directory: set
   HOME in the environment`), not a panic in a package init: a crontab or systemd
   session can start with no `HOME` at all.
4. `RepoDir` must exist as a directory, else the error
   `repo directory does not exist: DOTFILES=<path> (set DOTFILES to your dotfiles
   repo, or HOMEBASE_VAR to name a different variable that holds it)`
   and exit 1.
5. The environment is then re-set for the processes this run execs: `HOME` = the
   resolved home, `HOMEBASE_VAR` = the resolved variable name, and that variable =
   the resolved absolute `RepoDir`.

Step 5 is load-bearing, not tidiness. The generated loader, every module's apply
script and any configured template renderer are separate processes, and the
environment is the only channel to them. The published values are the resolved
ones because a child resolves a relative path against its own working directory:
a run with `DOTFILES=..` used to hand `$DOTFILES=..` to the renderer, and three
templates reading `$DOTFILES/colors.toml` were refused as path-trust violations.

No package `init()` reads or writes the environment, and no package-level
snapshot of `$DOTFILES` survives: `assets.ReadFile` takes the repo dir as a
parameter (a relative path with no repo dir is an error, not a read of the working
directory), and `NewShellTOML` takes one too. The lock resolves through the same
reader, so the lock and the run cannot land on different repos.

Path helpers used throughout (port these exactly):

- `Home()`: env `HOME`, else the OS lookup; `""` when neither exists. Read per
  call rather than at package init, so `~` expands against the same home the run
  publishes to its children.
- `Untildify(p)`: replace a leading `~/` (or `~\`) with `Home()`. With no home to
  expand against, the path is returned unchanged: substituting an empty string
  would turn `~/x` into `/x`, a different file in a different directory.
- `Tildify(p)`: replace a `Home()` prefix with `~`; a no-op when there is no home.
- `BaseNoExt(p)`: basename minus last extension (`foo/bar.txt` → `bar`).
- `InsertOSName(p)`: insert `_<GOOS>` before the final extension
  (`load_profile.zsh` → `load_profile_linux.zsh`; GOOS ∈ linux/darwin/…).
- `Shorten(p)`: path relative to cwd if possible, else tildified.

## 5. Configuration

### 5.1 `homebase.toml` (repo root, required)

TOML; missing file is a fatal config error. Unknown keys and unknown
tables do **not** fail the load: each one is named on a `WARN:` line on **stderr**,
with its line number, then ignored (`pkg/config/unknownkeys.go`, which reflects the
struct's `toml:` tags to know what counts as a setting). They are not silent because a
dropped key no one mentions is indistinguishable from a setting that kept working, and
stderr because `homebase modules --json` must stay a clean document. `apply.toml` is the
strict one (§11). Keys:

| key | type | default | meaning |
| --- | --- | --- | --- |
| `version` | string | — | config version, informational |
| `shell_templates_dir` | string | — | repo-relative dir containing `shell.toml`, used as-is (no per-shell subdir); `@` selects the embedded tree. Overrides the `HOMEBASE_TEMPLATES_DIR` layout (§5.2) |
| `shells` | list of strings | — | shell template dirs a run builds apply and load output for, in generation order: one apply writes one loader per shell under `<generated_dir>/<shell>`. `ALL` (any case) expands in place to every shell homebase has templates for, and a shell named twice is generated once. An empty list is a config error, not a value (§8.1), and so are a blank entry, a bare `*` and an entry holding a path separator — the same shapes a module's list is refused for. A name homebase has no templates for stays legal: it is the loader for that shell that fails, naming the shells which do exist (§5.2). The first entry also names the dialect the run's module apply pass reads (§5.2) unless `--shell` or `shell_templates_dir` settles it. Which modules land in that output is each module's own `shells` key (§6, §8.1): one apply pass applies every module it serves, whatever shell it belongs to, so a run cannot stop installing another shell's module by accident |
| `default_shell` | string | unset, meaning `bash` (`config.FallbackShellName`) | the shell a run resolves to when neither `--shell` nor `shells` names one (§5.2). It is read only when `shells` is empty, so a repo that lists shells never reaches it. Same shape rules as `shells`; an unknown name fails the run, naming the shells which do exist |
| `follow_symlinks` | bool | false (zero value) | `add-to` copies the symlink target's real content instead of the link |
| `secret` | string | — | base64url-encoded age-armored repo secret (§13) |
| `diff_cmd` | string | none — if unset, `crypt --diff` errors `diff_cmd not set in homebase.toml` (the `default:` struct tag is inert, see §5.3) | shell command template for `crypt --diff` |
| `templatize_ext` | string | `.j2` (`config.DefaultTemplatizeExt`, applied in code) | extension `templatize` appends |
| `default_file_priority` | int | `99` | load slot a module file sorts at when its module's `_apply.toml` has no `[priority]` entry for it. `0` is a slot, not a unset marker. |
| `generated_dir` | string | `.generated` (`config.DefaultGeneratedDir`, applied in code) |
  repo-relative dir homebase writes generated output into; every generated path in §12 sits under it |
| `template_renderers` | table of strings | empty | template extension -> external render command, keyed by the
  extension that selects it. The command may contain `{{SOURCE}}` and `{{TARGET}}`, replaced with the absolute
  source and target paths — each placeholder is substituted into the one argument it was written in, after the
  command is POSIX-split, so a spaced path stays one argument and the placeholders need no quoting (§10.4);
  the render phase consults it (§10), and an extension in this table is stripped from
  the output file name (`x.zsh.j2` renders to `x.zsh`) |

`Save()` rewrites the entire file via TOML marshal (comments regenerated).

### 5.2 `shell.toml` (in the selected template dir, required)

Which template directory is in play, in order:

1. `--shell <name>` for this run: `$HOMEBASE_TEMPLATES_DIR/<name>`, falling back
   to the embedded `@shell_templates/<name>` when that dir has no `shell.toml`.
   `--shell ALL` (any case) selects no shell at all: it says *do not narrow this
   run*, so the rest of the ladder stands and nothing is ever asked to load
   templates for a shell called `ALL`. A template directory actually named `ALL`
   is reachable through `shell_templates_dir` instead.
   `--shell '*'` is refused — `--shell "*" is a glob, not a shell: use --shell ALL
   for every shell` — because a bare `*` is expanded by the caller's shell before
   homebase starts, so a `*` that reached homebase cannot be told from a typo.
   Names match exactly and case-sensitively: a name homebase has no `shell.toml`
   for is an error that names the shells that do exist.
2. `homebase.toml: shell_templates_dir`, used as-is (no per-shell subdir);
   `@` selects the embedded tree. Naming one directory outright declares one
   dialect and one body, so such a repo gets one apply pass whatever its `shells`
   list says (§10.1).
3. `$HOMEBASE_TEMPLATES_DIR/<shell>` — default container `.homebase`, relative to
   the repo — then the embedded `@shell_templates/<shell>`. `<shell>` is, in
   order: the first entry of `homebase.toml shells` (§5.1, once `ALL` has expanded
   and duplicates collapsed); then `homebase.toml default_shell`; then every shell
   homebase has templates for; then `bash` (`config.FallbackShellName`). Nothing is
   skipped over for this ladder any more: a resolved name homebase has no
   `shell.toml` for fails the run with
   `no shell templates for "ksh"; homebase has templates for bash, zsh, and ALL
   means every one of them`, whether it came from `default_shell`, from the first
   entry of `shells`, or from `--shell`. A later entry of `shells` that exists
   nowhere fails when that loader is reached, after the earlier shells have been
   written — one bad entry costs the run, not the shells before it.
   `$SHELL` decides nothing, anywhere: the same command has to generate the same
   output from a zsh session, a bash session and a cron job, and a login shell is
   not something a repo can configure the way `shells` and `default_shell` are.
   `init` (§9.1) takes its own `--shell` for the skeleton it copies and consults
   none of this.

A repo that keeps its own templates therefore lives in `.homebase/<shell>` and
needs no config key. Those copies read the same payload as the embedded ones
(§16.2).
Read either from the embedded FS (path prefixed `@`) or from the repo at
`$REPO/<template dir>/shell.toml`. Unknown keys are named and ignored here too, one
level deeper: `[module_templates]` has a fixed shape in Go, so a sub-key homebase stopped
reading is reported while `apply`/`config`/… are not. Keys:

| key | type | default | meaning |
| --- | --- | --- | --- |
| `load_profile` | string | — | template that generates the shell loader (required, panic if empty) |
| `apply_profile` | string | — | template that generates the apply script (required, panic if empty) |
| `module_templates.apply` | string | — | template for a module's apply script. Its **output name** is the dedup key that decides how many module apply passes one run writes (§10.1): two dialects whose apply slot lands in the same file name share one pass. A future shell whose apply body needs a different interpreter must therefore give the slot a different output name as well (`apply = "apply.fish=module/apply.fish"`), or its modules get applied by another shell's pass under the wrong interpreter. `apply_file_format` is not consulted for this — the output name is the whole question |
| `module_templates.completion` | string | — | template for `_completion.<ext>` (the shell's own extension: `.zsh`, `.bash`) |
| `module_templates.config` | string | — | template for `_config.<ext>` (the shell's own extension: `.zsh`, `.bash`) |
| `module_templates.env` | string | — | template for `_env.sh` |
| `module_templates.enabled_script` | string | — | template `add-to` copies for a module's enable check (`_enabled.sh` with the standard prefix). It only names a file to scaffold: it never drives discovery and nothing reads it at discovery. |
| `prefix` | string | zero value `""` | prefix for all homebase file names, e.g. `_` |
| `apply_file_format` | string | `/usr/bin/env bash %s` (applied in code) |
  the command used to run a module's script file on the apply side: the apply pass, `apply --toml`, and the
  enable check all use it (§8, §10). It belongs to the apply dialect, and it is not what the generated loader
  uses to read a module file |
| `exec_file_format` | string | zero value `""` | printf format to execute a script file |
| `exec_string_format` | string | zero value `""` | printf format to execute a shell string |

### 5.3 Note on struct `default:` tags

The Go structs carry `default:"..."` struct tags (e.g. `diff_cmd` → `git diff --no-index --color {{ .file1 }} {{ .file2 }}`, `exec_file_format` → `/usr/bin/env bash %s`), but go-toml v2 **does not process `default` tags** — they are inert comments. Effective defaults are Go zero values unless a code-level default exists (`templatize_ext` is set to `.tmpl` in code; `envDefault` tags on `HOMEBASE_VAR`/`DEBUG` are processed by caarlos0/env, §4). The reference repo's `shell.toml` therefore supplies every `shell.toml` key explicitly. The port should decide whether to honor the documented defaults.

Derived names (all `prefix`-prefixed unless noted):

- apply base: `prefix + basename(module_templates.apply)` → e.g. `_apply.sh`
- apply toml base: `prefix + BaseNoExt(module_templates.apply) + ".toml"` → `_apply.toml`
- role bases (env/config/completion/apply): `prefix + basename(...)` →
  `_env.sh`, `_config.bash`/`_config.zsh`, `_completion.bash`/`_completion.zsh`,
  `_apply.sh`. Discovery is per shell: a bash template dir never matches a
  module's `_config.zsh`, and a zsh template dir never matches `_config.bash`
- enable script base: `prefix + basename(module_templates.enabled_script)` →
  `_enabled.sh`, the default `enabled_script` value a module names in its
  `_apply.toml`

Discovery never looks for a file a module did not name.

## 6. Module model

A module is a directory directly under `$REPO`. Discovery
(`NewProfile(shell, repoDir, defaultPriority)`) walks it once per dialect — the
dialect's role file names differ (`_config.zsh` against `_config.bash`), and one
dialect never matches the other's file:

1. List entries of `$REPO`; keep directories only.
2. Drop any name starting with `_` or `.` — never a module.
3. Per directory, read `_apply.toml` first: it holds the module's enable
   answer (`enabled`, `enabled_script`), the shells it belongs to (`shells`,
   §8.1) and the `[priority]` table that says which slot each of its files
   claims (§7, §8). A key naming a file must stay inside the module dir: only a
   plain file name is legal (§7.3). The `shells` list is validated here too,
   and its own bad shapes error (§8.1).
4. Normalize its `shells` list once, here, and store that (§8.1): an absent key
   becomes `["ALL"]`, so every later reader — the template, `modules`, the
   warning pass — answers one question of the same value. Nothing here decides
   whether the module belongs to this run; its rows are always kept (§8.1).
5. Per directory, collect the files of each of the four roles (apply, env,
   config, completion) by the role's base name; every file takes its slot from
   `[priority]` or the repo default. Any number of files is allowed, and
   nothing in a file name decides its slot.
6. If a module has none of apply/env/config/completion scripts and no
   `_apply.toml`, it is disabled with reason
   `module does not contain any homebase scripts`.
7. Validate the metadata before the module is switched on — a disabled module
   reports its typos too (§7). A repo is one synced tree, so a mistake is a
   mistake whatever shell is reading it today.

`_apply.sh` and `_apply.toml` may coexist in one module: the toml is applied
via the script (which must call `homebase apply --toml .`); a toml without a
sibling script is applied directly by the generated apply script, as that
toml's single apply row at the repo default slot.

## 7. Prioritization

Load order is metadata, never a file name. A module lists its own slots in
`_apply.toml`:

```toml
[priority]
"_env-10.sh" = 10    # a leading dash in the name is part of the name, not a number
"_notes.md" = 5      # the same rule: any file name, quoted, claims a slot
"_env.sh" = 900      # after the repo default
```

- Keys are exact module file names, including prefix and extension; the value
  is the slot. A file with no entry sorts at `default_file_priority` from
  `homebase.toml` (`99` when unset).
- Sort ascending by `(slot, lowercase path)` across modules, so one module's
  file is ordered inside the other module's, and a tie breaks by path.
- A `-NNN` suffix in a file name is **inert**: `[priority]` is the only source
  of a slot, and a number in a file name is just a number.
- Every key is validated at discovery, in this order, each error naming the
  offending key:
  1. a key that names no discovered file (and is not the module's own
     `_apply.toml`) → the file does not exist;
  2. a key equal to the apply toml base → a toml gets its slot from an apply
     script that runs `homebase apply --toml .`; there is no slot for the toml;
  3. a key that is not a plain file name inside the module (`filepath.Base(key)`
     or the key itself) → outside the module.

## 8. Enable rules

What answers the enable question, in precedence order:

1. `enabled` in `_apply.toml` (`true` / `false`). When present it is the whole
   answer and **no script runs**; `enabled = false` reports the reason
   `enabled = false in _apply.toml`.
2. Otherwise `enabled_script` in `_apply.toml`: run the named module file
   through the apply dialect (`apply_file_format`) with the working directory
   at the module dir, throwing away its stdout and stderr. **Exit code 0 means
   enabled** — what a non-zero exit says here is "this module does not run",
   never "skip it". A non-zero exit
   reports `enabled_script exited <code>`, and a script that cannot run at all
   reports `enabled_script failed: <error>`; neither is ever silently enabled.
3. `homebase apply --ignore MODULE` / `--ignore` switches modules off after
   discovery, outranking both, with reason `explicitly ignored by user`. It is
   a flag that only ever turns things off; there is no way to name an enabled
   module through it.
4. A module with no role scripts and no `_apply.toml` is disabled with reason
   `module does not contain any homebase scripts`.

Nothing in a module's file names enables or disables it: `_apply.toml` does.
A name like `_ignore` or `_ignore.sh` is an ordinary file — kept as data, never
read, never warned about.

### 8.1 The module `shells` key: which shells a module belongs to

A module says where it lives in `_apply.toml`:

```toml
shells = ["zsh"]   # this module belongs to zsh, and to nothing else
shells = ["ALL"]   # every shell homebase can build output for; "ALL" is
                   # case-insensitive and anywhere in a list it makes the whole
                   # list every shell. An absent key means the same thing.
```

Discovery normalizes the list once (§6.4) and every consumer reads that value:
`["ALL"]` means every shell, any other list means exactly those shells, in the
order written, duplicates collapsed. A consumer may therefore test the first
element, and a template asks one question of it. Shell names match **exactly**:
`zsh` does not match `ZSH`, and `fish` does not match `fishrc`.

Nothing in Go decides membership. The include test lives in the shipped
templates (§16.1, §16.2), applied to every row of every group and to the env
list:

```jinja
{%- set shells = m.shells | default(["ALL"]) %}
{%- if "ALL" in shells or "ALL" in meta.shells or shells | select("in", meta.shells) | list | length %}
```

`meta.shells` is the list this one file stands for — the one shell a loader is
named for, or every shell the run builds for a module apply pass (§16.1) — and
`m.shells` is what the module wants. The `default(["ALL"])` guard is there
because a payload written by hand, or by an older binary, may carry no `shells`
key at all; a row that names nothing belongs everywhere. The `"ALL" in
meta.shells` clause is what keeps an explicitly named module in the file
(§16.1 sets the script-level list to `["ALL"]` when the user named modules).

Two MiniJinja traps that cost real debugging time, for whoever writes a
template:

- `intersect` is not a MiniJinja filter — it fails as an unknown filter. Use
  `select("in", …) | list | length`.
- a flag set with `{% set %}` inside a `{% for %}` is scoped to that loop and
  reads `false` outside it, which silently drops every tagged module. Decide
  inside the loop, per row.

What the generated file says about a row it left out is a comment line, not a
runtime `echo`: in the apply profile
`# skipped <module>: shells <its list, space separated>, this pass serves <the pass's shells>`,
and in a loader `# skipped <module>: shells <…>, this loader serves <that
loader's shell>`. A person wondering where a module went reads the answer in the
file they were already about to open, and a repo with nothing skipped grows no
such line.

`apply` says out loud, once per run, the two facts a reader would otherwise have
to derive:

- `WARN no shell templates for <names>: modules declaring it load in no run this
  homebase can build: <module>=<shell> …` for a shell homebase has no templates
  for at all (§5.2), and
- `WARN no shell this run builds serves these modules, so they are in no
  generated file: <module>=<shell> …. Write "ALL" in a module's shells to mean
  every shell, or name a shell this run builds (shells = [<the run's shells>]).`
  for a module tagged for a shell that exists but that this run does not build
  output for. A module already named by the first warning is not named twice.

`shells` validation — all of these error, and the message starts with the path to
the module's `_apply.toml`: an empty list (`shells is empty; drop the key for every shell, name
the shells this module belongs to, or disable it with the enabled key` — reading
"no entries" as "belongs nowhere" would uninstall a module over a stray comma),
a bare `*` entry (`shells entry "*" is a glob, not a shell; write "ALL" for every
shell`), a blank entry, and an entry holding a path separator. A name homebase
has no templates for is **not** a validation error: it parses, it matches no
shell this homebase can build, and the run reports it with the first `WARN`
above, because a repo is synced onto machines that do have that shell.

What the key does not reach: `homebase apply --toml .` run from inside a module
(§9.3, §10.3) names one module and reads no profile, so it applies whatever the
tag says. Naming modules to `homebase apply MODULE` outranks the tags as well —
that is the user asking for those modules — and the pass generated for them
stands for every shell (§16.1).

## 9. Command reference

Global persistent flag: `--debug` (bool). No other global pseudo-command: the
former `--kill-others` is gone (§3.3).

### 9.1 `init [--shell bash|zsh]`

If `$REPO` already exists: `SKIP <repo> already exists.`, exit 0. Otherwise
copy the embedded skeleton directory `skeletons/<shell>` to `$REPO` (recursive
copy, preserve permissions + 0644 for new files). `--shell` default `zsh`; neither
`$SHELL` nor `homebase.toml default_shell` is consulted here — `init` is creating
the very file `default_shell` would live in, and the §5.2 selection is a run-time
concern of `apply`.
Note: the embedded skeletons dir is currently **empty** in the source, so the
command is effectively a no-op; the port should decide whether to ship
skeletons.

### 9.2 `add-to MODULE FILE [file...]`

Flags: `-s/--scripts` (repeatable), `--as NAME`.

1. Validate: module and (unless `--scripts` given) at least one FILE required;
   every FILE must exist else `file \`%s\` does not exist`.
2. Create `$REPO/MODULE` if missing (`0755`).
3. Ensure `_apply.toml` exists (create empty).
4. Per file: dest = `moduleDir/<basename>` or `moduleDir/<inDir>/<basename>`;
   if dest already exists → `SKIP already added: <src>`; else copy (follow
   symlinks per `follow_symlinks`) and register link:
   `Links[tildified-absolute-src] = module-relative-dest`.
5. If `--scripts` given, create the named module scripts from templates
   (§9.7 step 4). Valid names: `apply`, `env`, `config`, `comp`/`completion`
   and `enabled` (the enable check, §8 rule 2); anything else →
   `unknown script type: %s`. A new module with no `--scripts` gets `apply`.
6. `--scripts enabled` also writes `enabled_script` into the module's
   `_apply.toml`, because the scaffolded file has no effect until the
   `_apply.toml` names it (§8 rule 2).
7. Save `_apply.toml`; ensure `homebase apply --toml .` is in the module's
   apply script (§9.7 step 5).
8. Print `Files were added to: <moduleDir>` and
   `Verify the module's <apply.toml base>, then run \`homebase apply\` to apply the changes.`

### 9.3 `apply [module...]`

Flags: `--dry-run`, `--toml`, `--ignore` (repeatable), `-e`/`--env KEY=VALUE`
(repeatable; the last assignment for a key wins).

Flow:

1. `--toml` → if FD 3 is a pipe (`S_ISFIFO` on fd 3), send the IPC message
   `{"name":"applyTOML","wd":<cwd>,"args":[...]}` as one newline-terminated JSON
   line on **FD 3** and return immediately; that is the child side of the IPC
   protocol (§10.3). Otherwise — no apply pass is running, so there is no parent
   to ask — apply `<cwd>`'s own `_apply.toml` directly. The check cannot be "fd 3
   exists": in a Go process fd 3 is normally the runtime's epoll descriptor, so a
   bare `os.NewFile(3)` is never nil and the write fails with `EINVAL`.
2. Apply the `--ignore` list to the profile (off only, never on: §8 rule 3). A
   module name nobody has errors out: `module not found: <name>`. Then the two
   shell warnings (§8.1), at most one line each: `WARN no shell templates for
   <names>: modules declaring it load in no run this homebase can build:
   <module>=<shell>` and `WARN no shell this run builds serves these modules, so
   they are in no generated file: <module>=<shell>. Write "ALL" in a module's
   shells to mean every shell, or name a shell this run builds (shells =
   [<the run's shells>])`. `modules` (§9.11) reports the same facts as fields,
   never as a line on the stdout a `jq` filter reads.
3. **Always** build the shell loaders (§11) — one per shell the run builds for,
   even when specific modules were named, and each loader covers all modules.
   Each loader is discovered under its own shell's profile, because the role file
   names differ per dialect (§5.3, §8.1). A run builds **one profile per shell
   template directory** and reuses it whenever that directory is selected again:
   discovery (repo walk, `_apply.toml` parses, every module's `enabled_script`
   fork) runs once per (module, dialect) per run, not once per re-selection.
   Re-selecting a directory after `--templates-dir` or a different dialect name
   discovers again; nothing in a run writes into the templates container, so the
   known-shells list is cached for the same reason. A module's enable check is
   therefore expected to *answer a question*, not to publish state another module
   reads later in the same run — a second fork per dialect is not guaranteed.
4. Build the module apply pass or passes (§10.1). If it returns no filename
   (dry-run), stop. A module the templates leave out keeps its row in the payload
   and the generated file carries one comment for it
   (`# skipped <module>: shells <…>, this pass serves <…>`, §8.1) — the only
   skip that appears, so a repo with thirty disabled modules still says nothing
   about them.
5. Execute the generated apply script with a constrained environment (§10.2),
   passing the IPC write end as FD 3 and the ack pipe's read end as FD 4 — in
   that order, which is what fixes the numbering. The pipes, the listener
   goroutine and the interrupt handler exist only from here until that script
   finishes: no other command, and no command that never applies, opens a
   descriptor in the range 3-9.

### 9.4 `render TEMPLATE [URI]`

Flags: `--as NAME` (default `data`), `-d/--define key=value` (repeatable),
`-f/--format` (unused, see Quirks).

1. Read data file: URI with `file:` prefix strips it; otherwise literal path.
2. Parse by extension: `.json` → JSON; `.yaml`/`.yml` → YAML; anything else →
   `unsupported file format: <ext>`.
3. `-d` props: split each at first `=`, YAML-parse the value (`{name: foo}`
   yields a map); store under the key.
4. Data map is exposed as `{{ .<NAME> }}` (default `data`).
5. Render TEMPLATE (Go template, front matter on, full function surface §12).
   Print result to stdout.

### 9.5 `templatize MODULE FILE` (exactly 1 positional arg = file path)

Actually `templatize <path-to-file-in-module>` — the module is derived from
the path. Flags: `--ext` (default `templatize_ext`, `.tmpl`).

1. Resolve the path inside a module (§9.8). Copy `FILE` → `FILE+ext`; if that
   exists → `modulate template already exists: <module>/<rest+ext>`.
2. `Renders[restPath] = restPath + ext` in `_apply.toml`, save.
3. Ensure `homebase apply --toml .` line in the module's apply script.

Net effect: the original file becomes the render destination; the new
`.tmpl` copy is the source; `apply` re-renders it.

### 9.6 `crypt FILE`

Flags: `-d/--decrypt`, `--diff`. FILE must resolve inside a module (§9.8).
Default: **encrypt**.

Encrypt:
1. If `FILE.age` exists, require confirmation via a 4-character captcha:
   `Encrypted <rel> file already exists. To overwrite, enter ABCD: `.
2. Obtain plain repo secret (§13.2) — prompts for passphrase if needed.
3. Encrypt FILE with age+scrypt (passphrase = plain repo secret) →
   `FILE.age` (`0644`).
4. Append `restPath` to the module's `.gitignore` if not already present
   (print `Added to .gitignore: <restPath>`).

Decrypt (`--decrypt`): obtain secret, read `FILE` (or `FILE.age` if FILE has
no `.age` ext), decrypt, print header
`<module>/<rest> decrypted:` + dashes + plaintext to stdout.

Diff (`--diff`): requires both `FILE` and `FILE.age`; requires `diff_cmd`
(`diff_cmd not set in homebase.toml` else). Decrypt into a temp file; render
`diff_cmd` with data `{"file1": <temp>, "file2": <plain>}`; run interactively;
on exit 0 print `OK Files are identical`.

### 9.7 Shared authoring helpers

- **module script creation** (`add-to --scripts`): render the module template
  into `$REPO/MODULE/<prefix><template-basename>` (`0755`) with data
  `{"module": name, "homebase_var": var}`. Skip (print
  `SKIP: <baseNoExt> script exists: <module>/<file>`) if any variant of that
  name already exists (`<base>*<ext>` glob, matches taken in **sorted** order, so
  `<file>` is the lexicographically first variant and the message is stable across
  runs); silently return if the plain name exists. Scaffolding
  the enable check (`enabled`) also writes `enabled_script` into the module's
  `_apply.toml`, because the file has no effect until the metadata names it
  (§8 rule 2).
- **apply-script directive**: take the module's apply script name from
  `shell.toml` (`GetModuleApplyBase`), not the filesystem — the file is being
  written, so its name is not a guess. Append the line `homebase apply --toml .`
  if the file exists and does not already hold it; do nothing when it does not.
- **ensureLineInFile**: append `line` + no newline to file (`0644`, created if
  missing) if the exact line is not present; returns whether it added it.

### 9.8 Module path resolution (`newModuleFileInfo`)

Input: file path possibly relative to cwd. Output: `{Name, Dir, RestPath,
AbsPath}`.

1. Absolutize (cwd symlinks resolved via `realpath`).
2. Must be inside `$REPO` → else `path must be in a repo module dir: <p>`.
3. First path component under `$REPO` must be a directory → else
   `repo path is not in a module dir: <p>`.
4. Must not be a directory → else `path is a directory, must be a file: <p>`.
5. `Name` = first component; `Dir` = `$REPO/Name`; `RestPath` = remainder.

### 9.9 `set passphrase`

`homebase set passphrase` (or `password`) → interactive passphrase flow
(§13.3). Unknown key → `unknown key: %s`.

### 9.10 `info`

Print: `Environment` block with `HOMEBASE_VAR="<var>"` and `<VAR>="<path>"`;
`Working Directory: <cwd>`; `Configuration` block with the whole config as
pretty JSON. `try` is an identical dev command (its usage string is
mislabeled `info` — Quirks).

### 9.11 `modules --json`

Read-only. It never writes a file, never renders a template and never applies
anything: it discovers the profile and prints it. The machine view is the
reason the command exists — a later TUI or CI job reads this instead of
reaching into internals, and a migration can diff it against the
`homebase_meta.json` an older binary wrote.

Discovery errors (a bad `[priority]` key, an unreadable `_apply.toml`) exit
non-zero with the discovery message on stderr, like `apply`.

`homebase modules --json | jq '.modules[] | select(not .enabled)'`

| key | type | meaning |
| --- | --- | --- |
| `name` | string | module directory name |
| `path` | string | absolute path of the module dir |
| `enabled` | bool | the resolved answer (§8), `--ignore` included |
| `disabled_reason` | string | omitted when empty; the reason a disabled module is off |
| `explicit_apply` | bool | `explicit_apply` from the module's `_apply.toml` |
| `enabled_script` | string | omitted when empty; the script the module named (§8 rule 2) |
| `script_shadowed` | bool | an `enabled` key sits above an `enabled_script`, so that script is not running |
| `shells` | list | always present, always normalized (§8.1): the module's own list, with `["ALL"]` standing for every shell. A missing key would leave "every shell" and "belongs nowhere" indistinguishable to a `jq` filter |
| `scripts` | object | all four role names always: `apply`, `env`, `config`, `completion`; an unused role is `[]`, never a missing key |
| `scripts.<role>[]` | object | `{module, name, slot}` — the module file and the slot it claims, in load order (§7) |

The document is `{"modules": [...], "shells": [...]}`. The top-level `shells`
is the run's resolved list (§5.1): `--shell` narrows it to one name, and a run
that named nothing gets `homebase.toml shells` with `ALL` expanded. It names the
output these rows feed, not a verdict about which of them belongs — a reader
compares a row's `shells` with this list to work out where a module lands. The
list is never empty and never `null`.

Modules appear in profile order, and a disabled module keeps its row: the
reader needs to see it, not hide it. Module script templates read the payload
of §16.1/§16.2, and both documents spell their keys in snake_case. They differ
in shape, not case: this one is a discovery view (`scripts` keyed by role, a
script row's slot number is `slot`), that one is one render pass's row list (a
row's slot number is `priority`, the same word `homebase.toml` uses in
`default_file_priority`). A `jq` filter comparing the two lines the rows up by
name, not by case.

## 10. The apply pipeline

### 10.1 Script generation

`buildModulesApplyer`:

1. Group the run's shells (§5.1) by the output name each shell's `shell.toml`
   gives the apply slot — `prefix + basename(module_templates.apply)`, so `_apply.sh`
   for both shipped dialects, which share `apply = "apply.sh=../zsh/module/apply.sh"`
   and `apply_profile = "../zsh/apply_profile.sh.j2"` on purpose. One group per
   distinct output name: two shells sharing `_apply.sh` get **one** pass, because a
   second would apply every module twice and overwrite the first file. The group's
   representing shell is its first listed shell, and its `shell.toml` and templates
   render the pass; the pass stands for every shell in the group, so a module
   matching any one of them is in it (`shells = ['zsh','bash']` still applies a
   bash-only module; `--shell zsh` or `shells = ['zsh']` is what takes it out).
   A run whose dialect came from `shell_templates_dir` (§5.2) is one group with no
   representing shell name.
2. The profile answers the apply rows: `Profile.RoleScripts(ApplyRole,
   explicitModules)` in the order `[priority]` gives them across modules. The
   loader and the applyer never re-glob the repo, so they cannot disagree with
   discovery. A module that applies only through its toml has that toml as its
   single apply row at the repo default slot, and a `[priority]` entry naming
   the toml itself is a discovery error (§7.2).
3. `env_modules` carries the **enabled** modules' env rows in load order. The apply
   profile concatenates them into `.generated/env`, and it filters that list with
   the same include test it filters every other row with (§8.1) — Go no longer
   pre-filters it, so one decision decides. A loader's payload leaves the key empty:
   a loader sources that file, it never writes it.
4. Per row build `{Name, Script, Enabled, DisabledReason, ExplicitApply, Shells, Priority}`:
   - a disabled module keeps its row, with its reason, so the generated script
     can say why it is not running; the template renders a disabled row as a
     comment line.
   - `ExplicitApply` comes from the module's `_apply.toml`, and only gates the
     "this one waits" comment when homebase chose the modules itself: naming a
     module on the command line is the user asking for it.
   - `Shells` is the module's normalized list (§8.1), which is what the template
     tests against the pass's own list (§16.1).
   - `Priority` is the slot that put the row where it sits: the file's entry in
     its module's `[priority]` table, or `default_file_priority` when that table
     names nothing for it (§7). No template needs it, and no rule here depends on
     it: it is in the payload so a person reading `homebase_meta.json` can see the
     ordering instead of deducing it, which is the only way a disabled module's
     slot is visible anywhere.
5. Render the `apply_profile` template with data contract (§16.1), write to
   `<generated_dir>/apply_profile_<os>.sh` (`0755`) for a single group, and under
   `<generated_dir>/<representing shell>/` for the second and later groups, because
   two profiles cannot share one file name. With more than one explicit module, the
   generated file is named `apply_profile_<os>_adhoc.sh`.
6. Dry-run: print `No changes made`, the target path and the rendered script;
   return no filename (apply stops before executing). Each group renders and prints
   in turn.

### 10.2 Execution environment

The generated script runs as a child process:

- cwd = `$REPO`
- env: **copy of the parent env**, with overrides (this environment belongs to the
  profile run, not to the IPC pipes: a run with no session to talk to gets it the
  same way, so `PATH` is never inherited from the caller)
  - `PATH=/usr/local/bin:/usr/local/sbin:/usr/bin:/usr/sbin:/bin:/sbin`
  - `HOMEBASE_VAR=<var name>` and `<var>=<repo abs path>`
  - `HB_MODE=apply`, so a shell that exported `HB_MODE=load` cannot make an
    apply pass behave like a loader
  - every `-e`/`--env KEY=VALUE` from the apply command, applied last, so an
    explicit flag wins even over `PATH`, the repo variables or `HB_MODE` above
  - (cached on first run)
- The shipped apply profile exports `HB_MODE=${HB_MODE:-apply}` so an inherited
  `-e HB_MODE=...` survives; a custom profile that hard-codes `HB_MODE=apply`
  will discard that override.
- stdin/stdout/stderr inherited
- FD 3 = the IPC write end (§10.3)
- if the script is not executable: warn
  `WARNING: Running script with /bin/sh since it is not executable. If you want to run it directly, make it executable with \`chmod +x\`.`
  and run `/bin/sh --noprofile --norc -- '<script>'`
- prints `Running script: <path>` before execution
- non-zero exit → error `running <script>: <err>` (aborts apply)

### 10.3 IPC (`apply --toml` over FD 3, ack on FD 4)

The parent holds two pipes for the duration of one apply pass only (they are
created when the generated script is about to run and closed when it returns —
not at command registration, so an unrelated command never inherits FD 3/FD 4, and
not before the first pass that will actually execute, so a dry run opens none):
the write end of the first is passed as FD 3 to the generated script, the read
end of the second as FD 4. The generated
script defines a `homebase()` wrapper that intercepts `apply --toml` (this
covers both TOML-only rows and `homebase apply --toml .` calls inside module
scripts, with zero `homebase` spawns): it writes one newline-delimited JSON
message to FD 3, then blocks reading one ack line on FD 4. The parent's
listener reads messages and applies the toml synchronously, then writes
`OK` or `ERR <msg>` (single line) to the ack pipe, so each TOML completes
in sequence during its module's apply. A non-`OK` ack makes the wrapper
return 1, failing the module under `set -e`. Without FD 3 (manual runs) the
wrapper falls back to the real binary, which then applies the module itself; the
target process does the same when its FD 3 is not a pipe. Without FD 4 it
degrades to
fire-and-forget. The pipe exists so `apply --toml` does not spawn a `homebase`
process per module.

Message: `{"name":"applyTOML","wd":"<cwd>","args":["..."]}`.

Module dir resolution (parent side): args empty → `wd`; `["."]` → `wd`;
absolute path → itself; else `wd/<arg>`. Prints
`Applying <dir>/_apply.toml` (hardcoded name, not prefix-aware) and runs the
toml apply (§10.4).

The parent also installs SIGINT/SIGTERM handling: close both pipe ends, wait
for the listener to drain, exit 0.

### 10.4 `_apply.toml` application

Reading the file (`config.NewApplyTOML(path)`): TOML, decoded strictly — an
unknown key is an error naming the key, and a non-string value in
`[render]`/`[copy]`/`[link]` is an error naming the file, section, target and
line:
`parsing <file>: [link] "out" = 42 — every [render]/[copy]/[link] value must be
a quoted path, not a number (line 2)`.
Discovery parses every module's `_apply.toml`, so a broken one fails every
command that reads the profile (`apply`, `tidy`, `modules`) with that one message
rather than being applied by some and ignored by others.

`applyTOML(cfg, moduleDir)`:

1. If no `_apply.toml` in dir → `SKIP \`apply --toml\`, <base> does not exist`.
2. Run phases in order: **render → copy → link**.

Each phase walks a `dest → src` map (`[render]`, `[copy]`, `[link]` tables in
the toml) and normalizes each pair with
`NormalizeSrcAndDest(moduleDir, src, dest)` (§10.5). Values are strings by
type: the strict parse (§10.4) rejects a number, boolean, array or table where a
path belongs, naming the file, the section, the target and the line, so no phase
has to re-check a value's type and no command can accept a file another one
rejects.

- **render**: for each pair, `chdir` to the template's directory; render the
  template with the full function surface (§12) plus the `hb` namespace
  (§12.5), front matter on; write dest `0644`; restore cwd.
- **copy**: backup dest then copy src → dest (files or dirs).
- **link**: if src and dest resolve to the same file (`realpath` equality) →
  `SKIP link already exists: <dest>`; else backup dest then `symlink(src,
  dest)` (creates parent dirs).

### 10.5 `NormalizeSrcAndDest(wd, src, dest)`

1. `src`: env-expand, untildify. `dest`: untildify; the `/.` suffix of rule 3 is
   tested before `dest` is cleaned (cleaning first erases `/.` and makes rule 3
   unreachable -- that was a bug in the Go implementation, fixed).
   `ExistsDir`/`ExistsFile` below are judged against the **process** working
   directory, not against `wd`; callers pass absolute repo paths, so this is latent,
   but a port must not quietly "fix" it by resolving against `wd` first.
2. If `src` contains `*` (wildcard): dest must be an existing dir
   (else `src uses wildcard '%s', dest must be a directory`); glob `wd/src`;
   each match maps to `dest/<match minus wd/prefix-before-*>`. This preserves
   subdirectory structure under the wildcard.
3. Else if the pre-clean `dest` ends with `/.` (a path separator followed by a
   dot): dest becomes `<dest minus the "/.">/<basename(src)>` — the explicit
   "put file into dir with its own name" form. A bare `.` is NOT this form: it
   falls through to rule 5, which is what the repo's `key = "."` link entries
   (e.g. `mango`) depend on.
4. Else if `wd/src` is a file and dest is a dir → error
   `src is a file, dest '%s' must be a file and not a directory; append '/.' to
   dest to use the src basename`. (The message used to say `use '.'`, which is the
   one form that never worked: a bare `.` dest is rule 5, not rule 3.)
5. Else pair as-is.
6. Make both absolute against `wd`.

### 10.6 Backup policy (`BackupFile`)

- Dest missing → nothing.
- Dest is a symlink → remove it (no backup).
- Otherwise rename `dest` → `dest.<YYYYMMDDHHMMSS><suffix>`.
- Keep at most **6** backups per dest (glob `dest.*<suffix>`, sort descending,
  delete oldest **regular files** only; errors on pruning are fatal but
  non-files are skipped).

### 10.7 `.zsh` compilation

After the module rows, the generated apply profile compiles the repo's `.zsh`
files into the `.zwc` files the loader (§11) sources. The set is decided by the
pass, not by a repo walk:

- **the module directories this pass applies** — the rows the `$apply_func` lines
  run, chosen by the same test that decides those lines (§8.1) — plus the repo's
  **top level** (`-maxdepth 1`), plus `$REPO/zgenom/config/zshrc` **if that file
  exists**;
- **never a path with a hidden segment**: the compiler is zsh, and zsh globs do not
  match dot-files, so a `.zsh` under `.antidote/` or a `.hidden` file gets no
  `.zwc`. A gate that reports those files reports work that can never be done;
  this was a bug, and it made every apply spawn zsh for nothing;
- `homebase_zsh*` is excluded: those are templates, not shell files;
- only **regular files** are compiled — the compiler used to be zsh's glob
  `**/*.zsh(.)`, which matched nothing else, so a directory named `plugin.zsh` is
  not a compile target;
- each file is compiled **once**, however many rows of the pass name the directory
  it lives in (a module with two apply scripts contributes two rows);
- a file is compiled only when its `.zwc` is missing or older than it.

With an empty set the pass prints nothing and starts no zsh. With a non-empty set
it starts **one** zsh and hands it the file names as arguments (NUL-delimited,
through `xargs -0`), never a glob and never a `cd` into `$DOTFILES` inside the
child: a non-interactive zsh sources `~/.zshenv`, which typically re-exports
`DOTFILES`, so a child that cds by that variable compiles whatever the user's
zshenv names rather than the repo this pass is applying.

A `zcompile` that fails is reported and does not fail the pass — the generated
script runs no `set -e`, each file is compiled independently, and a machine
without zsh still gets its modules applied.

The consequence of scoping to the pass is stated rather than discovered: a `.zsh`
written inside the repo but outside the directories this pass applied, and not at
the repo top level, is not compiled until a pass applies that module. A full
`homebase apply` always covers every applied module.

Measured on a 114-module repo: the walk and the glob it replaced cost ~25ms and
~33ms respectively on **every** pass, including `homebase apply <one module>`.

## 11. The shell loader

`buildShellLoader` generates one loader per shell in `shells` (§5.1), each in
its own directory: `<generated_dir>/<shell>/load_profile_<os>.<ext>`, from that
shell's `load_profile` template, covering **all** modules. The directory is
named after the shell; an unnamed single-shell selection takes the name of the
resolved template dir (`<templates_dir>/zsh` → `zsh`). The apply profile and
the shared `env` file stay directly in `generated_dir`:

1. Three groups, one per role (env `set environment variables`, config
   `configure`, completion `auto-completion`); the rows come from
   `Profile.RoleScripts(role, nil)` in load order, and disabled modules are
   excluded from the loader (an env script that does not run cannot be
   exported). Every surviving row carries its module's normalized `shells` (§8.1)
   and the payload's script-level `shells` is the one shell this loader is named
   for, so the template decides inclusion and not Go: a module tagged for another
   shell is never sourced, and the file says so with
   `# skipped <module>: shells <its list, space separated>, this loader serves
   <that loader's shell>` — once per role row the module would have held, so a
   module owning an env, a config and a completion script grows three identical
   comments, one per group loop. That is the shape of the generated file, not an
   accident to dedup: each group decides on its own, and cross-loop state is the
   MiniJinja scoping trap (§8.1). A person who wonders where a module went reads
   the answer in the file they were already about to open. A repo with nothing
   skipped grows no such line.
   `env_modules` is empty here: a loader sources the shared `env` file the apply
   pass wrote, it does not write it.
2. Data contract in §16.2.

The generated script is meant to be sourced by the user's rc file (`.zshrc`,
`.bashrc`). A loader that is sourced belongs to the shell that sourced it: it
changes no shell options (`set -e`, `set -x`, `set -o pipefail`), leaves `IFS`
alone, installs no `trap`, never calls `exit`, and restores the working
directory it changed to walk the modules. The shipped bash loader does this; the
apply profile, which homebase *executes*, keeps `set -euo pipefail` and its
`trap`.

The template itself decides ordering and content (e.g. both shipped templates
source env through the concatenated `.generated/env` file, then cd into each
module dir and source config/completion scripts in priority order).
homebase only supplies the data; the template defines the runtime behavior.

## 12. Template engine

Go `text/template` (the engine, not html/template) with:

- **Front matter**: if enabled, a first line of exactly `---homebase` or
  `---hb` starts front matter; a line starting with `---` ends it. Front
  matter is YAML:
  ```yaml
  options:
    delimiters: ["[[", "]]"]   # optional override, must be a 2-element list
  vars: { ... }                # parsed but not injected
  ```
  Delimiters override applies when exactly 2 values are present.
- **Functions**: the full slim-sprig v3 set, plus:

  | name | behavior |
  | --- | --- |
  | `existsDir p` / `existsFile p` | filesystem existence checks (failsafe) |
  | `wd` | current working directory (failsafe, "" on error) |
  | `toInt v` | convert to int64 |
  | `parseJsonFile p` / `parseYamlFile p` | parse a data file to a map |
  | `pascal s` | UpperCamelCase (`str.Classify`) |
  | `camel s` | lowerCamelCase |
  | `split sep s` | `s.split(sep)` — **sep first** |
  | `baseNoExt p` | basename without extension |
  | `shEscape v` | shell-quote string / string-slice / any (via `to.String`) |
  | `iif cond a b` | inline if |
  | `fp` | namespace: `fp.Untildify`, `fp.Tildify`, `fp.Homeify`, `fp.RelHome` (called as methods) |
  | `cfg<Name>` | data namespace: `cfgParseJsonFile`, `cfgParseJsonString`, `cfgParseYamlFile`, `cfgParseYamlString`, `cfgToJson`, `cfgToYaml`, `cfgToCamelCaseKeys` (the `ToJson` key has a trailing-space typo in source — Quirks) |
  | `os<Name>` | `osEnv` (getenv), `osExpand` (env expansion), `osWriteFile` (write file, creating parent dirs, `0644`) |

- **`hb` namespace** (only added by `apply`'s render phase, on top of the
  full map): `hb.Config`, `hb.RepoDir`, `hb.RepoPath(name)`, `hb.HomeDir`.

A Rust port needs a template engine with comparable semantics; the practical
choices are minijinja (closest to Jinja, requires translating Go template
syntax in existing templates) or a hand-rolled Go-template-compatible
renderer (needed for drop-in compatibility with existing user templates).

## 13. Encryption

- Format: age v1, scrypt recipient (passphrase-derived key). Encrypted
  extension: `.age`.
- Layered secrets: a random 32-byte **repo secret** (base64url) is encrypted
  with the user's **passphrase** and stored in `homebase.toml` under `secret`
  (base64url of the armored age payload). Module files are encrypted with the
  repo secret. Changing the passphrase re-encrypts only the repo secret, not
  every file.

### 13.1 Passphrase rules

- Whitespace handling on every entered passphrase (set, change, unlock, confirm):
   runs of ASCII space, tab, LF, FF, CR **and U+00A0** collapse to a single space,
   then ASCII space, tab, LF, FF, CR are trimmed from both ends. Go's `\s` is
   ASCII-only, so **U+000B (vertical tab) is not whitespace** and survives; so do
   U+0085, U+2028 and U+3000. A port using Unicode `is_whitespace` would rewrite
   passphrases that decrypt today. See `passphrase_test.go` for the table.
- Minimum length **16** chars.
- Prompts: `Enter repo passphrase (song lyric, quote): ` and
  `Confirm passphrase: `. On mismatch:
  `passphrases do not match`.
- After setting: prints
  `IMPORTANT: store your passphrase in a secure place, it is not stored in the repo!`.

### 13.2 Obtaining the secret (`GetPlainSecretInteractive`)

1. Return cached in-memory secret if set.
2. If no secret stored → run the set flow (§13.3), then continue.
3. Prompt `Enter repo passphrase: `; decrypt the stored secret with it.
   Failure mapped from `no identity matched any of the recipients` →
   `passphrase incorrect` (age's generic wrong-key error).
4. Cache and return.

### 13.3 Setting/changing the passphrase (`set passphrase`)

First time:
1. Generate random 32-byte repo secret.
2. Prompt new passphrase + confirm (§13.1).
3. Encrypt secret with passphrase, store, save, `OK passphrase set`.

Changing:
1. Prompt `Passphrase already set, enter current passphrase (press enter to cancel): `;
   empty → `passphrase entry cancelled`, exit 1; wrong → `passphrase incorrect`.
2. Prompt `Enter new repo passphrase (song lyric, quote): ` + confirm.
3. Re-encrypt the same repo secret, save, `OK passphrase changed`.

Cancel and empty-passphrase paths return errors (`ErrCancelled`,
`ErrPassphraseNotSet`) instead of exiting inside the config package, so deferred
cleanup still runs; both end at exit 1 through the normal error path.

## 14. Output conventions

- **Status printer**: a goroutine drains a packet channel. Types:
  - log lines: plain, or prefixed `DBG` / `INF` / `WRN` / `ERR`
  - pending: `<message>...`; success: `OK <message>`; fail: `FAIL\n\t<message>`
  - headers: `========` / `==== <msg>` / `========` (H1) and `--------` /
    `---- <msg>` / `--------` (H2)
- **Logging**: slog at debug level, pretty terminal format.
- A run with nothing to do is **not** an error: `apply --dry-run` with no
  modules prints `dry run, nothing to apply`, and the generated apply script
  prints `nothing to apply` and finishes 0. A pipefail-strict sourced script
  therefore exits cleanly when the repo has no enabled modules — a state that
  is correct, not a failure — and `homebase modules --json` is still empty and
  exit 0.
- Several things are non-zero and stay so: no repo (`$REPO` unset), no
  `homebase.toml`, no `shell.toml`.
- The generated apply script is chatty by design (prints per-module progress
  and an `OK` at the end); profiling via `HB_PROF=1` prints per-module
  timings. These come from the user's template, not the binary.
- The generated loaders read the same switch (`HB_PROF=1 zsh`, set before the
  shell starts) and print nothing: a loader is sourced by every interactive
  shell, so a startup that talks back is a startup nobody can use. It writes
  `.generated/<shell>/loader_timings.log` instead — a timestamped header, one
  row per sourced file slowest first, plus an `env` row and a `total` row,
  re-created by each profiled startup and left alone when the switch is off. It
  cannot copy apply's timer or its `export HB_PROF=${HB_PROF:-0}`: 24 `date
  +%s%3N` forks measured 16-18ms against a ~32ms load, and a sourced file that
  exports pushes the variable into the user's shell and every program it
  launches. So it reads the variable inline and times with `$EPOCHREALTIME`.

## 15. Quirks (accidental behaviors — decide per port)

1. **`render` with one arg panics** (index out of range on `args[1]`).
2. **`render -f/--format` is unused** — format is inferred from the file
   extension only.
3. **`try`** is a duplicate of `info` and mislabeled (its cobra `Use` is
   `"info"`).
4. **`cfgToJson`** key contains a trailing space (`"toJson "`) in source;
   `lo.PascalCase` may normalize it — verify against expected template usage.
5. **Passphrase cancel and empty-input paths** used to `os.Exit(1)` inside
   `pkg/config`, bypassing deferred cleanup. Fixed with item 8: they return
   `ErrCancelled` / `ErrPassphraseNotSet`.
6. **`apply` "minimal environment"** is not minimal: it copies the parent
   env and overrides PATH (plus the two repo vars). Decide whether the Rust
   port should actually strip the env.
7. **Shell templates** (`load_profile`, `apply_profile`) are user-owned data;
   the binary must render whatever they contain with the data contracts
   below. Compatibility depends on matching Go template semantics, not on
   reproducing the reference zsh/bash templates.
8. **status printer H2 sends an `H1Type` packet** (cosmetic bug in source;
   output is correct).

Fixed since this list was written, and no longer a quirk a port has to
reproduce: `ensureDirectiveInApplyScript` globbed `apply*.sh`, which matched
nothing under the standard `_` prefix, so the directive was never written
(now the config names the file, §9.7); `add-to --strict` and `apply --strict`
did nothing and were deleted; `_apply.toml` with a priority suffix panicked,
and is now a discovery error (§7.2); a module was limited to one file per role,
and `[priority]` makes any number of them meaningful (§7).

## 16. Data contracts

The keys below are a contract, not a side effect: each one is spelled by a `json`
tag on the payload struct, so the document is the same regardless of how the Go
fields are named, and a rewrite in another language reproduces it by naming its
fields the same way. No tag carries `omitempty`.

The shipped templates guard it. A payload with no `generated_dir` and no
`homebase_var` is one written by a binary older than the templates, and every
value in it would read as nil -- falsy in the include test, so the generated file
looks normal while running the wrong modules or none at all. The apply profile
then prints `render payload mismatch` to stderr and exits 1; a loader, which is
sourced into the user's shell, prints the same line and `return`s instead.

### 16.1 Apply script (`apply_profile` template)

```
{
  "module_groups": [{
     "description": "module apply scripts discovered by 'homebase apply'",
     "modules": [{ "name": string, "script": string(basename), "enabled": bool,
                   "disabled_reason": string, "explicit_apply": bool,
                   "shells": [string], "priority": int }]
  }],
  "env_modules": [{ "name": string, "script": string(basename), "enabled": bool,
                    "disabled_reason": string, "shells": [string], "priority": int }],
  "shells": [string],
  "default_file_priority": int,
  "homebase_var": string,
  "repo_dir": string,
  "generated_dir": string
}
```

`shells` at the script level is the list this one file stands for: every shell
the module apply pass deduped (§10.1), or `["ALL"]` when the user named modules
on the command line, which is the user asking for them whatever their tags say.
Each row's `shells` is the module's own normalized list, and intersecting the two
is the template's inclusion test (§8.1). `env_modules` are the env rows in load
order, disabled ones included and marked, because the template applies the
`enabled` test and the inclusion test in the same place. A loader's payload
leaves it empty (§11). Every key is written every time — no tag carries
`omitempty` — which is why a template guards a row's `shells` with
`default(["ALL"])`: a `homebase_meta.json` hand-written or left by an older
binary may lack it. `default_file_priority` is the slot a module file with no
`[priority]` entry sorts at (§7), so the template can state the number it
actually used. Each row's `priority` is that same number resolved for the row's
own file, and the rows arrive already sorted by it, so the field is a readable
record of the ordering rather than an input to it.

### 16.2 Load script (`load_profile` template)

```
{
  "module_groups": [
    { "description": "set environment variables", "modules": [{name, script, enabled, shells, priority}] },
    { "description": "configure",                 "modules": [...] },
    { "description": "auto-completion",           "modules": [...] }
  ],
  "env_modules": null,
  "shells": [string],
  "default_file_priority": int,
  "homebase_var": string,
  "repo_dir": string,
  "generated_dir": string
}
```

A loader's `shells` is the one shell the file is named for, and an unnamed
single-shell selection (`""`, §11) is replaced by the run's resolved list, because
an empty name is a shell no template can match. Rows here carry no
`disabled_reason` or `explicit_apply` worth reading — a disabled row is already
dropped (§11) — and no row is ever dropped for belonging to another shell: the
template comments it out (§8.1). Each row does carry its `priority`: the order of
a loader's list is the file's whole content, and the number says what produced
that order. There is no exclusion list in this payload; the information lives in
the generated file, where a person looks for it.

### 16.3 Module script templates

Data: `{"module": <name>, "homebase_var": <var>}`. Written with `0755` and the
prefix applied to the file name.

### 16.4 IPC message

`{"name": "applyTOML", "wd": string, "args": []string}` — single line,
newline-terminated, on FD 3. Parent replies one line on FD 4: `OK` or
`ERR <message>` (message sanitized to one line).

### 16.5 `diff_cmd`

Data: `{"file1": <temp decrypted path>, "file2": <plain path>}`.

## 17. File system side effects (checklist)

| path | operation | mode |
| --- | --- | --- |
| `$REPO/.homebase.pid` | lock file | 0644 |
| `$REPO/.generated/` | generated scripts dir | 0755 |
| `$REPO/.generated/apply_profile_<os>.sh` | apply script | 0755 |
| `$REPO/.generated/homebase_meta.json` | render data for the apply profile | 0644 |
| `$REPO/.generated/<shell>/load_profile_<os>.<ext>` | load script, one per shell in `shells` | 0755 |
| `$REPO/.generated/<shell>/homebase_meta.json` | render data for that shell's loader (`HB_GENERATED_DIR` points here during its render) | 0644 |
| `$REPO/.generated/<shell>/loader_timings.log` | per-file load timings of that shell's loader, written only when `HB_PROF=1` was set for that startup | 0644 |
| `$REPO/.generated/env` | concatenated env scripts (written by generated apply script) | 0644 |
| `$REPO/<module>/<prefix>apply.sh`, `env.sh`, etc. | created by `add-to --scripts` | 0755 |
| `<dest>.<timestamp>_<exe>_bak` | backups from copy/link phases (`<exe>` = binary basename, e.g. `homebase`) | — |
| `FILE.age` | encrypted file | 0644 |
| `$HOME/.homebase_env` | exported subset written by the reference apply template (template-owned) | — |

## 18. Porting notes (Rust)

| Go component | Rust suggestion |
| --- | --- |
| cobra CLI | clap (derive) |
| go-toml / yaml.v3 | toml / serde_yaml |
| text/template + sprig | minijinja, or a Go-template-compatible renderer if drop-in template compatibility matters |
| age + scrypt | `age` crate (scrypt recipient built in) |
| filepath.Glob (stdlib; go-zglob was dropped, its `*` compiles to `[^/]*` which is the same rule) | globset — discovery needs no glob at all (§6, §7); only the authoring paths and `tidy` touch the filesystem by pattern. Return matches **sorted**: the SKIP messages depend on it (§10.5, §9.x) |
| samber/lo | nothing — `slices.Contains`; in Rust, `<[T]>::contains` |
| mgutz/str | nothing — two regexes, pinned by `passphrase_test.go`; see §13.1 for the exact class |
| otiai10/copy | std::fs (recursive) — watch symlink handling |
| shlex (2 uses: the `template_renderers` command and `SplitFormatArg`) | `shlex`/`shell-words` crate — word splitting, not shell: split the command template, then substitute each placeholder inside the word it was found in, so a spaced path is one argument (§10.4); pinned by `TestRenderCommandQuotedPaths` |
| os/exec with ExtraFiles | std::process::Command with `pre_exec`/`std::os::unix::io` to dup FD 3 |
| term.ReadPassword | `rpassword` or termios |
| slog + status printer | tracing or plain println; replicate the packet channel only if needed |
| embed skeleton assets | `include_dir!` or similar |

Go baseline: `go.mod` says `go 1.27`, so stdlib covers what the dropped
dependencies did (`slices.Contains`, `filepath.Glob`, two regexes) and `errors.AsType`
stands in for typed error matching; a port needs the same rules, not the same
convenience.

Test-hazard worth designing around: `apply` writes to the **absolute**
destinations named in `[link]`/`[copy]`/`[render]` (`~/.config/nvim`, `~/.zshenv`, …) and runs module scripts
that write wherever they like, so a test cannot sandbox a run by copying the repo — the writes escape the copy.
A second apply does not repair the damage either: a dangling symlink counts as "already exists" and the link is
skipped. Hermetic apply tests need a destination-prefix override, which §11-§10 do not define today.

Recommended port order: (1) config + module discovery, (2) `apply` generation
+ execution + IPC, (3) template surface, (4) authoring commands, (5)
encryption.
