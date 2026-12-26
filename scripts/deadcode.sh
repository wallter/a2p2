#!/bin/sh
# Fails on a function ./cmd/a2p2 can reach on none of linux, darwin and windows
# and scripts/deadcode-allow.txt does not name. DEADCODE=/path uses a built tool.
set -eu
export LC_ALL=C
cd "$(dirname "$0")/.."
version=v0.54.0
allow=scripts/deadcode-allow.txt
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

tool=${DEADCODE:-}
if [ -z "$tool" ]; then
	# Built for this machine first: GOOS below chooses what is analysed.
	GOBIN=$work ${GO:-go} install "golang.org/x/tools/cmd/deadcode@$version"
	tool=$work/deadcode
fi

n=0
for os in linux darwin windows; do
	GOOS=$os CGO_ENABLED=0 "$tool" ./cmd/a2p2 >"$work/$os"
	sed -E 's/^([^:]+):[0-9]+:[0-9]+: unreachable func: /\1 /' "$work/$os" >>"$work/all"
done
tr '\\' '/' <"$work/all" | sort | uniq -c | awk '$1 == 3 { print $2, $3 }' >"$work/dead"
sed -e 's/#.*//' "$allow" | awk 'NF { print $1, $2 }' | sort >"$work/allowed"
sort -o "$work/dead" "$work/dead"

new=$(comm -23 "$work/dead" "$work/allowed")
stale=$(comm -13 "$work/dead" "$work/allowed")
if [ -n "$new" ]; then
	echo "deadcode: the program cannot reach these on any system:"
	echo "$new" | sed 's/^/  /'
	echo "Delete them. If only tests need one, move it into a _test.go file (export_test.go"
	echo "for an unexported field); if tests of another package need it, add a line with"
	echo "the reason to $allow. If the program should call it, call it."
	n=1
fi
if [ -n "$stale" ]; then
	echo "deadcode: these lines of $allow are no longer needed; remove them:"
	echo "$stale" | sed 's/^/  /'
	n=1
fi
exit $n
