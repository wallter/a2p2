#!/bin/sh
# Requirement I4 and the third-party notices (docs/RELEASING.md, D84).
#
#   scripts/licences.sh            check (make licences, part of make check)
#   scripts/licences.sh --write    regenerate THIRD_PARTY_NOTICES.md
#   scripts/licences.sh --list     print "module version SPDX-expression", one per line
#   scripts/licences.sh --classify FILE    print the SPDX expression a licence text matches
#
# The check fails when
#   - go.mod requires a direct dependency that is not on the allow-list of
#     direct dependencies below (adding one means a DECISIONS.md entry and a
#     line here);
#   - the build selects a different modernc.org/libc than SQLite requires;
#   - a module compiled into any release binary (the union of `go list -deps
#     ./cmd/a2p2` over the six release targets, CGO off) has a licence that
#     is not one of the allowed SPDX types, or has no licence file;
#   - THIRD_PARTY_NOTICES.md is not what --write would produce now (a
#     dependency was added, changed or removed without regenerating it).
# The notices file holds the full text of every licence file at the root of
# each such module, which BSD, MIT and Apache-2.0 require for binary
# redistribution. The licence type is read from the text, not from a
# registry. Works offline once the module cache holds the dependencies.
# Environment: NOTICES (default THIRD_PARTY_NOTICES.md) names the file.
set -eu
export LC_ALL=C
cd "$(dirname "$0")/.."
pkg=./cmd/a2p2
allowed_direct="github.com/modelcontextprotocol/go-sdk
golang.org/x/sys
modernc.org/sqlite"
notices=${NOTICES:-THIRD_PARTY_NOTICES.md}
# Licences that may be compiled in. MPL, LGPL, GPL and the like are not on
# it: a new type is a decision, recorded in DECISIONS.md.
allowed_types="Apache-2.0 BSD-2-Clause BSD-3-Clause ISC MIT MIT-0"

classify() { # classify FILE: SPDX expression of the licence texts found in FILE
	f=$1
	out=""
	if grep -q 'Apache License' "$f" && grep -q 'Version 2.0' "$f"; then out="$out Apache-2.0"; fi
	if grep -qi 'Permission is hereby granted, free of charge' "$f"; then
		# MIT No Attribution (MIT-0) has no "above copyright notice" condition.
		if grep -qi 'above copyright notice' "$f"; then out="$out MIT"; else out="$out MIT-0"; fi
	fi
	if grep -q 'Redistribution and use in source and binary forms' "$f"; then
		if grep -qiE 'neither the name|may be used to endorse' "$f"; then out="$out BSD-3-Clause"; else out="$out BSD-2-Clause"; fi
	fi
	if grep -qE 'Permission to use, copy, modify, and/or distribute|Permission to use, copy, modify, and distribute this software for any' "$f"; then out="$out ISC"; fi
	if [ -z "$out" ]; then echo UNKNOWN; return; fi
	printf '%s\n' $out | sort -u | paste -sd'~' - | sed 's/~/ AND /g'
}

if [ "${1:-}" = --classify ]; then classify "${2:?usage: licences.sh --classify FILE}"; exit 0; fi

case "${1:-}" in
""|--list|--write) ;;
*) echo "usage: licences.sh [--write|--list|--classify FILE]" >&2; exit 2 ;;
esac

# Use each target's resolved module directory. Keep it private to this run:
# the public --list format feeds sbom.sh and must not include local paths.
# Stage writes beside the destination so the final rename is atomic.
base=${TMPDIR:-/tmp}
if [ "${1:-}" = --write ]; then
	[ ! -d "$notices" ] || { echo "licences: $notices is a directory" >&2; exit 1; }
	base=$(dirname "$notices")
fi
work=$(mktemp -d "$base/.a2p2-licences.XXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
tab=$(printf '\t')
for os in linux darwin windows; do
	for arch in amd64 arm64; do
		CGO_ENABLED=0 GOOS=$os GOARCH=$arch go list -deps \
			-f '{{with .Module}}{{if not .Main}}{{printf "%s\t%s\t%s" .Path .Version .Dir}}{{end}}{{end}}' "$pkg" >> "$work/packages" \
			|| { echo "licences: go list failed for $os/$arch" >&2; exit 1; }
	done
done
sort -u "$work/packages" > "$work/modules"
[ -s "$work/modules" ] || { echo "licences: no modules found" >&2; exit 1; }

# primary FILE of a module: the file that states its licence.
primary() { # primary DIR
	for n in LICENSE LICENSE.md LICENSE.txt LICENCE COPYING; do
		if [ -f "$1/$n" ]; then echo "$n"; return; fi
	done
}

while IFS="$tab" read -r path ver dir; do
	[ -n "$path" ] && [ -n "$ver" ] && [ -d "$dir" ] || { echo "licences: incomplete module information for $path" >&2; exit 1; }
	p=$(primary "$dir")
	spdx=NONE
	if [ -n "$p" ]; then spdx=$(classify "$dir/$p"); fi
	[ -n "$spdx" ] || { echo "licences: empty classification for $path" >&2; exit 1; }
	printf '%s\t%s\t%s\t%s\n' "$path" "$ver" "$spdx" "$dir"
done < "$work/modules" > "$work/inventory"

if [ "${1:-}" = --list ]; then
	awk -F "$tab" '{print $1, $2, $3}' "$work/inventory"
	exit 0
fi

types_ok() { # every type in the expression is allowed
	[ -n "$1" ] || return 1
	for t in $(printf '%s' "$1" | sed 's/ AND / /g'); do
		case " $allowed_types " in *" $t "*) ;; *) return 1 ;; esac
	done
}

