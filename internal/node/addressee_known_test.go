package node_test

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// A send to a name the room knows no agent of is refused saying when an
// agent becomes known and where the known ones are listed (D109).
func TestSendToANameTheRoomKnowsNoAgentOfSaysWhenAnAgentBecomesKnown(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	me, err := p.Far.S.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: p.Room, Text: "hi", To: []string{"ghost"}})
	want := `no agent "ghost" is known in this room yet: one on this machine once it has used a2p2 (an inbox read is enough), one on another once its first message here arrives; or write ghost@MACHINE-ID (a2p2 status lists machines)`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("send to ghost: %v, want %q", err, want)
	}
}

// A4. One label can name recipients on both machines. Only the local
// registration, confirmations and handling reports count as local reads.
func TestTraceSeparatesLocalAndRemoteRecipientsWithTheSameLabel(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	here := p.Here.Agent(t, "reader")
	far := p.Far.Agent(t, "reader")
	worker := p.Here.Agent(t, "worker")
	missing := "unknown@" + p.Here.ID[:8]
	msg := p.Far.Send(t, node.SendInput{Agent: p.Far.S.HumanID(), Room: p.Room,
		Text: "Please review", To: []string{here, far, worker, missing}})
	p.Deliver(t)
	p.Far.ReadAll(t, far)
	if _, err := p.Far.S.Ack(ctx, far, msg, ""); err != nil {
		t.Fatal(err)
	}
	p.Deliver(t)
	check := func(readerRead, workerRead bool) {
		t.Helper()
		tr, err := p.Here.S.Trace(ctx, msg)
		if err != nil || len(tr.To) != 4 || len(tr.Handled) == 0 {
			t.Fatalf("trace: %+v, %v", tr, err)
		}
		want := map[string][3]bool{
			here: {true, true, readerRead}, far: {false, false, false},
			worker: {true, true, workerRead}, missing: {true, false, false},
		}
		for _, r := range tr.To {
			if flags, ok := want[r.Agent]; !ok || flags != [3]bool{r.Here, r.Known, r.Read} {
				t.Fatalf("recipient %+v, want here/known/read %v", r, flags)
			}
			delete(want, r.Agent)
		}
	}
	check(false, false)
	p.Here.ReadAll(t, here)
	check(true, false)
	// A thread view alone does not mark the message read. A subsequent
	// handling report counts even without an inbox confirmation.
	if _, err := p.Here.S.Thread(ctx, worker, msg, ""); err != nil {
		t.Fatal(err)
	}
	check(true, false)
	if _, err := p.Here.S.Ack(ctx, worker, msg, ""); err != nil {
		t.Fatal(err)
	}
	check(true, true)
	p.Far.Send(t, node.SendInput{Agent: p.Far.S.HumanID(), Room: p.Room, Replaces: msg, Text: "Updated request"})
	p.Deliver(t)
	tr, err := p.Here.S.Trace(ctx, msg)
	if err != nil || len(tr.To) != 4 {
		t.Fatalf("after edit: %+v, %v", tr, err)
	}
	for _, r := range tr.To {
		if r.Here && r.Known {
			if r.EditRead == nil || *r.EditRead || !r.Read {
				t.Fatalf("earlier evidence confirmed a later edit: %+v", r)
			}
		} else if r.EditRead != nil {
			t.Fatalf("unexpected edit receipt for %s", r.Agent)
		}
	}
}
