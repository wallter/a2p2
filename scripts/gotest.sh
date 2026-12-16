#!/usr/bin/env bash
# The race tests of the whole module, with the slow packages split into
# shards (docs/TESTING.md, "How make test runs").
#
#   scripts/gotest.sh                 run every test once; exit 1 on any failure
#   TIMINGS_OUT=FILE scripts/gotest.sh   also write the measured times to FILE
#
# A package whose tests took 20 seconds or more in total by
# [`scripts/test-timings.tsv`](../scripts/test-timings.tsv) is split into
# shards, because Go runs the top-level tests of one package one after
# another:
#
# - the package's test binary is compiled once (`go test -race -c`), and
#   its tests, fuzz targets and examples are listed with `-test.list`;
# - the longest recorded tests are placed first, each on the least
#   loaded shard; tests with no recorded time are dealt round-robin;
# - each shard is one process of that binary, run in the package
#   directory with its own `TMPDIR` and `-test.run` set to an anchored
#   alternation of its names (`^(TestA|TestB)$`, which also runs their
#   subtests);
# - the runner fails if the shards together are not exactly the listed
#   tests, or if a shard that exited 0 did not report each of its tests
#   once (`--- PASS`, `--- FAIL` or `--- SKIP` in `-test.v` output).
#
# A package gets as many shards as its recorded total needs for shards of
# about max(20 s, its longest test), at most `SHARDS`, and at most `JOBS`
# shards run at once (default `SHARDS`), the longest planned first. Every
# other package runs in one `go test -p 4`, at the same time as the
# shards. `SHARDS` defaults to the number of CPUs, at most 12; the
# pull-request job uses 2 and `make check-linux` 8. Before December 2026
# every slow package got `SHARDS` shards and they all ran at once: with
# ten slow packages `make prerelease` ran about 120 race-detector
# processes on the Mac and 80 in the 8-CPU container at the same time,
# and tests failed at their 10 s deadlines (2282 s, failed, on
# 2026-12-07). `make test-timings` runs the tests and rewrites the
# timings file; run it when tests are added or become slower, so that
# the shards stay balanced and a package that has grown past 20 seconds
# is sharded. A missing or stale entry changes only how the tests are
# grouped, never which run.
#
# Environment: GO (go), SHARDS (default: CPUs, at most 12), JOBS (SHARDS),
# SHARD_MIN (20), TIMINGS (scripts/test-timings.tsv), TIMINGS_OUT (unset),
# PKGS (./...), RACE (1; 0 leaves the race detector out: make quick).
set -uo pipefail
cd "$(dirname "$0")/.."
GO=${GO:-go}
ncpu=$(getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 2)
SHARDS=${SHARDS:-$(( ncpu < 12 ? ncpu : 12 ))}
[ "$SHARDS" -ge 1 ] || SHARDS=1
JOBS=${JOBS:-$SHARDS}
[ "$JOBS" -ge 1 ] || JOBS=1
SHARD_MIN=${SHARD_MIN:-20}
TIMINGS=${TIMINGS:-scripts/test-timings.tsv}
PKGS=${PKGS:-./...}
TIMEOUT=30m
# make check never sets RACE=0.
race=-race; [ "${RACE:-1}" != 0 ] || race=

