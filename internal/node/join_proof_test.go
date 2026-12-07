package node

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// The joiner's key survives a restart of the admin machine (D78): the
// joiner accepts and goes away; the admin restarts before its person
// approves, hears nothing more from the joiner, and still signs the grant,
// with the key the accept stored. The joiner, back later, is admitted.
//
// Requirements: T3, D6
func TestJoinAcceptedThenAdminRestartsBeforeApprovalStillSignsTheGrant(t *testing.T) {
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, true)
	j := b.joiner(jn)
	b.preview(j, tok)
	if o := b.accept(j, tok, 0); o.State != JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	jn.mu.Lock()
	jn.down[addrOf(a)] = true // the joiner is offline: nothing reaches a from it
	heard := len(jn.raw)
	jn.mu.Unlock()
	a.restart()
	if len(a.r.learned) != 0 {
		t.Fatal("the restarted admin learned a key")
	}
	q := a.onlyRequest(room)
	a.confirm(q.ID) // signs the add: the key came from the invite
	jn.mu.Lock()
	jn.down[addrOf(a)] = false
	if len(jn.raw) != heard {
		t.Fatal("the joiner was heard while offline")
	}
	jn.mu.Unlock()
	b.restart()
	wantOutcome(t, b.resume(b.joiner(jn), time.Minute), JoinStateSigned, "")
	wantNodes(t, "members", b.state(room).Members, a.id, b.id)
	sameState(t, "after join", a.state(room), b.state(room))
}

// A proof read off the wire is bound to the joiner that made it (D78):
// another key that sends the same request, before or after the joiner's
// own open, is refused bad_secret, and the invite is bound to it neither
// way; a proof made with a wrong secret is refused too. A refused request
// keeps nothing: no key is learned and none is stored with the invite.
//
// Requirements: T3, T1
func TestJoinCapturedProofCannotBeReplayedByAnotherKeyAndAWrongSecretIsRefused(t *testing.T) {
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	room := a.create("team")
	ctx := context.Background()
	s := NewJoinServer(a.r)
	tok := mustToken(t, a.invite(room, RoleMember, false))
	h := secretHash(tok.Secret)
	open := []byte(`{"v":3,"op":"open",` + cred(tok, b.id) + `,"name":"b"}`)

	unbound := func(when string) {
		t.Helper()
		inv, err := a.st.GetInvite(ctx, h)
		if err != nil || inv.BoundKey != "" || len(inv.BoundPub) != 0 {
			t.Fatalf("%s: bound to %q, %d key bytes, %v", when, inv.BoundKey, len(inv.BoundPub), err)
		}
	}
	// The inspector races the joiner with the joiner's own request.
	if rp := learnHandle(s, ctx, c, "x", open); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, CodeBadSecret) {
		t.Fatalf("replay before the joiner: %d %s", rp.Status, rp.Body)
	}
	unbound("after the replay")
	// The right invite id with a proof made from a wrong secret.
	wrong := tok
	wrong.Secret[0] ^= 1
	p, _ := core.JoinProof(wrong.Secret, b.id, a.id)
	bad := fmt.Sprintf(`{"v":3,"op":"open","invite":%q,"proof":%q,"name":"b"}`, h, hex.EncodeToString(p[:]))
	if rp := learnHandle(s, ctx, b, "x", []byte(bad)); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, CodeBadSecret) {
		t.Fatalf("wrong secret: %d %s", rp.Status, rp.Body)
	}
	unbound("after a wrong secret")
	// A proof for another admin.
	p, _ = core.JoinProof(tok.Secret, b.id, c.id)
	bad = fmt.Sprintf(`{"v":3,"op":"open","invite":%q,"proof":%q,"name":"b"}`, h, hex.EncodeToString(p[:]))
	if rp := learnHandle(s, ctx, b, "x", []byte(bad)); rp.Status != http.StatusForbidden {
		t.Fatalf("proof for another admin: %d", rp.Status)
	}
	unbound("after a proof for another admin")

	if rp := learnHandle(s, ctx, b, "x", open); rp.Status != http.StatusOK {
		t.Fatalf("the joiner's own open: %d %s", rp.Status, rp.Body)
	}
	if rp := learnHandle(s, ctx, c, "x", open); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, CodeBadSecret) {
		t.Fatalf("replay after the joiner: %d", rp.Status)
	}
	inv, err := a.st.GetInvite(ctx, h)
	if err != nil || inv.BoundKey != b.id {
		t.Fatalf("bound to %q: %v", inv.BoundKey, err)
	}
	if k, err := core.ParsePublicKey(inv.BoundPub); err != nil || k.NodeID() != b.id {
		t.Fatalf("the key kept with the invite: %v", err)
	}
	if len(a.r.learned) != 0 {
		t.Fatalf("%d keys learned from join requests", len(a.r.learned))
	}
}

