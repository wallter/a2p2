#!/usr/bin/env bash
# The local gate before a tag (make prerelease; docs/RELEASING.md): check,
# lint, vuln, check-linux, model, model-race, compat (scripts/compat.sh), offline-test,
# fuzz (8 s a target, four at once), the page in Chrome and two chaos runs
# (mesh and hub) at the same time, each to its own
# log in .prerelease/. When every step passed and the tree was clean
# and on the same commit from start to end, it writes .prerelease/stamp:
# "<commit> <UTC time> offline=traced|skipped linux=host|docker", which
# `make tag` requires to name HEAD. On Linux with go.mod's Go, check-linux would repeat what check
# runs on the host, so it is skipped (linux=host);
# A2P2_PRERELEASE_LINUX_DOCKER=1 runs it all the same.
set -u
first_flag=${MAKEFLAGS:-}
first_flag=${first_flag#"${first_flag%%[![:space:]]*}"}
first_flag=${first_flag%%[[:space:]]*}
case "$first_flag" in
  ""|-*|*=*) ;;
  *[nitq]*)
    echo "prerelease: make was run with -n, -i, -t or -q (MAKEFLAGS=$first_flag), so the steps would not really be tested; no stamp written" >&2
    exit 2
    ;;
esac
cd "$(dirname "$0")/.."
MAKE=${MAKE:-make}
dir=.prerelease
mkdir -p "$dir"
rm -f "$dir/stamp"
head0=$(git rev-parse HEAD)
clean0=$(git status --porcelain)
[ -z "$clean0" ] || echo "prerelease: the tree is not clean, so no stamp will be written (git status)"
# A release is never made with the web page untested: without node, Chrome or
# playwright-core those steps fail here instead of being skipped.
export A2P2_REQUIRE_NODE=1 A2P2_REQUIRE_BROWSER=1
# Nor with the network calls untraced where strace exists. Elsewhere the stamp says so.
[ "$(uname -s)" != Linux ] || export A2P2_REQUIRE_OFFLINE=1
# Nor with the history unscanned: without the patterns file public-check fails.
export A2P2_REQUIRE_PRIVATE_PATTERNS=1

linux=docker
if [ "${A2P2_PRERELEASE_LINUX_DOCKER:-}" != 1 ] && [ "$(uname -s)" = Linux ] &&
  [ "$(go env GOVERSION)" = "go$(awk '/^go /{print $2}' go.mod)" ]; then
  linux=host
  echo "prerelease: check runs the Linux tests here with go.mod's Go; check-linux skipped (A2P2_PRERELEASE_LINUX_DOCKER=1 runs it)"
fi
check_linux=()
[ "$linux" = host ] || check_linux=(check-linux/1800="$MAKE --no-print-directory check-linux")

# Each step has a wall-time budget (seconds, about one and a half times
# its time on the maintainer's Mac while other agents also ran tests; docs/TESTING.md, "The release run"): a step past it is
# stopped and fails, so a stuck step cannot hold the release for hours.
# The two chaos runs clean up their own containers within their budget.
scripts/gate.sh -l "$dir" \
  public-check/60="$MAKE --no-print-directory public-check RANGE=release" \
  check/1500="$MAKE --no-print-directory check" \
  lint/300="$MAKE --no-print-directory lint" \
  vuln/300="$MAKE --no-print-directory vuln" \
  ${check_linux[@]+"${check_linux[@]}"} \
  model/600="$MAKE --no-print-directory model" \
  model-race/900="$MAKE --no-print-directory model-race" \
  compat/900="$MAKE --no-print-directory compat" \
  offline-test/300="$MAKE --no-print-directory offline-test" \
  browser/300="$MAKE --no-print-directory browser-test BIN=$dir/a2p2" \
  fuzz/600="$MAKE --no-print-directory -j4 fuzz FUZZTIME=8s FUZZFLAGS=-parallel=1" \
  chaos/900="$MAKE --no-print-directory chaos TOPOLOGY=mesh BUDGET=840" \
  chaos-hub/1200="$MAKE --no-print-directory chaos TOPOLOGY=hub BUDGET=1140"
rc=$?
[ "$rc" = 0 ] || exit "$rc"

if [ -n "$clean0" ] || [ -n "$(git status --porcelain)" ] || [ "$(git rev-parse HEAD)" != "$head0" ]; then
  echo "prerelease: passed, but the tree was not clean or HEAD moved: no stamp"
  exit 0
fi
offline=traced
if grep -q '^gate: skip: ' "$dir/offline-test.log"; then
  offline=skipped
  echo "prerelease: offline-test was skipped here, and the stamp says so"
fi
echo "$head0 $(date -u +%Y-%m-%dT%H:%M:%SZ) offline=$offline linux=$linux" > "$dir/stamp"
echo "prerelease: stamp written for $head0 ($dir/stamp); next: make tag VERSION=vX.Y.Z"