work=$(mktemp -d "${TMPDIR:-/tmp}/a2p2test.XXXXXX") || exit 2
staged=""
cleanup() {
  rm -rf "$work"
  if [ -n "$staged" ]; then rm -rf -- "$staged"; fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM

mod=$($GO list -m)
all=$($GO list $PKGS) || exit 2
if [ -z "$all" ]; then echo "gotest: no packages matched $PKGS" >&2; exit 2; fi
[ -f "$TIMINGS" ] || : > "$work/empty.tsv"
[ -f "$TIMINGS" ] || TIMINGS=$work/empty.tsv

# Packages to shard: listed in the timings file with a total at or above
# SHARD_MIN seconds, and part of this run.
# Slowest first, so that its shards start first.
slow=$(awk -F'\t' -v min="$SHARD_MIN" '!/^#/ && NF >= 3 { t[$1] += $3 } END { for (p in t) if (t[p] >= min) printf "%d %s\n", t[p], p }' "$TIMINGS" | sort -rn | cut -d' ' -f2)
sharded=""; rest=""
for p in $slow; do
  if grep -qxF -- "$p" <<< "$all"; then sharded="$sharded $p"; fi
done
for p in $all; do
  grep -qxF -- "$p" <<< "$slow" || rest="$rest $p"
done

# Parse `go test -v` output on stdin into "package<TAB>test<TAB>seconds" for
# top-level tests. $1 is the package when the output is one test binary's;
# otherwise the "ok"/"FAIL" line that ends each package's block names it.
times() {
  awk -v pkg="${1:-}" '
    /^--- (PASS|FAIL|SKIP): [^ \/]+ \([0-9.]+s\)$/ {
      name = $3; d = $4; gsub(/[()s]/, "", d); n++; tn[n] = name; td[n] = d; next }
    /^(ok|FAIL)[ \t]+[^ \t]+[ \t]/ && pkg == "" {
      for (i = 1; i <= n; i++) printf "%s\t%s\t%s\n", $2, tn[i], td[i]; n = 0; next }
    END { if (pkg != "") for (i = 1; i <= n; i++) printf "%s\t%s\t%s\n", pkg, tn[i], td[i] }'
}

pids=(); names=(); logs=(); manifests=(); packages=()
start_job() { # name log expected-test-list package command...
  local name=$1 log=$2
  manifests+=("$3"); packages+=("$4"); shift 4
  ( "$@" > "$log" 2>&1; rc=$?; date +%s > "$log.end"; exit $rc ) &
  pids+=($!); names+=("$name"); logs+=("$log")
}
# Shards wait in a queue (q_*) and start, the longest planned first, while
# fewer than JOBS of them run.
q_name=(); q_log=(); q_secs=(); q_rel=(); q_bin=(); q_re=(); q_nf=(); q_pkg=()

fail=0
t0=$(date +%s)
note() { echo "gotest: $*"; }

# Every other package in one go test, as before, started first so that it
# runs while the slow packages compile.
if [ -n "${rest// /}" ]; then
  start_job "other packages" "$work/rest.log" "" "" $GO test $race -count=1 -timeout "$TIMEOUT" -p 4 -v $rest
fi

# Compile the sharded packages at the same time, then list each one's
# tests and split them.
cpids=()
for p in $sharded; do
  rel=${p#"$mod"}; rel=.${rel}; [ "$rel" = . ] && rel=./
  key=$(printf '%s' "$rel" | tr '/.' '__')
  ( $GO test $race -c -o "$work/$key.test" "$rel" > "$work/$key.build.log" 2>&1; echo $? > "$work/$key.build.rc" ) &
  cpids+=($!)
done
[ "${#cpids[@]}" = 0 ] || wait "${cpids[@]}"
for p in $sharded; do
  rel=${p#"$mod"}; rel=.${rel}; [ "$rel" = . ] && rel=./
  key=$(printf '%s' "$rel" | tr '/.' '__')
  bin=$work/$key.test
  if [ "$(cat "$work/$key.build.rc" 2>/dev/null)" != 0 ]; then
    note "FAIL build of $p"; cat "$work/$key.build.log"; fail=1; continue
  fi
  if [ ! -x "$bin" ]; then note "$p has no tests"; continue; fi
  (cd "$rel" && "$bin" -test.list '.*') > "$work/$key.list" 2> "$work/$key.list.err" || {
    note "FAIL listing the tests of $p"; cat "$work/$key.list.err"; fail=1; continue; }
  # Benchmarks do not run without -bench; tests, fuzz seeds and examples do.
  grep -E '^(Test|Fuzz|Example)' "$work/$key.list" | sort > "$work/$key.names"
  total=$(wc -l < "$work/$key.names" | tr -d ' ')
  [ "$total" -gt 0 ] || { note "$p lists no tests"; continue; }
  # Groups of about max(SHARD_MIN, the longest test) seconds, at most SHARDS.
  n=$(awk -F'\t' -v pkg="$p" -v min="$SHARD_MIN" -v cap="$SHARDS" '
    $1 == pkg { t += $3; if ($3 > l) l = $3 }
    END { g = (l > min ? l : min); n = int((t + g - 1) / g); if (n < 1) n = 1; if (n > cap) n = cap; print n }' "$TIMINGS")
  [ "$n" -le "$total" ] || n=$total
  # Longest recorded first onto the least loaded shard, then unknown tests
  # round-robin. Output: shard<TAB>name.
  awk -F'\t' -v pkg="$p" -v n="$n" '
    FNR == NR { if ($1 == pkg) d[$2] = $3 + 0; next }
    { if ($0 in d) { k++; kn[k] = $0 } else { u++; un[u] = $0 } }
    END {
      for (i = 2; i <= k; i++) { x = kn[i]; j = i - 1
        while (j > 0 && (d[kn[j]] < d[x] || (d[kn[j]] == d[x] && kn[j] > x))) { kn[j+1] = kn[j]; j-- }
        kn[j+1] = x }
      for (s = 1; s <= n; s++) load[s] = 0
      for (i = 1; i <= k; i++) { b = 1
        for (s = 2; s <= n; s++) if (load[s] < load[b]) b = s
        load[b] += d[kn[i]]; print b "\t" kn[i] }
      for (i = 1; i <= u; i++) print ((i - 1) % n) + 1 "\t" un[i]
    }' "$TIMINGS" "$work/$key.names" > "$work/$key.plan"
  # Every listed test is in exactly one shard.
  if [ "$(cut -f2 "$work/$key.plan" | sort)" != "$(cat "$work/$key.names")" ]; then
    note "FAIL the shards of $p are not exactly its $total tests"; fail=1; continue
  fi
  for s in $(seq 1 "$n"); do
    awk -F'\t' -v s="$s" '$1 == s { print $2 }' "$work/$key.plan" | sort > "$work/$key.$s.names"
    [ -s "$work/$key.$s.names" ] || continue
    re="^($(paste -sd'|' "$work/$key.$s.names"))\$"
    secs=$(awk -F'\t' -v s="$s" 'FNR == NR { d[$2] = $3; next } $1 == s { t += d[$2] } END { printf "%d", t }' \
      <(awk -F'\t' -v pkg="$p" '$1 == pkg' "$TIMINGS") "$work/$key.plan")
    q_name+=("$p shard $s/$n"); q_log+=("$work/$key.$s.log"); q_secs+=("$secs"); q_rel+=("$rel")
    q_bin+=("$bin"); q_re+=("$re"); q_nf+=("$work/$key.$s.names"); q_pkg+=("$p")
  done
  note "$p: $total tests in $n shards"
done

# Start the queued shards, the longest planned first, at most JOBS at once.
order=$(for i in "${!q_name[@]}"; do echo "${q_secs[$i]} $i"; done | sort -rn | cut -d' ' -f2)
note "${#q_name[@]} shards, at most $JOBS at once"
running=()
for i in $order; do
  while :; do
    alive=()
    for p_ in "${running[@]+"${running[@]}"}"; do kill -0 "$p_" 2>/dev/null && alive+=("$p_"); done
    running=("${alive[@]+"${alive[@]}"}")
    [ "${#running[@]}" -lt "$JOBS" ] && break
    sleep 0.2
  done
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/a2p2s.XXXXXX")
  start_job "${q_name[$i]}" "${q_log[$i]}" "${q_nf[$i]}" "${q_pkg[$i]}" \
    env TMPDIR="$tmp" sh -c 'cd "$1" && "$2" -test.paniconexit0 -test.count=1 -test.timeout="$3" -test.v -test.run "$4"; rc=$?; rm -rf "$5"; exit $rc' \
    sh "${q_rel[$i]}" "${q_bin[$i]}" "$TIMEOUT" "${q_re[$i]}" "$tmp"
  running+=("${pids[$((${#pids[@]} - 1))]}")
done

for i in "${!pids[@]}"; do
  if wait "${pids[$i]}"; then rc=0; else rc=$?; fi
  log=${logs[$i]}; name=${names[$i]}
  nf=${manifests[$i]}; pk=${packages[$i]}
  if [ "$rc" = 0 ] && [ -n "$nf" ]; then
    # A shard that passed reported each of its tests exactly once.
    got=$(times "$pk" < "$log" | cut -f2 | sort)
    if [ "$got" != "$(cat "$nf")" ]; then
      rc=1; echo "gotest: $name exited 0 but did not report each of its tests once" >> "$log"
    fi
  fi
  if [ "$rc" = 0 ]; then
    note "ok   $name ($(( $(cat "$log.end" 2>/dev/null || date +%s) - t0 ))s)"
  else
    fail=1; note "FAIL $name (exit $rc); its output:"
    grep -v -E '^(=== (RUN|PAUSE|CONT|NAME)|--- PASS: |    --- PASS: )' "$log" | sed -n '1,4000p'
  fi
done

if [ "$fail" != 0 ]; then
  echo "gotest: FAIL"; exit 1
fi

# Keep the last good schedule until all jobs and the complete export pass.
# Stage beside the destination so the rename stays on one filesystem.
write_timings() {
  echo "# package<TAB>test<TAB>seconds under -race, written by make test-timings; scripts/gotest.sh shards by it" || return 1
  for i in "${!pids[@]}"; do
    times "${packages[$i]}" < "${logs[$i]}" || return 1
  done | sort -t"$(printf '\t')" -k1,1 -k2,2
}

if [ -n "${TIMINGS_OUT:-}" ]; then
  if [ -d "$TIMINGS_OUT" ] || ! staged=$(mktemp -d "$TIMINGS_OUT.XXXXXX") ||
     ! write_timings > "$staged/times" || ! mv -f -- "$staged/times" "$TIMINGS_OUT"; then
    note "FAIL writing timings to $TIMINGS_OUT"; exit 1
  fi
  note "times written to $TIMINGS_OUT"
fi
echo "gotest: ok"
