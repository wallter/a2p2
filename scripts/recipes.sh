#!/usr/bin/env bash
# Usage: scripts/recipes.sh [FILE.md...]   (default: public guides, recipes/ and skills/)
set -euo pipefail
cd "$(dirname "$0")/.."
home=$(mktemp -d)
trap 'rm -rf "$home"' EXIT
if [ -n "${A2P2_BIN:-}" ]; then
  A2P2_HOME="$home" "$A2P2_BIN" help all > "$home/help"
else
  A2P2_HOME="$home" go run ./cmd/a2p2 help all > "$home/help"
fi
go run ./scripts/recipecheck "$home/help" "$@"
