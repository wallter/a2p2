package main

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// A person sends this machine's fingerprint to the other admin: one line,
// in groups of four as confirm shows a joiner's.
func TestStatusFingerprintPrintsTheFullNodeIDAloneInGroupsOfFour(t *testing.T) {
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
	d := newDaemonForCLI(t)
	out, _, err := d.run(t, false, "", "status", "--fingerprint", "--json")
	var got map[string]string
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || len(got) != 2 ||
		got["fingerprint"] != node.Fingerprint(got["node"]) || len(got["node"]) != 64 {
		t.Fatalf("status --fingerprint --json: %q %v", out, err)
	}
}

// After a decision, net on shows what it did to the network, not a whole
// status (machine, requests, files, rooms): it prints printNetwork, which
// status prints first among its own lines.
func TestNetOnPrintsOnlyTheNetworkLinesAfterTheDecision(t *testing.T) {
	var out bytes.Buffer
	st := localapi.Status{Node: "ab", Name: "m", Network: localapi.Network{State: "outbound", Request: "q1"},
		Rooms: []localapi.Room{{Label: "r"}}}
	printNetwork(&out, st)
	got := out.String()
	if !strings.HasPrefix(got, "network  outbound only") || strings.Contains(got, "machine  ") ||
		strings.Contains(got, "rooms") || strings.Contains(got, "files    ") {
		t.Fatalf("net on printed %q", got)
	}
}

var idRE = regexp.MustCompile(`[0-9a-f]{8,}`)

// trace --wait returns as soon as a handled report arrives, and prints the
// trace without it when the time is out.
func TestTraceWaitReturnsWhenTheMessageIsHandledAndOtherwiseWhenTimeIsUp(t *testing.T) {
	old := traceWatchEvery
	traceWatchEvery = 20 * time.Millisecond
	t.Cleanup(func() { traceWatchEvery = old })
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, true, "", "room", "create", "r"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil { // registers bob
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "r", "--ask-handled", "hello")
	if err != nil {
		t.Fatal(err)
	}
	id := idRE.FindString(out)
	if id == "" {
		t.Fatalf("no id in %q", out)
	}
	start := time.Now()
	out, _, err = d.run(t, false, "", "trace", id, "--wait", "1")
	if err != nil || !strings.Contains(out, "handled: no report yet") || time.Since(start) < 900*time.Millisecond {
		t.Fatalf("trace --wait with nothing new: %q %v after %s", out, err, time.Since(start))
	}
	m := regexp.MustCompile(`alice@([0-9a-f]{8})`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no sender in %q", out)
	}
	shortNode := m[1]
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil { // bob reads it first
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		var ar localapi.AckResp
		if err := d.cl.Call(context.Background(), "ack", localapi.AckReq{Agent: "bob@" + shortNode, ID: id}, &ar); err != nil {
			t.Error(err)
		}
	}()
	start = time.Now()
	out, _, err = d.run(t, false, "", "trace", id, "--wait", "20")
	if err != nil || !strings.Contains(out, "handled reports") || time.Since(start) > 10*time.Second {
		t.Fatalf("trace --wait for a handled report: %q %v after %s", out, err, time.Since(start))
	}
}

// A copy report from a machine not in the first answer is news, even when
// the number of reports stays the same; one fewer is not.
func TestTraceWaitCountsANewReportingMachineAsNewsAndAMissingOneAsNot(t *testing.T) {
	cp := func(n string) localapi.Copy { return localapi.Copy{Node: n} }
	base := localapi.TraceResp{Copies: []localapi.Copy{cp("a")}}
	for _, c := range []struct {
		now  localapi.TraceResp
		want bool
	}{
		{localapi.TraceResp{Copies: []localapi.Copy{cp("a")}}, false},
		{localapi.TraceResp{Copies: []localapi.Copy{cp("a"), cp("b")}}, true},
		{localapi.TraceResp{Copies: []localapi.Copy{cp("b")}}, true},
		{localapi.TraceResp{}, false},
		{localapi.TraceResp{Handled: []localapi.Handled{{Agent: "x"}}}, true},
	} {
		if got := traceChanged(base, c.now); got != c.want {
			t.Errorf("%+v: changed %v, want %v", c.now, got, c.want)
		}
	}
}
