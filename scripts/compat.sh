#!/bin/sh
# Old and new a2p2 must keep exchanging messages (make compat, a step of make
# prerelease): builds earlier releases from their git tags and runs
# scripts/demo-test.sh, two versions on loopback, with each. Nothing from
# outside the repository is used.
# Usage: scripts/compat.sh
set -eu
CDPATH= cd "$(dirname "$0")/.."
GO=${GO:-go}
newest=$(git describe --tags --abbrev=0 --match 'v*' HEAD) || { echo "compat: no v* tag here: git fetch --tags"; exit 1; }
# The versions to test:
#   v0.19.0  the oldest release that must still exchange messages with this code
#   $newest  what people are upgrading from
versions=v0.19.0
[ "$newest" = v0.19.0 ] || versions="$versions $newest"

work=$(mktemp -d "${TMPDIR:-/tmp}/a2p2-compat.XXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
for v in $versions; do
  git rev-parse -q --verify "refs/tags/$v" >/dev/null || { echo "compat: no tag $v here: git fetch --tags"; exit 1; }
  mkdir "$work/$v"
  git archive -o "$work/$v.tar" "$v"
  tar -x -f "$work/$v.tar" -C "$work/$v"
  (cd "$work/$v" && CGO_ENABLED=0 $GO build -trimpath -ldflags "-X main.version=$v" -o "$work/a2p2-$v" ./cmd/a2p2) ||
    { echo "compat: cannot build $v"; exit 1; }
  echo "compat: with $v"
  A2P2_TEST_PREVIOUS="$work/a2p2-$v" scripts/demo-test.sh
done
