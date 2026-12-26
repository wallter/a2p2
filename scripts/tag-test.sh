#!/usr/bin/env bash
# Tests of scripts/tag.sh against a throwaway repository and remote (make
# release-test): it wants the private patterns file, and a failed push of the
# tag can be repeated.
set -u
cd "$(dirname "$0")/.."
repo=$PWD
tmp=$(mktemp -d "${TMPDIR:-/tmp}/a2p2-tag-test.XXXXXX") || exit 2
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
fail=0
bad() { echo "tag-test: FAIL: $*"; echo "$out" | sed 's/^/    /'; fail=1; }

git init -q --bare "$tmp/remote.git" && git init -q -b main "$tmp/work" && mkdir "$tmp/work/scripts" || exit 2
cp "$repo"/scripts/{tag,public-check,changelog}.sh "$tmp/work/scripts/" || exit 2
printf '## [9.0.0] - 2026-01-01\n\nText.\n' > "$tmp/work/CHANGELOG.md"
echo stamp > "$tmp/work/.gitignore"
(
  cd "$tmp/work" && git config user.name test && git config user.email test@example.com &&
    git add . && git commit -q -m init && git remote add origin "$tmp/remote.git" && git push -q origin main &&
    echo "$(git rev-parse HEAD) now" > stamp
) || exit 2
printf '#!/bin/sh\ncase $1 in refs/tags/*) [ ! -e "%s/refuse" ] ;; esac\n' "$tmp" > "$tmp/remote.git/hooks/update"
chmod +x "$tmp/remote.git/hooks/update"
tag() { # tag PATTERNS-FILE
  out=$(cd "$tmp/work" && A2P2_PRIVATE_PATTERNS=$1 STAMP=stamp scripts/tag.sh v9.0.0 2>&1)
}

tag "$tmp/absent" && bad "tagged without the private patterns file"
echo "$out" | grep -q 'private patterns file missing' || bad "the refusal does not name the patterns file"

echo NOT_IN_THIS_HISTORY > "$tmp/patterns"
touch "$tmp/refuse"
tag "$tmp/patterns" && bad "a refused push succeeded"
echo "$out" | grep -q 'make tag VERSION=v9.0.0' || bad "the failed push does not say what to run next"
rm "$tmp/refuse"
tag "$tmp/patterns" || bad "the second run after a failed push was refused"
[ -n "$(git -C "$tmp/remote.git" tag -l v9.0.0)" ] || bad "the tag is not on the remote"

[ "$fail" = 0 ] && echo "tag-test: ok"
exit "$fail"
