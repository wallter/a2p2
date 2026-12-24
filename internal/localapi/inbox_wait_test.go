package localapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestInboxRequestFiltersAndKeepsTheAnswerKeys(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/a"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "old", To: []string{bob}})
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "DONE: it", To: []string{bob}})
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "chat", To: []string{bob}})
	got := call[InboxResp](t, a.c, "inbox", InboxReq{Agent: bob, First: []string{"DONE:"}, From: []string{"alice"}})
	if len(got.Entries) != 1 || got.Entries[0].Text != "DONE: it" {
		t.Fatalf("%+v", got)
	}
	_, m, raw := rawCall(t, a.c, "inbox", `{"agent":"`+bob+`"}`)
	for _, k := range []string{"entries", "waiting"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("key %q missing: %s", k, raw)
		}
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
}

func TestStatusAndTheAgentBoardShowAnAgentListeningWhileItsWaitIsOpen(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	listening := func() bool {
		st := call[Status](t, a.c, "status", StatusReq{})
		for _, x := range st.Agents {
			if x.Label == "bob" {
				return x.Listening
			}
		}
		return false
	}
	if listening() {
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
		if listening() {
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
		if !listening() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("still listening after the wait was cancelled")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAWaitAndAReportOutOfBoundsAreRefused(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	listen := &ListenReq{Kind: node.ListenWait, Since: time.Now()}
	for _, ms := range []int64{-1, node.MaxSettle.Milliseconds() + 1, 18446744073710} { // the last one is 0.4 ms if it wraps
		err := a.c.Call(t.Context(), "wait", MailReq{InboxReq: InboxReq{Agent: bob, Listen: listen}, SettleMS: ms}, nil)
		if err == nil || RefusalOf(err).Code != node.ErrorInvalid {
			t.Errorf("settle_ms %d: %v", ms, err)
		}
	}
	many := make([]SeenEntry, node.MaxSignalled+1)
	long := strings.Repeat("a", 1000)
	for name, r := range map[string]ReportedReq{
		"entries": {Entries: many}, "key": {Entries: []SeenEntry{{Key: long}}}, "version": {Entries: []SeenEntry{{Key: "a", Version: long}}},
	} {
		for _, r.Signal = range []bool{false, true} {
			r.Agent = bob
			if err := a.c.Call(t.Context(), "reported", r, nil); err == nil || RefusalOf(err).Code != node.ErrorInvalid {
				t.Errorf("%s, signal %v: %v", name, r.Signal, err)
			}
		}
	}
}
