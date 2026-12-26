#!/bin/sh
# Write an SPDX 2.3 JSON SBOM of a built a2p2 binary to stdout (D84).
#
#   scripts/sbom.sh dist/a2p2_linux_amd64 v1.2.3 > dist/sbom.spdx.json
#
# The packages are the modules the Go linker recorded in the binary
# (`go version -m`), so the file describes what was compiled in, not what
# go.mod mentions. The release builds with `-trimpath` and without VCS
# stamping, so the list is the same for every target except the platform
# modules. Licence expressions come from `scripts/licences.sh --list` when
# the module is in it, else NOASSERTION. No dependency beyond the go tool
# and POSIX sh. Set SOURCE_DATE_EPOCH to fix the creation time.
set -eu
cd "$(dirname "$0")/.."
bin=${1:?usage: sbom.sh BINARY VERSION}
ver=${2:?usage: sbom.sh BINARY VERSION}
bin=$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")
if command -v sha256sum >/dev/null 2>&1; then sum=$(sha256sum < "$bin"); else sum=$(shasum -a 256 < "$bin"); fi
sum=${sum%% *}
epoch=${SOURCE_DATE_EPOCH:-$(date +%s)}
created=$(date -u -r "$epoch" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -d "@$epoch" +%Y-%m-%dT%H:%M:%SZ)
lic=$(mktemp "${TMPDIR:-/tmp}/a2p2-sbom.XXXXXX")
trap 'rm -f "$lic"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
scripts/licences.sh --list > "$lic" 2>/dev/null || : > "$lic"

go version -m "$bin" | awk -F'\t' -v ver="$ver" -v sum="$sum" -v created="$created" -v licfile="$lic" '
function q(s) { gsub(/\\/, "\\\\", s); gsub(/"/, "\\\"", s); return "\"" s "\"" }
function pkg(id, name, version, purl, license, comment,   s) {
	s = "    {\n      \"SPDXID\": " q(id) ",\n      \"name\": " q(name) ",\n      \"versionInfo\": " q(version) ",\n"
	s = s "      \"downloadLocation\": \"NOASSERTION\",\n      \"filesAnalyzed\": false,\n"
	s = s "      \"licenseConcluded\": \"NOASSERTION\",\n      \"licenseDeclared\": " q(license) ",\n"
	s = s "      \"copyrightText\": \"NOASSERTION\",\n"
	if (comment != "") s = s "      \"comment\": " q(comment) ",\n"
	s = s "      \"externalRefs\": [{\"referenceCategory\": \"PACKAGE-MANAGER\", \"referenceType\": \"purl\", \"referenceLocator\": " q(purl) "}]\n    }"
	return s
}
BEGIN {
	while ((getline line < licfile) > 0) { split(line, f, " "); l = f[3]; for (i = 4; i in f; i++) l = l " " f[i]; lic[f[1] " " f[2]] = l }
}
$2 == "mod" && mainpath == "" { mainpath = $3 }
$2 == "dep" { n++; dpath[n] = $3; dver[n] = $4 }
END {
	if (mainpath == "") { print "sbom: no build information in the binary" > "/dev/stderr"; exit 1 }
	print "{"
	print "  \"spdxVersion\": \"SPDX-2.3\","
	print "  \"dataLicense\": \"CC0-1.0\","
	print "  \"SPDXID\": \"SPDXRef-DOCUMENT\","
	print "  \"name\": " q("a2p2 " ver) ","
	print "  \"documentNamespace\": " q("https://github.com/wallter/a2p2/releases/" ver "/sbom-" sum) ","
	print "  \"creationInfo\": {\"created\": " q(created) ", \"creators\": [\"Tool: a2p2-scripts/sbom.sh\"]},"
	print "  \"documentDescribes\": [\"SPDXRef-a2p2\"],"
	print "  \"packages\": ["
	out = pkg("SPDXRef-a2p2", "a2p2", ver, "pkg:golang/" mainpath "@" ver, "Apache-2.0", "Main module " mainpath "; SHA-256 of the analysed binary: " sum)
	rel = "    {\"spdxElementId\": \"SPDXRef-DOCUMENT\", \"relationshipType\": \"DESCRIBES\", \"relatedSpdxElement\": \"SPDXRef-a2p2\"}"
	for (i = 1; i <= n; i++) {
		k = dpath[i] " " dver[i]
		l = (k in lic) ? lic[k] : "NOASSERTION"
		if (l == "NONE" || l == "UNKNOWN") l = "NOASSERTION"
		id = "SPDXRef-Package-" i
		out = out ",\n" pkg(id, dpath[i], dver[i], "pkg:golang/" dpath[i] "@" dver[i], l, "")
		rel = rel ",\n    {\"spdxElementId\": \"SPDXRef-a2p2\", \"relationshipType\": \"DEPENDS_ON\", \"relatedSpdxElement\": " q(id) "}"
	}
	print out
	print "  ],"
	print "  \"relationships\": ["
	print rel
	print "  ]"
	print "}"
}'
