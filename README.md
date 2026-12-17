# homebase

homebase manages your dotfiles and shell configuration.

Your dotfiles live in one repo. Each subdirectory is a module: it applies
itself — copies files, renders templates, creates symlinks, installs binaries —
and loads itself into your shell: environment, config, completion.
`homebase apply` runs the modules and generates plain bash/zsh scripts, so
there is no runtime dependency once generated.

## Quick start

```sh
homebase init                    # create a dotfiles repo from a skeleton
homebase add-to shell ~/.zshrc   # copy a file into a module
homebase apply                   # apply modules, regenerate the shell loader
```

Then source the loader for your shell from its rc file:

```sh
source $DOTFILES/.generated/zsh/load_profile_linux.zsh
```

homebase finds your repo through a pointer file written by `homebase use`, or
the `DOTFILES` environment variable, defaulting to `~/dotfiles`.

## Commands

| command | what it does |
| --- | --- |
| `init` | create a new dotfiles repo from an embedded skeleton |
| `use DIR` | point homebase at DIR and apply it |
| `add-to MODULE FILE...` | copy files into a module and register them |
| `apply [module...]` | apply the named modules, or all of them, and regenerate the shell loader |
| `templatize FILE` | turn a module file into a template |
| `crypt FILE` | encrypt a module file with your passphrase; `-d` decrypts, `--diff` compares |
| `tidy` | keep apply-generated targets out of git |
| `change-prefix NEW` | rename every homebase-known file to a new prefix |
| `set passphrase` | set the repo passphrase |
| `modules --json` | print which modules are on, and why the off ones are off |
| `info` | print environment and configuration |

`homebase <command> --help` gives the flags for each command.

## Modules

A module is a subdirectory that applies and/or loads itself. Its homebase
files carry the configured prefix (usually `_`):

| file | role |
| --- | --- |
| `_apply.sh` | imperative apply step: install binaries, run commands |
| `_apply.toml` | declarative apply: render, copy and link entries |
| `_env.sh` | environment variables (PATH, ...) |
| `_config.<ext>` | shell configuration (`_config.zsh`, `_config.bash`) |
| `_completion.<ext>` | shell completion |

`_apply.sh` and `_apply.toml` may appear together; both run. Run
`homebase apply` after changing any of these files, after adding or removing
modules, and after cloning or pulling the repo.

## Loading

`homebase apply` writes one loader per shell under `.generated/`. The loader
loads modules in three phases — all `_env.sh`, then all `_config`, then all
`_completion` — each in priority order set by the module's `[priority]`
table.

## Enabling and disabling

A module is on unless it says otherwise. Set `enabled = false` in its
`_apply.toml` to turn it off, or use `enabled_script` to gate it on a check
script. `homebase apply --ignore MODULE` switches a module off for one run.

## Encryption

`homebase set passphrase` sets the repo passphrase once. `homebase crypt FILE`
encrypts the file with age; the encrypted `FILE.age` is committed and the
plain file is gitignored. Nothing decrypts during apply.

## More

README-TECHNICAL.md covers configuration keys, shell selection, template
rendering, and every edge case.