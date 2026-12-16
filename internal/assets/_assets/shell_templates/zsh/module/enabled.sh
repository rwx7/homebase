#!/usr/bin/env zsh
#
# enabled.sh - Exit 0 to enable this module, non-zero to keep it out of the
# profile.
#
# Homebase throws away what this script prints and reads only its exit code,
# so a check that dies on a bad command must guard itself.
#
# Fill in the dependency you actually need, for example:
#   command -v rg >/dev/null || exit 1
#   test -d /opt/homebrew/bin || exit 1

exit 0
