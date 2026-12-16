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

# Builds and installs the homebase binary, xz-compressed for committing.
# Decompress in bootstrap: `xz -d $DOTFILES/bin/homebase-$GOOS-$GOARCH.xz`
install() {
	# sync the live shell templates into the embedded assets: init repos read
	# @shell_templates/<shell> (see skeletons/*/dotshell.toml), so the embedded
	# copy must match $DOTFILES and only refreshes at build time (go:embed).
	# Every shell dir under .homebase, not one named shell: a hardcoded list is
	# how the bash copy drifted out of the binary unnoticed.
	rm -rf internal/assets/_assets/shell_templates
	mkdir -p internal/assets/_assets/shell_templates
	for d in "$DOTFILES"/.homebase/*/; do
		cp -R "$d" internal/assets/_assets/shell_templates/"$(basename "$d")"
	done
	find internal/assets/_assets/shell_templates -name '*.zwc' -delete

	# darwin linux windows
	for GOOS in darwin linux; do
		# 386 amd64
		for GOARCH in amd64; do
			echo "Building $DOTFILES/bin/homebase-$GOOS-$GOARCH.xz"
			GOOS=$GOOS GOARCH=$GOARCH go build -trimpath -ldflags="-s -w" -o "$DOTFILES/bin/homebase-$GOOS-$GOARCH"
			# install the matching-OS binary uncompressed for local use
			# (both binaries are built and committed, only this one is installed)
			if [ "$GOOS" = "$(uname -s | tr '[:upper:]' '[:lower:]')" ]; then
				mkdir -p ~/.local/bin
				command install -m 755 "$DOTFILES/bin/homebase-$GOOS-$GOARCH" ~/.local/bin/homebase
			fi
			xz -9 -e --force "$DOTFILES/bin/homebase-$GOOS-$GOARCH"
		done
	done
}

# installs the binary to $DOTFILES/scripts/bin
binstall() {
	go build -o $DOTFILES/scripts/bin/homebase
}
