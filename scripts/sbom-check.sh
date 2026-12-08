#!/bin/sh
# Check an SBOM against the binary it describes (D84): sbom-check.sh BINARY SBOM.
# The SBOM must be SPDX 2.3 JSON that parses, and its Go packages (the purls)
# must be exactly the modules `go version -m BINARY` lists, each with its
# version, plus the main module. Run by the release build job before the
# upload and by scripts/verify-release.sh on the published files.
set -eu
bin=${1:?usage: sbom-check.sh BINARY SBOM}
sbom=${2:?usage: sbom-check.sh BINARY SBOM}
no() { echo "sbom-check: $*" >&2; exit 1; }
[ -s "$sbom" ] || no "$sbom is empty"
if command -v python3 >/dev/null 2>&1; then
	python3 -I -c 'import json,sys; d=json.load(open(sys.argv[1])); assert d["spdxVersion"]=="SPDX-2.3" and d["packages"]' "$sbom" 2>/dev/null || no "$sbom is not SPDX 2.3 JSON with packages"
else
	grep -q '"spdxVersion": "SPDX-2.3"' "$sbom" || no "$sbom is not SPDX 2.3"
fi
info=$(go version -m "$bin") || no "go version -m failed on $bin"
want=$(printf '%s\n' "$info" | awk -F'\t' '$2 == "dep" { print "pkg:golang/" $3 "@" $4 }' | LC_ALL=C sort)
mainmod=$(printf '%s\n' "$info" | awk -F'\t' '$2 == "mod" { print $3; exit }')
got=$(grep -o '"pkg:golang/[^"]*"' "$sbom" | tr -d '"' | grep -v "^pkg:golang/$mainmod@" | LC_ALL=C sort)
[ -n "$want" ] || no "the binary lists no modules"
[ "$got" = "$want" ] || no "the SBOM packages are not the modules in the binary: $(printf '%s\n%s\n' "$want" "$got" | LC_ALL=C sort | uniq -u | tr '\n' ' ')"
grep -q "\"pkg:golang/$mainmod@" "$sbom" || no "the SBOM does not list the main module $mainmod"
