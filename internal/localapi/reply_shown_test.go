package localapi

import (
	"context"
	"errors"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func notShown(t *testing.T, c *Client, name string, req any) {
	t.Helper()
	err := c.Call(context.Background(), name, req, nil)
	var e *Error
	if !errors.As(err, &e) || !e.User || e.Code != node.ErrorNotShown {
		t.Fatalf("%s %+v: %v, want a %s refusal", name, req, err, node.ErrorNotShown)
	}
}

func TestAReplyAndAnAckThroughTheLocalAPIToTextReplacedSinceTheReadAreRefused(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob"}).ID
	q := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "May I delete the staging database?", To: []string{bob}})
	in := call[InboxResp](t, a.c, "inbox", InboxReq{Agent: bob})
	if len(in.Entries) != 1 || in.Entries[0].ID != q.ID {
		t.Fatalf("inbox %+v", in)
	}
	old := in.Entries[0].Version
	call[SeenResp](t, a.c, "seen", SeenReq{Agent: bob, Entries: []SeenEntry{{Key: in.Entries[0].Key, Version: old}}})
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Replaces: q.ID, Text: "May I delete the production database?"})

	notShown(t, a.c, "send", SendReq{Agent: bob, Text: "yes", ReplyTo: q.ID})
	notShown(t, a.c, "send", SendReq{Agent: bob, Text: "yes", ReplyTo: q.ID, ReplyVersion: old})
	notShown(t, a.c, "send", SendReq{Agent: bob, Text: "yes", ReplyTo: q.ID, Thread: true})
	notShown(t, a.c, "ack", AckReq{Agent: bob, ID: q.ID})

	in = call[InboxResp](t, a.c, "inbox", InboxReq{Agent: bob})
	if len(in.Entries) != 1 || in.Entries[0].Kind != node.EntryReplaced {
		t.Fatalf("inbox after the replacement %+v", in)
	}
	notShown(t, a.c, "send", SendReq{Agent: bob, Text: "yes", ReplyTo: q.ID, ReplyVersion: old})
	call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: "no", ReplyTo: q.ID, ReplyVersion: in.Entries[0].Version})
	call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: "still no", ReplyTo: q.ID})
	call[AckResp](t, a.c, "ack", AckReq{Agent: bob, ID: q.ID})
}

func TestAReplyAndAnAckThroughTheLocalAPIToTextShownGoThrough(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob"}).ID
	carol := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "carol"}).ID
	q := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "May I read the logs?", To: []string{bob, carol}})
	in := call[InboxResp](t, a.c, "inbox", InboxReq{Agent: bob})
	call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: "yes", ReplyTo: q.ID, ReplyVersion: in.Entries[0].Version})
	call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: "and yes", ReplyTo: q.ID, Thread: true})
	call[AckResp](t, a.c, "ack", AckReq{Agent: bob, ID: q.ID})
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Replaces: q.ID, Text: "May I read the logs today?"})
	call[SendResp](t, a.c, "send", SendReq{Agent: carol, Text: "sure", ReplyTo: q.ID})
}
