#!/bin/sh
# Requirement I6 on Linux, with strace and GNU timeout: a2p2 makes no network
# call of its own and never changes its executable. First a session with
# networking off (the default) may not touch IPv4 or IPv6 at all. Then
# scripts/demo.sh, two machines with networking on, may reach loopback only.
# Without one of its tools it says that it skips, or fails with A2P2_REQUIRE_OFFLINE=1.
# Usage: [A2P2_TEST_CANDIDATE=/path/to/a2p2] scripts/offline-test.sh
set -u
caller=$PWD
CDPATH= cd "$(dirname "$0")/.." || exit 2
repo=$PWD
for tool in strace timeout python3 sha256sum; do
  command -v "$tool" >/dev/null 2>&1 && continue
  [ "${A2P2_REQUIRE_OFFLINE:-}" != 1 ] || { echo "offline-test: $tool is not on PATH and A2P2_REQUIRE_OFFLINE=1"; exit 1; }
  echo "gate: skip: $tool is not on PATH, so network calls were not traced"; exit 0
done

work=$(mktemp -d /tmp/a2p2-offline.XXXXXX) || exit 2
bin=$work/a2p2
cleanup() {
  [ -x "$bin" ] && A2P2_HOME="$work/off" "$bin" stop >/dev/null 2>&1
  rm -rf "${work:?}"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
die() { echo "offline-test: $*" >&2; exit 1; }

if [ -n "${A2P2_TEST_CANDIDATE:-}" ]; then
  case $A2P2_TEST_CANDIDATE in /*) src=$A2P2_TEST_CANDIDATE ;; *) src=$caller/$A2P2_TEST_CANDIDATE ;; esac
  cp "$src" "$bin" && chmod 700 "$bin" || die "cannot copy $src"
else
  CGO_ENABLED=0 ${GO:-go} build -trimpath -o "$bin" ./cmd/a2p2 || die "build failed"
fi
before=$(sha256sum "$bin" | cut -d' ' -f1)

# traced NAME CMD...: run it with every child, the daemons too, and keep
# their connections and sends in $work/NAME.calls.
traced() {
  name=$1; shift
  timeout -k 5 120 env -i HOME="$work" TMPDIR="$work" PATH=/usr/bin:/bin A2P2_HOME="$work/$name" A2P2_BIN="$bin" \
    strace -f -qq -o "$work/$name.calls" -e trace=connect,sendto,sendmsg,sendmmsg "$@" >"$work/$name.out" 2>&1 ||
    { cat "$work/$name.out" >&2; die "the $name session failed"; }
  grep -q 'sa_family=AF_UNIX' "$work/$name.calls" || die "$name: no local socket traffic in the trace"
}

traced off sh -c '"$A2P2_BIN" send --as author "offline smoke" &&
  "$A2P2_BIN" history && "$A2P2_BIN" status && "$A2P2_BIN" stop'
if grep 'sa_family=AF_INET' "$work/off.calls" >&2; then # includes AF_INET6
  die "IP activity with networking off"
fi

traced demo sh "$repo/scripts/demo.sh" --file --history
grep -q 'inet_addr("127\.0\.0\.1")' "$work/demo.calls" || die "demo: no loopback traffic in the trace"
if grep 'sa_family=AF_INET' "$work/demo.calls" | grep -vE 'inet_addr\("127\.|"::1"|"::ffff:127\.' >&2; then
  die "demo: an address that is not loopback"
fi

[ "$(sha256sum "$bin" | cut -d' ' -f1)" = "$before" ] || die "the executable changed"
echo "offline-test: ok (executable $before). No IP traffic with networking off, loopback only with it on."
