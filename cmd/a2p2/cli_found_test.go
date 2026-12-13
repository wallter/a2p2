package main

// The --json of net check HOST:PORT writes '<', '>' and '&' as they are:
// the CLI's JSON rule is "escaped by JSON's rules only" (PROTOCOL 07),
// the helper that states it is writeJSON's (print.go), and every other
// CLI --json output keeps that rule. json.Marshal would HTML-escape the
// three, so the address a person typed reads differently here than in
// any other --json output of this machine.

import (
	"strings"
	"testing"
)

func TestNetCheckJSONWritesAngleBracketsAndAmpersandsAsWritten(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir()) // these forms use no daemon
	// The port is out of range, so the address is not host:port and
	// nothing is dialled and no name looked up.
	const arg = "a<b>&c:99999999"
	out, err := cli(t, "net", "check", "--json", arg)
	// The address did not answer, so the check fails as it must (D109).
	if err == nil || !strings.Contains(err.Error(), "did not answer as an a2p2 machine") {
		t.Fatalf("net check --json: %v", err)
	}
	for _, esc := range []string{`\u003c`, `\u003e`, `\u0026`} {
		if strings.Contains(out, esc) {
			t.Fatalf("--json HTML-escaped the address as %s: %q", esc, out)
		}
	}
	if !strings.Contains(out, arg) {
		t.Fatalf("--json does not write the address as it is: %q", out)
	}
}
