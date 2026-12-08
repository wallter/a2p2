package localapi

import (
	"context"
	"errors"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// shownText is the text requests shows for request id, as a surface that
// showed it sends back with the decision.
func shownText(t *testing.T, c *Client, id string) string {
	t.Helper()
	for _, q := range call[RequestsResp](t, c, "requests", Empty{}).Requests {
		if q.ID == id {
			return q.Text
		}
	}
	t.Fatalf("no request %s is waiting", id)
	return ""
}

// joinRequestOn has b ask to join a new room on a and returns the request
// a's person decides.
func joinRequestOn(t *testing.T, a, b *machine) Request {
	t.Helper()
	room := call[Room](t, a.c, "room/create", RoomReq{Room: "team"})
	inv := call[InviteResp](t, a.c, "room/invite", InviteReq{Room: room.ID, Role: node.RoleMember})
	pv := call[PreviewResp](t, b.c, "room/join", JoinReq{Token: inv.Token})
	call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	qs := call[RequestsResp](t, a.c, "requests", Empty{})
	if len(qs.Requests) != 1 {
		t.Fatalf("requests %+v", qs)
	}
	return qs.Requests[0]
}

// E4 of the second security review (2026-11-25): confirm with the text a
// person was shown (a2p2 confirm sends it) decides nothing when the
// request no longer reads that way, whether it approves or declines, as
// the page's confirm; with the text as it is, it decides.
func TestConfirmWithTheTextShownRefusesARequestWhoseTextChanged(t *testing.T) {
	ctx := context.Background()
	a, b := newPair(t)
	q := joinRequestOn(t, a, b)
	stale := q.Text + " (as shown before a pull)"
	for _, approve := range []bool{true, false} {
		err := a.c.Call(ctx, "confirm", ConfirmReq{ID: q.ID, Approve: approve, Text: stale}, nil)
		var e *Error
		if !errors.As(err, &e) || !e.User || e.Msg != node.RequestChangedText {
			t.Fatalf("approve %v with a text not shown: %v", approve, err)
		}
		if got, err := a.st.GetRequest(ctx, q.ID); err != nil || got.State != store.RequestPending {
			t.Fatalf("decided anyway: %+v %v", got, err)
		}
	}
	if cf := call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: q.ID, Approve: true, Text: q.Text}); cf.State != store.RequestApproved {
		t.Fatalf("approve with the text shown: %+v", cf)
	}
}

// Ruling 5 of the 2026-12-08 cleanup: every surface decides as the page
// always did. Through the local API a decision without the text shown, an
// approval or a decline, decides nothing (invalid_request); an id that is
// not waiting, unknown or decided already (a retry), is not_found.
func TestConfirmWithoutTheTextShownOrOfARequestNotWaitingDecidesNothing(t *testing.T) {
	ctx := context.Background()
	a, b := newPair(t)
	q := joinRequestOn(t, a, b)
	for _, approve := range []bool{true, false} {
		r := RefusalOf(a.c.Call(ctx, "confirm", ConfirmReq{ID: q.ID, Approve: approve}, nil))
		if r.Code != node.ErrorInvalid || r.Error != node.ShownTextNeeded {
			t.Fatalf("approve %v without the text: %+v", approve, r)
		}
		if got, err := a.st.GetRequest(ctx, q.ID); err != nil || got.State != store.RequestPending {
			t.Fatalf("decided without the text: %+v %v", got, err)
		}
	}
	if r := RefusalOf(a.c.Call(ctx, "confirm", ConfirmReq{ID: "q_nope", Approve: false, Text: q.Text}, nil)); r.Code != node.ErrorNotFound {
		t.Fatalf("decline of an id not waiting: %+v", r)
	}
	if cf := call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: q.ID, Approve: true, Text: q.Text}); cf.State != store.RequestApproved {
		t.Fatalf("approve with the text shown: %+v", cf)
	}
	for _, approve := range []bool{true, false} {
		r := RefusalOf(a.c.Call(ctx, "confirm", ConfirmReq{ID: q.ID, Approve: approve, Text: q.Text}, nil))
		if r.Code != node.ErrorNotFound {
			t.Fatalf("approve %v again after the approval: %+v", approve, r)
		}
	}
	if got, err := a.st.GetRequest(ctx, q.ID); err != nil || got.State != store.RequestApproved {
		t.Fatalf("after the retries: %+v %v", got, err)
	}
}
