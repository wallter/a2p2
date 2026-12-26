#!/usr/bin/env bash
# Scan every commit's patch, changed file paths, and commit message in a range
# against a local untracked patterns file (default ~/.config/a2p2/private-patterns.txt,
# overridden by $A2P2_PRIVATE_PATTERNS). Never prints matched text or patterns.
# Set A2P2_REQUIRE_PRIVATE_PATTERNS=1 to fail closed when the file is missing or empty.
#
# Usage: scripts/public-check.sh [RANGE]     (default: origin/main..HEAD)
# RANGE "release" means everything since the last v* tag before HEAD, pushed
# or not; with no such tag, the whole history.
set -euo pipefail

repo_root=$(git rev-parse --show-toplevel)
cd "$repo_root"

range=${1:-origin/main..HEAD}
if [ "$range" = release ]; then
  prev=$(git describe --tags --abbrev=0 --match 'v*' 'HEAD^' 2>/dev/null || true)
  range=${prev:+$prev..}HEAD
fi
patterns=${A2P2_PRIVATE_PATTERNS:-${XDG_CONFIG_HOME:-$HOME/.config}/a2p2/private-patterns.txt}

if [ ! -f "$patterns" ]; then
  if [ "${A2P2_REQUIRE_PRIVATE_PATTERNS:-0}" = "1" ]; then
    echo "public-check: FAILED: required private patterns file missing at $patterns" >&2
    exit 1
  fi
  echo "gate: skip: no private patterns file at $patterns"
  exit 0
fi

clean=$(mktemp "${TMPDIR:-/tmp}/a2p2-public-check.XXXXXX")
trap 'rm -f "$clean"' EXIT
grep -vE '^[[:space:]]*(#|$)' "$patterns" > "$clean" || true

if [ ! -s "$clean" ]; then
  if [ "${A2P2_REQUIRE_PRIVATE_PATTERNS:-0}" = "1" ]; then
    echo "public-check: FAILED: $patterns has no active patterns" >&2
    exit 1
  fi
  echo "gate: skip: $patterns has no active patterns"
  exit 0
fi

commits=$(git rev-list "$range") || {
  echo "public-check: invalid commit range: $range" >&2
  exit 2
}

if [ -z "$commits" ]; then
  echo "public-check: ok (0 commits in $range)"
  exit 0
fi

count=0
fail=0
while IFS= read -r c; do
  [ -n "$c" ] || continue
  count=$((count + 1))
  short=$(git rev-parse --short "$c")

  if git show --format= --patch --no-ext-diff -m --first-parent "$c" \
      | grep -E '^\+' | grep -vE '^\+\+\+ ' | grep -qE -f "$clean"; then
    echo "public-check: $short: private pattern hit in patch" >&2
    fail=1
  fi

  if git diff-tree --no-commit-id --name-only -r --root -m --first-parent "$c" \
      | grep -qE -f "$clean"; then
    echo "public-check: $short: private pattern hit in path" >&2
    fail=1
  fi

  if git log -1 --format=%B "$c" | grep -qE -f "$clean"; then
    echo "public-check: $short: private pattern hit in message" >&2
    fail=1
  fi
done <<< "$commits"

if [ "$fail" -ne 0 ]; then
  echo "public-check: FAILED (matched text omitted; inspect listed commits locally)" >&2
  exit 1
fi

echo "public-check: ok ($count commits in $range)"
