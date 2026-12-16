#!/usr/bin/env bash
# Exercise both scheduling paths without rebuilding the Go suite.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d "${TMPDIR:-/tmp}/a2p2timings.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
export PKGS=./... SHARD_MIN=20 SHARDS=1
export GO="$tmp/go" TIMINGS="$tmp/previous.tsv" TIMINGS_OUT="$tmp/test times.tsv"
mkdir -p "$tmp/scripts" "$tmp/internal/slow"
cp scripts/gotest.sh "$tmp/scripts/"
cd "$tmp"

cat > "$GO" <<'STUB'
#!/bin/sh
case "$1 $2" in
  "list -m") echo example ;;
  "list "*) [ "${NO_PACKAGES:-0}" = 1 ] && exit 0; printf 'example/internal/slow\nexample/fast\n' ;;
  "test "*)
    while [ "$#" -gt 0 ] && [ "$1" != -o ]; do shift; done
    if [ "$#" -eq 0 ]; then
      echo '--- PASS: TestFast (0.02s)'
      echo 'ok example/fast 0.02s'
      exit 0
    fi
    cat > "$2" <<'BIN'
#!/bin/sh
if [ "$1" = -test.list ]; then echo TestSlow; exit 0; fi
[ "${SKIP_RESULT:-0}" = 1 ] && exit 0
echo '--- PASS: TestSlow (1.23s)'
exit "${TEST_EXIT:-0}"
BIN
    chmod +x "$2" ;;
  *) exit 2 ;;
esac
STUB
chmod +x "$GO"
printf 'example/internal/slow\tTestSlow\t60.00\n' > "$TIMINGS"
cp "$TIMINGS" "$TIMINGS_OUT"
if NO_PACKAGES=1 scripts/gotest.sh > log 2>&1; then
  echo 'empty package selection reported success'; exit 1
fi
cmp "$TIMINGS" "$TIMINGS_OUT"
if TEST_EXIT=1 scripts/gotest.sh > log 2>&1; then
  echo 'failed test reported success'; exit 1
fi
cmp "$TIMINGS" "$TIMINGS_OUT" || { echo 'failed tests replaced previous timings'; exit 1; }

if SKIP_RESULT=1 scripts/gotest.sh > log 2>&1; then
  echo 'shard with a missing result reported success'; exit 1
fi
grep -q 'did not report each of its tests once' log
cmp "$TIMINGS" "$TIMINGS_OUT"

# Fail the final sort after it has emitted part of the new schedule.
REAL_SORT=$(command -v sort)
export REAL_SORT
cat > "$tmp/sort" <<'STUB'
#!/bin/sh
case "$1" in -t*) echo partial; exit 1 ;; esac
exec "$REAL_SORT" "$@"
STUB
chmod +x "$tmp/sort"
if PATH="$tmp:$PATH" scripts/gotest.sh > log 2>&1; then
  echo 'partial timing export reported success'; exit 1
fi
cmp "$TIMINGS" "$TIMINGS_OUT"
if compgen -G "$TIMINGS_OUT.*" >/dev/null; then echo 'staging file leaked'; exit 1; fi

if TIMINGS_OUT="$tmp/missing/times.tsv" scripts/gotest.sh > log 2>&1; then
  echo 'failed timing write reported success'; exit 1
fi
if grep -q 'times written' log; then echo 'incorrect timing write notice'; exit 1; fi

if TIMINGS_OUT="$tmp/internal" scripts/gotest.sh > log 2>&1; then
  echo 'directory accepted as timing file'; exit 1
fi
scripts/gotest.sh > log
printf 'example/fast\tTestFast\t0.02\nexample/internal/slow\tTestSlow\t1.23\n' > expected
tail -n +2 "$TIMINGS_OUT" | diff -u expected -
echo 'gotest-test: ok'