generate() {
	cat <<'EOT'
# Third-party notices

a2p2 is licensed under the Apache License 2.0 (see LICENSE and NOTICE). The
release binaries contain the Go standard library
(BSD-3-Clause, Copyright The Go Authors, https://go.dev/LICENSE) and the
modules below. Their licence texts follow, as the licences require for
redistribution in binary form.

The Model Context Protocol Go SDK is moving from the MIT licence to
Apache-2.0: its LICENSE says contributions are Apache-2.0 where the author
agreed to it and MIT where not, so both texts are kept below. Apache-2.0
section 4(d) asks for a module's NOTICE file; none of these modules has one.

This file is generated by `scripts/licences.sh --write` from the modules
compiled into the release binaries, and `make licences` fails when it is
stale or a licence is not on the allowed list (Apache-2.0, BSD-2-Clause,
BSD-3-Clause, ISC, MIT, MIT-0). Do not edit it by hand.

EOT
	while IFS="$tab" read -r path ver spdx dir; do
		printf '## %s %s\n\nLicence: %s\n\n' "$path" "$ver" "$spdx"
		for file in "$dir"/COPYING* "$dir"/LICENCE* "$dir"/LICENSE* "$dir"/NOTICE* "$dir"/PATENTS*; do
			[ -f "$file" ] || continue
			printf 'File %s:\n\n~~~~~~~~\n' "${file##*/}"
			cat "$file"
			printf '\n~~~~~~~~\n\n'
		done
	done < "$work/inventory"
}

status=0
# Direct requirements of go.mod as `go mod edit -fmt` writes it: in a
# require block or on a single require line, without "// indirect".
go mod edit -print > "$work/mod"
direct=$(awk '
	/^require \($/ { inblock = 1; next }
	inblock && /^\)/ { inblock = 0; next }
	/\/\/ indirect/ { next }
	inblock && NF >= 2 { print $1 }
	/^require [^(]/ { print $2 }' "$work/mod")
for m in $direct; do
	if ! printf '%s\n' "$allowed_direct" | grep -qxF "$m"; then
		echo "licences: $m is a direct dependency that is not on the allow-list in scripts/licences.sh" >&2
		status=1
	fi
done

sqlite=
libc=
while IFS="$tab" read -r path ver spdx dir; do
	case "$path" in
		modernc.org/sqlite) sqlite=$dir ;;
		modernc.org/libc) libc=$ver ;;
	esac
	if [ "$spdx" = NONE ] || [ "$spdx" = UNKNOWN ] || ! types_ok "$spdx"; then
		echo "licences: $path $ver has licence '$spdx', which is not allowed (scripts/licences.sh)" >&2
		status=1
	elif [ "${1:-}" != --write ]; then
		echo "$path $ver: $spdx"
	fi
done < "$work/inventory"

# SQLite documents an exact libc dependency. Go can select a higher
# version even when the module graph is tidy and the build passes.
if [ -n "$sqlite" ]; then
	want=$(awk '
		$1 == "require" && $2 == "modernc.org/libc" { print $3 }
		$1 == "require" && $2 == "(" { inblock = 1; next }
		$1 == ")" { inblock = 0; next }
		inblock && $1 == "modernc.org/libc" { print $2 }
	' "$sqlite/go.mod")
	if [ -z "$want" ] || [ "$libc" != "$want" ]; then
		echo "licences: modernc.org/sqlite requires modernc.org/libc ${want:-unknown}, build selected ${libc:-none}. Check the SQLite go.mod before updating libc." >&2
		status=1
	fi
fi
[ "$status" -eq 0 ] || exit "$status"
generate > "$work/notices"
if [ "${1:-}" = --write ]; then
	mv "$work/notices" "$notices"
	echo "licences: wrote $notices"
elif ! cmp -s "$work/notices" "$notices"; then
	echo "licences: $notices is stale or missing: run scripts/licences.sh --write and commit it" >&2
	exit 1
fi
