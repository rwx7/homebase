#!/usr/bin/env bash

go_project="github.com/rwx7/homebase"
export HOMEBASE_VAR="DOTFILES"
export DOTFILES="${DOTFILES:-../dotfiles}"

# Runs homebase using local example/zsh as DOTFILES dir.
#
# extra comments should be allowed
run-dev() {
	# `homebase apply --toml` is called from within scripts, so binary must be up-to-date
	runt install

	export DOTFILES="$PWD/example/zsh"
	go run "$go_project" "$@"
}

# Runs homebase.
run() {
	# `homebase apply --toml` is called from within scripts, so binary must be up-to-date
	runt install
	go run "$go_project" "$@"
}

install() {
	go install
}

# installs the binary to ~/.local/bin
binstall() {
	go build -o ~/.local/bin/homebase
}
