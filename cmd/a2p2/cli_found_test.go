package main

import (
	"strings"
	"testing"
)

func TestNetCheckJSONWritesAngleBracketsAndAmpersandsAsWritten(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())

	const arg = "a<b>&c:99999999"
	out, err := cli(t, "net", "check", "--json", arg)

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
