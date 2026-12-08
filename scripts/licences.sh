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
# With MODULE=bridges it checks the nested bridge module instead (D94):
# its own allow-list, the a2p2-bridge binary, bridges/THIRD_PARTY_NOTICES.md.
set -eu
cd "$(dirname "$0")/.."
module=${MODULE:-}
pkg=./cmd/a2p2
allowed_direct="github.com/modelcontextprotocol/go-sdk
golang.org/x/sys
modernc.org/sqlite"
if [ "$module" = bridges ]; then
	cd bridges
	pkg=./cmd/a2p2-bridge
	allowed_direct="github.com/gorilla/websocket
github.com/slack-go/slack"
elif [ -n "$module" ]; then
	echo "licences: unknown MODULE $module" >&2; exit 2
fi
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
	printf '%s\n' $out | LC_ALL=C sort -u | paste -sd'~' - | sed 's/~/ AND /g'
}

if [ "${1:-}" = --classify ]; then classify "${2:?usage: licences.sh --classify FILE}"; exit 0; fi

# Modules compiled into any release binary, "path version" sorted. A go
# list that fails fails the whole run: a partial list must not pass.
modules() {
	mt=$(mktemp "${TMPDIR:-/tmp}/a2p2-mods.XXXXXX")
	for os in linux darwin windows; do
		for arch in amd64 arm64; do
			CGO_ENABLED=0 GOOS=$os GOARCH=$arch go list -deps \
				-f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}}{{end}}{{end}}' "$pkg" >> "$mt" \
				|| { echo "licences: go list failed for $os/$arch" >&2; rm -f "$mt"; return 1; }
		done
	done
	LC_ALL=C sort -u "$mt" | grep -v '^$'
	rm -f "$mt"
}

# primary FILE of a module: the file that states its licence.
primary() { # primary DIR
	for n in LICENSE LICENSE.md LICENSE.txt LICENCE COPYING; do
		[ -f "$1/$n" ] && { echo "$n"; return; }
	done
}

list() { # "path version spdx" for every module; fails if the module list cannot be made
	ml=$(modules) || return 1
	[ -n "$ml" ] || { echo "licences: no modules found" >&2; return 1; }
	printf '%s\n' "$ml" | while read -r path ver; do
		dir=$(go list -m -f '{{.Dir}}' "$path@$ver" 2>/dev/null || go list -m -f '{{.Dir}}' "$path")
		p=$(primary "$dir")
		if [ -z "$p" ]; then echo "$path $ver NONE"; continue; fi
		echo "$path $ver $(classify "$dir/$p")"
	done
}

types_ok() { # every type in the expression is allowed
	for t in $(printf '%s' "$1" | sed 's/ AND / /g'); do
		case " $allowed_types " in *" $t "*) ;; *) return 1 ;; esac
	done
}

generate() {
	inv=$(list) || return 1
	if [ "$module" = bridges ]; then
		cat <<'EOT'
# Third-party notices: a2p2-bridge

a2p2-bridge is licensed under the Apache License 2.0 (see LICENSE and
NOTICE at the root of the repository). The binary is statically linked and
contains the Go standard library (BSD-3-Clause, Copyright The Go Authors,
https://go.dev/LICENSE) and the modules below, whose licence texts follow.

This file is generated by `MODULE=bridges scripts/licences.sh --write`, and
`make bridges` fails when it is stale or a licence is not on the allowed
list. Do not edit it by hand.

EOT
	else
	cat <<'EOT'
# Third-party notices

a2p2 is licensed under the Apache License 2.0 (see LICENSE and NOTICE). The
release binaries are statically linked and contain the Go standard library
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
	fi
	printf '%s\n' "$inv" | while read -r path ver spdx; do
		dir=$(go list -m -f '{{.Dir}}' "$path@$ver" 2>/dev/null || go list -m -f '{{.Dir}}' "$path")
		printf '## %s %s\n\nLicence: %s\n\n' "$path" "$ver" "$spdx"
		for f in $(ls "$dir" | grep -E '^(LICEN[CS]E|COPYING|NOTICE|PATENTS)' | LC_ALL=C sort); do
			printf 'File %s:\n\n~~~~~~~~\n' "$f"
			cat "$dir/$f"
			printf '\n~~~~~~~~\n\n'
		done
	done
}

case "${1:-}" in
--list) list; exit $? ;;
--write)
	out=$(mktemp "${TMPDIR:-/tmp}/a2p2-notices.XXXXXX")
	generate > "$out" || { rm -f "$out"; echo "licences: not written" >&2; exit 1; }
	mv "$out" "$notices"; echo "licences: wrote $notices"; exit 0 ;;
"") ;;
*) echo "usage: licences.sh [--write|--list|--classify FILE]" >&2; exit 2 ;;
esac

status=0
# Direct requirements of go.mod as `go mod edit -fmt` writes it: in a
# require block or on a single require line, without "// indirect".
direct=$(go mod edit -print | awk '
	/^require \($/ { inblock = 1; next }
	inblock && /^\)/ { inblock = 0; next }
	/\/\/ indirect/ { next }
	inblock && NF >= 2 { print $1 }
	/^require [^(]/ { print $2 }')
for m in $direct; do
	if ! printf '%s\n' "$allowed_direct" | grep -qxF "$m"; then
		echo "licences: $m is a direct dependency that is not on the allow-list in scripts/licences.sh" >&2
		status=1
	fi
done

tmp=$(mktemp "${TMPDIR:-/tmp}/a2p2-licences.XXXXXX")
trap 'rm -f "$tmp"' EXIT
list > "$tmp" || { echo "licences: cannot list the compiled-in modules" >&2; exit 1; }
while read -r path ver spdx; do
	if [ "$spdx" = NONE ] || [ "$spdx" = UNKNOWN ] || ! types_ok "$spdx"; then
		echo "licences: $path $ver has licence '$spdx', which is not allowed (scripts/licences.sh)" >&2
		status=1
	else
		echo "$path $ver: $spdx"
	fi
done < "$tmp"

if [ "$status" -eq 0 ]; then
	new=$(mktemp "${TMPDIR:-/tmp}/a2p2-notices.XXXXXX")
	trap 'rm -f "$tmp" "$new"' EXIT
	generate > "$new" || { echo "licences: cannot generate the notices" >&2; exit 1; }
	if ! cmp -s "$new" "$notices"; then
		echo "licences: $notices is stale or missing: run scripts/licences.sh --write and commit it" >&2
		status=1
	fi
fi
exit $status
