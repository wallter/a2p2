package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestStatusFingerprintPrintsTheFullNodeIDAloneInGroupsOfFour(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	out, _, err := d.run(t, false, "", "status", "--fingerprint")
	line := strings.TrimSuffix(out, "\n")
	if err != nil || !regexp.MustCompile(`^([0-9a-f]{4} ){15}[0-9a-f]{4}$`).MatchString(line) {
		t.Fatalf("status --fingerprint: %q %v", out, err)
	}
	full, _, err := d.run(t, false, "", "status", "--json")
	if err != nil || !strings.Contains(full, `"node": "`+strings.ReplaceAll(line, " ", "")+`"`) && !strings.Contains(full, `"node":"`+strings.ReplaceAll(line, " ", "")+`"`) {
		t.Fatalf("the fingerprint is not this machine's node id: %q vs %q %v", line, full, err)
	}
	if line != node.Fingerprint(strings.ReplaceAll(line, " ", "")) {
		t.Fatalf("not grouped as confirm groups it: %q", line)
	}
}

func TestStatusFingerprintWithJSONPrintsOnlyTheNodeAndTheFingerprint(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	out, _, err := d.run(t, false, "", "status", "--fingerprint", "--json")
	var got map[string]string
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || len(got) != 2 ||
		got["fingerprint"] != node.Fingerprint(got["node"]) || len(got["node"]) != 64 {
		t.Fatalf("status --fingerprint --json: %q %v", out, err)
	}
}
