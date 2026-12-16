#!/usr/bin/env bash
# Print the release notes for a version tag: the summary (the first
# paragraph of that version's CHANGELOG.md section, when it has one before
# its first heading), the tag-specific install block
# (scripts/release-notes-head.md), then the rest of the section
# (scripts/changelog.sh).
#   scripts/release-notes.sh v0.2.2
# The release workflow publishes this output, and scripts/verify-release.sh
# checks that the published notes contain the install block.
set -euo pipefail
if [[ $# != 1 && ( $# != 2 || ${2:-} != --install ) ]]; then
  echo "usage: release-notes.sh <tag> [--install]" >&2
  exit 2
fi
tag=$1
[[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$ ]] || { echo "invalid release tag" >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
install_block() {
  sed "s/@TAG@/$tag/g" "$root/scripts/release-notes-head.md"
}
if [ "${2:-}" = --install ]; then
  install_block
  exit 0
fi
body=$("$root/scripts/changelog.sh" "$tag")
case "$body" in
  '#'*) ;;
  *)
    printf '%s\n' "$body" | awk 'NF == 0 { done = 1 } !done'
    echo
    body=$(printf '%s\n' "$body" | awk 'seen { print } NF == 0 { seen = 1 }')
    ;;
esac
install_block
[ -z "$body" ] || printf '\n%s\n' "$body"
