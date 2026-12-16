#!/usr/bin/env bash
cd $DOTFILES/antidote

# clone antidote if needed
if [[ ! -d .antidote ]]; then
    git clone --depth=1 "https://github.com/mattmc3/antidote.git" .antidote
fi

# (re)generate zsh_plugins.zsh if zsh_plugins.conf is newer
if [[ ! zsh_plugins.zsh -nt zsh_plugins.conf ]]; then
    touch zsh_plugins.conf
    (
        source .antidote/antidote.zsh
        antidote bundle <zsh_plugins.conf >zsh_plugins.zsh
    )
fi
