#!/usr/bin/env bash
# Usage: scripts/recipes.sh [FILE.md...]   (default: public guides, recipes/ and skills/)
set -euo pipefail
cd "$(dirname "$0")/.."
home=$(mktemp -d)
trap 'rm -rf "$home"' EXIT
bin=${A2P2_BIN:-}
if [ -z "$bin" ]; then
  bin="$home/a2p2"
  go build -o "$bin" ./cmd/a2p2
fi
A2P2_HOME="$home" "$bin" help all > "$home/help"
# help all names the commands; the help of each command lists its flags.
sed -n 's/^  a2p2 \([a-z_-]*\)\( [a-z]*\)\{0,1\}.*/\1\2/p' "$home/help" |
  awk '{print ($1 == "net" || $1 == "room") ? $0 : $1}' | sort -u |
  while read -r cmd; do
    printf '  a2p2 %s\n' "$cmd"
    # shellcheck disable=SC2086 # "room list" is two words
    A2P2_HOME="$home" "$bin" $cmd -h < /dev/null 2>&1 |
      sed -n 's/^  \(--[a-zA-Z0-9_-]*\).*/                                  \1/p'
  done > "$home/flags"
cat "$home/flags" >> "$home/help"
go run ./scripts/recipecheck "$home/help" "$@"
