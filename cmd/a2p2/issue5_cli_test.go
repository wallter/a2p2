package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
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
	ack := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		var ar localapi.AckResp
		ack <- d.cl.Call(t.Context(), "ack", localapi.AckReq{Agent: "bob@" + shortNode, ID: id}, &ar)
	}()
	start = time.Now()
	out, _, err = d.run(t, false, "", "trace", id, "--wait", "1")
	if err := <-ack; err != nil {
		t.Fatal(err)
	}
	if err != nil || !strings.Contains(out, "handled reports") || time.Since(start) > 3*time.Second {
		t.Fatalf("trace --wait for a handled report: %q %v after %s", out, err, time.Since(start))
	}
}

// A copy report from a machine not in the first answer is news, even when
// the number of reports stays the same; one fewer is not.
func TestTraceWaitCountsANewReportingMachineAsNewsAndAMissingOneAsNot(t *testing.T) {
	cp := func(n string) localapi.Copy { return localapi.Copy{Node: n} }
	base := map[string]bool{"a": true}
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

type traceCall func(context.Context, string, *localapi.TraceResp) ([]byte, error)

func (call traceCall) CallRaw(ctx context.Context, name string, req, resp any) ([]byte, error) {
	if name != "trace" {
		panic(name)
	}
	return call(ctx, req.(localapi.IDReq).ID, resp.(*localapi.TraceResp))
}

// Check the production clock with a late copy, a stalled final call and
// a cancelled caller. The text and JSON paths must use the same answer.
func TestTraceWaitKeepsLastCompleteSnapshot(t *testing.T) {
	refused := errors.New("trace refused")
	for _, tc := range []struct {
		name    string
		elapsed time.Duration
		wantErr error
	}{
		{"copy", 1900 * time.Millisecond, nil},
		{"stall", 2 * time.Second, nil},
		{"cancel", 1900 * time.Millisecond, context.Canceled},
		{"quiet", 2 * time.Second, nil},
		{"refused", 2 * time.Second, refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				calls := 0
				client := traceCall(func(ctx context.Context, id string, out *localapi.TraceResp) ([]byte, error) {
					calls++
					if calls == 1 && id != "prefix" || calls > 1 && id != "full" {
						t.Fatalf("call %d: id %q", calls, id)
					}
					out.ID = "full"
					out.Copies = []localapi.Copy{{Node: "first"}}
					if calls == 2 {
						out.ConflictingIDs = []string{"other"}
					}
					if calls == 3 {
						switch tc.name {
						case "copy":
							out.Copies[0].Node = "new"
						case "cancel":
							cancel()
							return nil, ctx.Err()
						case "refused":
							<-ctx.Done()
							return nil, refused
						case "stall":
							<-ctx.Done()
							return nil, ctx.Err()
						}
					}
					return json.Marshal(out)
				})
				raw, got, err := readTrace(ctx, client, "prefix", 2*time.Second)
				if err != tc.wantErr || calls != 3 || time.Since(start) != tc.elapsed {
					t.Fatalf("calls %d after %s: %v", calls, time.Since(start), err)
				}
				if err != nil {
					if raw != nil || got.ID != "" {
						t.Fatalf("error returned stale data: %s, %+v", raw, got)
					}
					return
				}
				encoded, _ := json.Marshal(got)
				if !bytes.Equal(raw, encoded) || len(got.Copies) != 1 || (got.Copies[0].Node == "new") != (tc.name == "copy") ||
					(len(got.ConflictingIDs) == 1) != (tc.name == "stall") {
					t.Fatalf("inconsistent trace %s, %+v", raw, got)
				}
			})
		})
	}
}