// Nothing a joiner sends carries the invite secret (D78): over a whole
// join, through preview, accept and polls, no request body holds the
// secret in base32 (either case), in hex or as raw bytes; open and accept
// carry the invite id and a proof, and the admin's copy of the secret is
// gone once the invite is accepted.
//
// Requirements: T3, T7
func TestJoinSecretNeverAppearsInAnyRequestBody(t *testing.T) {
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	text := a.invite(room, RoleMember, true)
	tok := mustToken(t, text)
	j := b.joiner(jn)
	b.preview(j, text)
	inv, err := a.st.GetInvite(context.Background(), secretHash(tok.Secret))
	if err != nil || inv.Secret != hex.EncodeToString(tok.Secret[:]) {
		t.Fatalf("the admin holds the live invite's secret: %v", err)
	}
	b.accept(j, text, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), JoinStateSigned, "")
	jn.mu.Lock()
	defer jn.mu.Unlock()
	if len(jn.raw) < 3 {
		t.Fatalf("%d requests", len(jn.raw))
	}
	ops := map[string]bool{}
	for i, body := range jn.raw {
		for _, form := range [][]byte{[]byte(tok.SecretText()), []byte(strings.ToLower(tok.SecretText())),
			[]byte(hex.EncodeToString(tok.Secret[:])), tok.Secret[:]} {
			if bytes.Contains(body, form) {
				t.Fatalf("request %d carries the secret", i)
			}
		}
		var q JoinRequest
		if err := json.Unmarshal(body, &q); err != nil || q.Invite != secretHash(tok.Secret) {
			t.Fatalf("request %d does not name the invite", i)
		}
		if (q.Proof != "") != (q.Op != JoinPoll) {
			t.Fatalf("request %d: op %s with proof %t", i, q.Op, q.Proof != "")
		}
		ops[q.Op] = true
	}
	if !ops[JoinOpen] || !ops[JoinAccept] || !ops[JoinPoll] {
		t.Fatalf("ops seen: %v", ops)
	}
	inv, err = a.st.GetInvite(context.Background(), secretHash(tok.Secret))
	if err != nil || inv.Secret != "" {
		t.Fatalf("the secret is kept after the accept: %v", err)
	}
}

// Refused join traffic retains nothing, and a flood cannot push out a
// pending joiner's key (D78, review F8): after b accepts, more distinct
// keys than the learned-key set holds send opens naming no invite, a wrong proof, or b's own proof; every one is
// refused, no key is kept, and the admin still signs b's grant with the key stored with b's invite.
//
// Requirements: T3
func TestJoinFloodOfRefusedRequestsKeepsNoKeyAndDoesNotEvictAPendingJoiner(t *testing.T) {
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	text := a.invite(room, RoleMember, true)
	tok := mustToken(t, text)
	j := b.joiner(jn)
	b.preview(j, text)
	b.accept(j, text, 0)
	other := mustToken(t, a.invite(room, RoleMember, false))
	s := NewJoinServer(a.r)
	ctx := context.Background()
	captured := []byte(`{"v":3,"op":"accept",` + cred(tok, b.id) + `,"name":"b","terms":"` + strings.Repeat("0", 96) + `"}`)
	// Distinct valid keys, more than the learned-key set holds (lowered
	// here: making thousands of ML-DSA keys under the race detector takes
	// minutes), each of which a peer layer that learned every join
	// connection's key would have added.
	saved := maxLearned
	maxLearned = 24
	t.Cleanup(func() { maxLearned = saved })
	n := 3 * (maxLearned + 4)
	for i := 0; i < n; i++ {
		k := newTestKey().Public()
		var body []byte
		switch i % 3 {
		case 0: // an invite not held here
			x := other
			x.Secret[15] = ^x.Secret[15]
			x.Secret[1] ^= byte(i)
			x.Secret[2] ^= byte(i >> 8)
			body = []byte(`{"v":3,"op":"open",` + cred(x, k.NodeID()) + `,"name":"z"}`)
		case 1: // a live invite, with a proof for another key
			body = []byte(`{"v":3,"op":"open",` + cred(other, b.id) + `,"name":"z"}`)
		default: // b's request, read off the wire
			body = captured
		}
		rp := s.Handle(ctx, k, fmt.Sprintf("10.%d.%d.1", i>>8&255, i&255), body)
		if rp.Status != http.StatusForbidden {
			t.Fatalf("flood request %d: %d %s", i, rp.Status, rp.Body)
		}
	}
	if len(a.r.learned) != 0 {
		t.Fatalf("%d keys kept from refused requests", len(a.r.learned))
	}
	inv, err := a.st.GetInvite(ctx, secretHash(other.Secret))
	if err != nil || inv.BoundKey != "" || len(inv.BoundPub) != 0 {
		t.Fatalf("the other invite: bound %q, %v", inv.BoundKey, err)
	}
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), JoinStateSigned, "")
	if !slices.Contains(a.state(room).Members, b.id) {
		t.Fatal("b was not admitted")
	}
}

