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

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestJoinAcceptedThenAdminRestartsBeforeApprovalStillSignsTheGrant(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, true)
	j := b.joiner(jn)
	b.preview(j, tok)
	if o := b.accept(j, tok, 0); o.State != wire.JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	jn.mu.Lock()
	jn.down[addrOf(a)] = true
	heard := len(jn.raw)
	jn.mu.Unlock()
	a.restart()
	if a.r.testKey != nil {
		t.Fatal("the restarted admin has a key from outside a log or an invite")
	}
	q := a.onlyRequest(room)
	a.confirm(q.ID)
	jn.mu.Lock()
	jn.down[addrOf(a)] = false
	if len(jn.raw) != heard {
		t.Fatal("the joiner was heard while offline")
	}
	jn.mu.Unlock()
	b.restart()
	wantOutcome(t, b.resume(b.joiner(jn), time.Minute), wire.JoinStateSigned, "")
	wantNodes(t, "members", b.state(room).Members, a.id, b.id)
	sameState(t, "after join", a.state(room), b.state(room))
}

func TestJoinCapturedProofCannotBeReplayedByAnotherKeyAndAWrongSecretIsRefused(t *testing.T) {
	t.Parallel()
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

	if rp := learnHandle(s, ctx, c, "x", open); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, wire.CodeBadSecret) {
		t.Fatalf("replay before the joiner: %d %s", rp.Status, rp.Body)
	}
	unbound("after the replay")

	wrong := tok
	wrong.Secret[0] ^= 1
	p, _ := core.JoinProof(wrong.Secret, b.id, a.id)
	bad := fmt.Sprintf(`{"v":3,"op":"open","invite":%q,"proof":%q,"name":"b"}`, h, hex.EncodeToString(p[:]))
	if rp := learnHandle(s, ctx, b, "x", []byte(bad)); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, wire.CodeBadSecret) {
		t.Fatalf("wrong secret: %d %s", rp.Status, rp.Body)
	}
	unbound("after a wrong secret")

	p, _ = core.JoinProof(tok.Secret, b.id, c.id)
	bad = fmt.Sprintf(`{"v":3,"op":"open","invite":%q,"proof":%q,"name":"b"}`, h, hex.EncodeToString(p[:]))
	if rp := learnHandle(s, ctx, b, "x", []byte(bad)); rp.Status != http.StatusForbidden {
		t.Fatalf("proof for another admin: %d", rp.Status)
	}
	unbound("after a proof for another admin")

	if rp := learnHandle(s, ctx, b, "x", open); rp.Status != http.StatusOK {
		t.Fatalf("the joiner's own open: %d %s", rp.Status, rp.Body)
	}
	if rp := learnHandle(s, ctx, c, "x", open); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, wire.CodeBadSecret) {
		t.Fatalf("replay after the joiner: %d", rp.Status)
	}
	inv, err := a.st.GetInvite(ctx, h)
	if err != nil || inv.BoundKey != b.id {
		t.Fatalf("bound to %q: %v", inv.BoundKey, err)
	}
	if k, err := core.ParsePublicKey(inv.BoundPub); err != nil || k.NodeID() != b.id {
		t.Fatalf("the key kept with the invite: %v", err)
	}
	if a.r.testKey != nil {
		t.Fatal("the admin has a key from outside a log or an invite")
	}
}

func TestJoinSecretNeverAppearsInAnyRequestBody(t *testing.T) {
	t.Parallel()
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
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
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
		var q wire.JoinRequest
		if err := json.Unmarshal(body, &q); err != nil || q.Invite != secretHash(tok.Secret) {
			t.Fatalf("request %d does not name the invite", i)
		}
		if (q.Proof != "") != (q.Op != wire.JoinPoll) {
			t.Fatalf("request %d: op %s with proof %t", i, q.Op, q.Proof != "")
		}
		ops[q.Op] = true
	}
	if !ops[wire.JoinOpen] || !ops[wire.JoinAccept] || !ops[wire.JoinPoll] {
		t.Fatalf("ops seen: %v", ops)
	}
	inv, err = a.st.GetInvite(context.Background(), secretHash(tok.Secret))
	if err != nil || inv.Secret != "" {
		t.Fatalf("the secret is kept after the accept: %v", err)
	}
}

