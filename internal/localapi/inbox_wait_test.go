package localapi

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// D117 through the local API: the new request fields, the unchanged answer
// keys, and listening in status and on the agent board.

func TestInboxRequestFiltersAndKeepsTheAnswerKeys(t *testing.T) {
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/a"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	first := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "old", To: []string{bob}})
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "DONE: it", To: []string{bob}})
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "chat", To: []string{bob}})
	got := call[InboxResp](t, a.c, "inbox_wait", InboxReq{Agent: bob, After: first.ID, First: []string{"DONE:"}, From: []string{"alice"}})
	if len(got.Entries) != 1 || got.Entries[0].Text != "DONE: it" || got.ThreadNew {
		t.Fatalf("%+v", got)
	}
	_, m, raw := rawCall(t, a.c, "inbox", `{"agent":"`+bob+`"}`)
	for _, k := range []string{"entries", "waiting"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("key %q missing: %s", k, raw)
		}
	}
	if _, ok := m["thread_new"]; ok {
		t.Fatalf("thread_new is only added when true: %s", raw)
	}
	var e struct{ Entries []map[string]any }
	if err := json.Unmarshal([]byte(raw), &e); err != nil || len(e.Entries) == 0 {
		t.Fatal(err, raw)
	}
	for _, k := range []string{"id", "from", "from_node", "to", "text"} {
		if _, ok := e.Entries[0][k]; !ok {
			t.Errorf("entry key %q missing: %v", k, e.Entries[0])
		}
	}
	userError(t, a.c, "inbox_wait", InboxReq{Agent: bob, After: "0123456789abcdef0123456789abcdef"})
	// The plain route takes none of the options, so an older daemon that
	// lacks inbox_wait cannot be mistaken for one that applies them.
	userError(t, a.c, "inbox", InboxReq{Agent: bob, First: []string{"DONE"}})
}

func TestStatusAndTheAgentBoardShowAnAgentListeningWhileItsWaitIsOpen(t *testing.T) {
	a, _ := newPair(t)
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	if err := a.c.ReportAgentStatus(context.Background(), AgentStatusReq{Agent: "bob", State: "waiting"}); err != nil {
		t.Fatal(err)
	}
	listening := func() (status, board bool) {
		st := call[Status](t, a.c, "status", StatusReq{})
		for _, x := range st.Agents {
			if x.Label == "bob" {
				status = x.Listening
			}
		}
		vs, err := a.c.AgentStatuses(context.Background(), false)
		if err != nil || len(vs) != 1 {
			t.Fatalf("%+v %v", vs, err)
		}
		return status, vs[0].Listening
	}
	if s, b := listening(); s || b {
		t.Fatal("listening before any wait")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.c.Call(ctx, "inbox", InboxReq{Agent: bob, WaitMS: 60000}, nil)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if s, b := listening(); s && b {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never listening")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !call[node.AgentIdentity](t, a.c, "identity", IdentityReq{Agent: bob}).Listening {
		t.Error("identity missed open wait")
	}
	cancel()
	<-done
	for {
		if s, b := listening(); !s && !b {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("still listening after the wait was cancelled")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