// The admin machine's name comes with the preview (display only, D78):
// the joiner records it with the join, status shows it for the room's
// creator, whose entries name nobody, and a name that is not a label is
// dropped.
//
// Requirements: T3
func TestJoinRecordsTheAdminMachinesNameForStatus(t *testing.T) {
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, true)
	names, err := b.st.AdminNames(context.Background())
	if err != nil || names[a.id] != "a" {
		t.Fatalf("admin names: %v %v", names, err)
	}
	s, err := OpenSurface(context.Background(), b.m, b.r, SurfaceOpts{Name: "b", Book: NewAddrBook()})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := s.RoomList(context.Background(), room)
	if err != nil || len(rs) != 1 {
		t.Fatalf("rooms: %+v %v", rs, err)
	}
	got := map[string]string{}
	for _, m := range rs[0].Members {
		got[m.Node] = m.Name
	}
	if got[a.id] != "a" || got[b.id] != "b" {
		t.Fatalf("member names: %v", got)
	}

	rp := joinReply(http.StatusOK, JoinAnswer{State: JoinStatePreviewed, Room: &JoinRoom{ID: room, Label: "team",
		Create: strings.Repeat("a", core.IDHexLen)}, Role: RoleMember, Admin: a.id, AdminName: "not a label!",
		Expires: joinTime(*clock)})
	var an JoinAnswer
	if err := json.Unmarshal(rp.Body, &an); err != nil {
		t.Fatal(err)
	}
	p, err := answerPreview(rp, an, a.id)
	if err != nil || p.AdminName != "" {
		t.Fatalf("an invalid name is kept: %q %v", p.AdminName, err)
	}
}

// A swept invite cannot be accepted without a proof, even if the admin's
// clock goes back (D78, review): the sweep expires a previewed invite in
// the transaction that clears its secret, and a proof is never accepted
// for an issued or previewed invite whose secret is gone. With the clock
// moved back before the expiry, an accept with the right terms and an
// invalid proof raises no request.
//
// Requirements: T3
func TestJoinSweptInviteRaisesNothingAfterTheClockGoesBack(t *testing.T) {
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	ctx := context.Background()
	s := NewJoinServer(a.r)
	tok := mustToken(t, a.invite(room, RoleMember, false))
	rp := learnHandle(s, ctx, b, "x", []byte(`{"v":3,"op":"open",`+cred(tok, b.id)+`,"name":"b"}`))
	var p JoinAnswer
	if err := json.Unmarshal(rp.Body, &p); err != nil || rp.Status != http.StatusOK {
		t.Fatalf("open: %d", rp.Status)
	}
	terms := previewID(answerToPreview(t, p))
	start := *clock
	*clock = start.Add(JoinInviteTTL)
	if err := a.m.Scrub(ctx); err != nil {
		t.Fatal(err)
	}
	inv, err := a.st.GetInvite(ctx, secretHash(tok.Secret))
	if err != nil || inv.Secret != "" || inv.State != store.InviteExpired {
		t.Fatalf("after the sweep: state %s, secret kept %t, %v", inv.State, inv.Secret != "", err)
	}
	*clock = start.Add(time.Minute) // the clock goes back
	for _, proof := range []string{strings.Repeat("0", 96), cred(tok, b.id)[len(cred(tok, b.id))-97 : len(cred(tok, b.id))-1]} {
		body := fmt.Sprintf(`{"v":3,"op":"accept","invite":%q,"proof":%q,"name":"b","terms":%q}`,
			secretHash(tok.Secret), proof, terms)
		if rp := learnHandle(s, ctx, b, "x", []byte(body)); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, CodeExpired) {
			t.Fatalf("accept after the sweep: %d %s", rp.Status, rp.Body)
		}
	}
	if qs, err := a.r.Requests(ctx); err != nil || len(qs) != 0 {
		t.Fatalf("requests raised: %+v %v", qs, err)
	}
	// And the server alone refuses a previewed invite without its secret.
	inv.State = store.InvitePreviewed
	if s.proved(inv, b.id, strings.Repeat("0", 96)) {
		t.Fatal("a previewed invite without its secret took a proof")
	}
}