func TestJoinFloodOfRefusedRequestsKeepsNoKeyAndDoesNotEvictAPendingJoiner(t *testing.T) {
	t.Parallel()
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

	n := 84
	for i := 0; i < n; i++ {
		k := newTestKey().Public()
		var body []byte
		switch i % 3 {
		case 0:
			x := other
			x.Secret[15] = ^x.Secret[15]
			x.Secret[1] ^= byte(i)
			x.Secret[2] ^= byte(i >> 8)
			body = []byte(`{"v":3,"op":"open",` + cred(x, k.NodeID()) + `,"name":"z"}`)
		case 1:
			body = []byte(`{"v":3,"op":"open",` + cred(other, b.id) + `,"name":"z"}`)
		default:
			body = captured
		}
		rp := s.Handle(ctx, k, fmt.Sprintf("10.%d.%d.1", i>>8&255, i&255), body)
		if rp.Status != http.StatusForbidden {
			t.Fatalf("flood request %d: %d %s", i, rp.Status, rp.Body)
		}
	}
	if a.r.testKey != nil {
		t.Fatal("the admin has a key from outside a log or an invite")
	}
	inv, err := a.st.GetInvite(ctx, secretHash(other.Secret))
	if err != nil || inv.BoundKey != "" || len(inv.BoundPub) != 0 {
		t.Fatalf("the other invite: bound %q, %v", inv.BoundKey, err)
	}
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	if !slices.Contains(a.state(room).Members, b.id) {
		t.Fatal("b was not admitted")
	}
}

func TestJoinRecordsTheAdminMachinesNameForStatus(t *testing.T) {
	t.Parallel()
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
	s, err := OpenSurface(context.Background(), b.m, b.r, SurfaceOpts{Name: "b", Book: addrbook.NewBook()})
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

	rp := wire.NewJoinReply(http.StatusOK, wire.JoinAnswer{State: wire.JoinStatePreviewed, Room: &wire.JoinRoom{ID: room, Label: "team",
		Create: strings.Repeat("a", core.IDHexLen)}, Role: RoleMember, Admin: a.id, AdminName: "not a label!",
		Expires: joinTime(*clock)})
	var an wire.JoinAnswer
	if err := json.Unmarshal(rp.Body, &an); err != nil {
		t.Fatal(err)
	}
	p, err := answerPreview(rp, an, a.id)
	if err != nil || p.AdminName != "" {
		t.Fatalf("an invalid name is kept: %q %v", p.AdminName, err)
	}
}

func TestJoinSweptInviteRaisesNothingAfterTheClockGoesBack(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	ctx := context.Background()
	s := NewJoinServer(a.r)
	tok := mustToken(t, a.invite(room, RoleMember, false))
	rp := learnHandle(s, ctx, b, "x", []byte(`{"v":3,"op":"open",`+cred(tok, b.id)+`,"name":"b"}`))
	var p wire.JoinAnswer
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
	*clock = start.Add(time.Minute)
	for _, proof := range []string{strings.Repeat("0", 96), cred(tok, b.id)[len(cred(tok, b.id))-97 : len(cred(tok, b.id))-1]} {
		body := fmt.Sprintf(`{"v":3,"op":"accept","invite":%q,"proof":%q,"name":"b","terms":%q}`,
			secretHash(tok.Secret), proof, terms)
		if rp := learnHandle(s, ctx, b, "x", []byte(body)); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, wire.CodeExpired) {
			t.Fatalf("accept after the sweep: %d %s", rp.Status, rp.Body)
		}
	}
	if qs, err := a.r.Requests(ctx); err != nil || len(qs) != 0 {
		t.Fatalf("requests raised: %+v %v", qs, err)
	}

	inv.State = store.InvitePreviewed
	if s.proved(inv, b.id, strings.Repeat("0", 96)) {
		t.Fatal("a previewed invite without its secret took a proof")
	}
}
