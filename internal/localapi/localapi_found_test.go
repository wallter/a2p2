package localapi

// The trace of a message and its addressees. PROTOCOL 10.6 (the trace
// change U7, docs/protocol/10b-tools.md) says trace adds
//
//	to:[{"agent","node","this_machine","id_shared"?,"known_here"?,"read"?}]
//
// the signed addressees — every one naming the full machine key of the
// machine its agent is on, so a client can tell addressees apart by
// machine even when short ids collide (D65). node.Trace fills
// RecipientView.Node for every addressee; the wire must carry it.

import (
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestTraceToAddresseeCarriesItsMachineKey(t *testing.T) {
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/bob"}).ID
	m := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "hello bob", To: []string{bob}})

	// The wire as every local client receives it: a2p2 trace --json
	// prints the response unchanged.
	status, tr, raw := rawCall(t, a.c, "trace", fmt.Sprintf(`{"id":"%s"}`, m.ID))
	if status != 200 {
		t.Fatalf("trace: %d %s", status, raw)
	}
	to, ok := tr["to"].([]any)
	if !ok || len(to) != 1 {
		t.Fatalf("trace to = %v, want one addressee: %s", tr["to"], raw)
	}
	rc, ok := to[0].(map[string]any)
	if !ok {
		t.Fatalf("trace to[0] = %v: %s", to[0], raw)
	}
	if rc["node"] != a.id {
		t.Errorf("trace to[0] carries no node %q, the addressee's machine key: %s", a.id, raw)
	}
	if rc["agent"] != bob || rc["this_machine"] != true {
		t.Errorf("trace to[0] = %v, want agent %s this_machine true", rc, bob)
	}
}
