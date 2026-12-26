package node

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type joinNet struct {
	mu     sync.Mutex
	at     map[string]*lnode
	srv    map[*Rooms]*JoinServer
	bodies map[string]int
	down   map[string]bool
	heard  []wire.JoinRequest
	raw    [][]byte
}

func newJoinNet() *joinNet {
	return &joinNet{at: map[string]*lnode{}, srv: map[*Rooms]*JoinServer{}, bodies: map[string]int{}, down: map[string]bool{}}
}

func addrOf(n *lnode) string { return n.name + ".test:7443" }

func (jn *joinNet) serve(n *lnode) { jn.serveAt(addrOf(n), n) }

func (jn *joinNet) serveAt(addr string, n *lnode) {
	jn.mu.Lock()
	defer jn.mu.Unlock()
	jn.at[addr] = n
}

type joinLink struct {
	net  *joinNet
	from *lnode
}

func (l joinLink) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	jn := l.net
	for _, a := range addrs {
		jn.mu.Lock()
		n, down := jn.at[a], jn.down[a]
		jn.mu.Unlock()
		if n == nil || down {
			continue
		}
		if err := check(n.id); err != nil {
			return wire.JoinReply{}, err
		}
		jn.mu.Lock()
		jn.bodies[a]++
		s := jn.srv[n.r]
		if s == nil {
			s = NewJoinServer(n.r)
			s.SetName(n.name)
			jn.srv[n.r] = s
		}
		jn.raw = append(jn.raw, slices.Clone(body))
		var q wire.JoinRequest
		_ = json.Unmarshal(body, &q)
		jn.heard = append(jn.heard, q)
		jn.mu.Unlock()
		return learnHandle(s, ctx, l.from, "src-"+l.from.name, slices.Clone(body)), nil
	}
	return wire.JoinReply{}, errUnreachable
}

func (n *lnode) joiner(jn *joinNet) *Joiner {
	return NewJoiner(n.r, joinLink{jn, n}, JoinerOpts{Name: n.name, Addrs: func() []string { return []string{addrOf(n)} },
		Sleep: func(ctx context.Context, d time.Duration) error {
			*n.clock = n.clock.Add(d)
			return ctx.Err()
		}})
}

func (n *lnode) invite(room, role string, history bool) string {
	n.t.Helper()
	if role == "" {
		role = RoleMember
		if len(n.state(room).Members) < 3 {
			role = RoleAdmin
		}
	}
	inv, err := n.r.Invite(context.Background(), room, role, history, []string{addrOf(n)})
	if err != nil {
		n.t.Fatalf("%s invite: %v", n.name, err)
	}
	return inv.Token
}

func (n *lnode) preview(j *Joiner, token string) Preview {
	n.t.Helper()
	p, err := j.JoinPreview(context.Background(), token)
	if err != nil {
		n.t.Fatalf("%s preview: %v", n.name, err)
	}
	return p
}

func previewOf(j *Joiner, token string) string {
	tok, err := core.DecodeToken(token)
	if err != nil {
		return ""
	}
	h := secretHash(tok.Secret)
	j.mu.Lock()
	pv := j.previews[h]
	j.mu.Unlock()
	if pv != nil {
		return pv.preview.ID
	}
	if rec, err := j.r.m.st.GetJoin(context.Background(), h); err == nil {
		return recordPreview(rec).ID
	}
	return ""
}

func (n *lnode) accept(j *Joiner, token string, wait time.Duration) JoinOutcome {
	n.t.Helper()
	o, err := j.JoinAccept(context.Background(), token, previewOf(j, token), wait)
	if err != nil {
		n.t.Fatalf("%s accept: %v", n.name, err)
	}
	if o.State == JoinLimited { // go on after the pause, as the command does
		_ = j.o.Sleep(context.Background(), o.Retry)
		return n.accept(j, token, wait)
	}
	return o
}

func (n *lnode) resume(j *Joiner, wait time.Duration) []JoinOutcome {
	n.t.Helper()
	os, err := j.Resume(context.Background(), wait)
	if err != nil {
		n.t.Fatalf("%s resume: %v", n.name, err)
	}
	return os
}

func (n *lnode) onlyRequest(room string) store.Request {
	n.t.Helper()
	qs, err := n.r.Requests(context.Background())
	if err != nil {
		n.t.Fatal(err)
	}
	if len(qs) != 1 || qs[0].Room != room {
		n.t.Fatalf("%s requests: %+v", n.name, qs)
	}
	return qs[0]
}

func wantOutcome(t *testing.T, got []JoinOutcome, state, reason string) {
	t.Helper()
	if len(got) != 1 || got[0].State != state || got[0].Reason != reason {
		t.Fatalf("outcome: %+v, want %s %s", got, state, reason)
	}
}

func joinRoom(t *testing.T, jn *joinNet, a, b *lnode, room, role string, history bool) {
	t.Helper()
	j := b.joiner(jn)
	tok := a.invite(room, role, history)
	b.preview(j, tok)
	if o := b.accept(j, tok, 0); o.State != wire.JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
}

func TestJoinPreviewShowsTheRoomAndNothingIsSignedUntilTheAdminsPersonConfirms(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, true)
	j := b.joiner(jn)
	p := b.preview(j, tok)
	rl := a.r.rooms[room]
	want := Preview{State: wire.JoinStatePreviewed, Room: room, Label: "team", Create: rl.createID, Role: RoleMember,
		History: true, Admin: a.id, Expires: clock.Add(JoinInviteTTL)}
	want.ID = previewID(want)
	want.AdminName = "a"
	if p != want {
		t.Fatalf("preview:\n%+v\nwant\n%+v", p, want)
	}
	if qs := a.requests(room); len(qs) != 0 || a.r.signs != 0 {
		t.Fatalf("a preview raised or signed something: %+v", qs)
	}
	if o := b.accept(j, tok, 2*time.Minute); o.State != wire.JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	q := a.onlyRequest(room)
	if q.Kind != "add" || q.Action != ActionAdmit || q.Node != b.id || q.Name != "b" || !q.History || q.Role != RoleMember {
		t.Fatalf("request: %+v", q)
	}
	if a.r.signs != 0 || b.r.rooms[room] != nil {
		t.Fatal("something was signed or held before the admin's person confirmed")
	}

	if p := b.preview(j, tok); p.State != wire.JoinStateAccepted {
		t.Fatalf("second preview: %+v", p)
	}
	b.accept(j, tok, 0)
	if qs := a.requests(room); len(qs) != 1 {
		t.Fatalf("requests after a repeated accept: %+v", qs)
	}
	a.confirm(q.ID)
	if a.r.signs != 1 {
		t.Fatalf("signs: %d", a.r.signs)
	}
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	sameState(t, "after join", a.state(room), b.state(room))
	wantNodes(t, "members", b.state(room).Members, a.id, b.id)
	if js, _ := b.st.Joins(context.Background(), store.JoinSigned); len(js) != 1 || js[0].Room != room {
		t.Fatalf("join record: %+v", js)
	}

	sec := mustToken(t, tok).Secret
	for _, n := range []*lnode{a, b} {
		if err := n.st.Scrub(context.Background()); err != nil {
			t.Fatal(err)
		}
		for _, suf := range []string{"", "-wal"} {
			raw, _ := os.ReadFile(n.path + suf)
			if bytes.Contains(raw, []byte(secretText(mustToken(t, tok)))) || bytes.Contains(raw, sec[:]) ||
				bytes.Contains(raw, []byte(hex.EncodeToString(sec[:]))) {
				t.Fatalf("the secret is stored on %s", n.name)
			}
		}
	}
}

func mustToken(t *testing.T, s string) core.Token {
	t.Helper()
	tok, err := core.DecodeToken(s)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestJoinDeclinedByTheAdminsPersonIsRefusedOnTheJoiner(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, "", false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	if _, err := a.r.Confirm(context.Background(), a.onlyRequest(room).ID, false, ConfirmOpts{}); err != nil {
		t.Fatal(err)
	}
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateRefused, wire.CodeDeclined)
	if a.r.signs != 0 || b.r.rooms[room] != nil {
		t.Fatal("a declined join signed or pinned something")
	}
	if _, err := b.joiner(jn).JoinPreview(context.Background(), tok); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("preview after decline: %v", err)
	}
}

func isRefused(err error, code string) bool {
	var r *JoinRefused
	return errors.As(err, &r) && r.Code == code
}

func TestJoinExpiresBeforeSigning(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")

	late := a.invite(room, "", false)
	tok := a.invite(room, "", false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	q := a.onlyRequest(room)
	*clock = clock.Add(JoinInviteTTL)
	c2, err := a.r.Confirm(context.Background(), q.ID, true, ConfirmOpts{})
	if err != nil || c2.State != store.RequestFailed || c2.Reason != store.ReasonInviteExpired {
		t.Fatalf("confirm after expiry: %+v %v", c2, err)
	}
	if _, err := c.joiner(jn).JoinPreview(context.Background(), late); !isRefused(err, wire.CodeExpired) {
		t.Fatalf("unopened invite after expiry: %v", err)
	}
	if qs, _ := a.r.Requests(context.Background()); len(qs) != 0 {
		t.Fatalf("requests after expiry: %+v", qs)
	}
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateExpired, wire.CodeExpired)
	if a.r.signs != 0 {
		t.Fatal("an expired invite signed something")
	}

	tok = a.invite(room, "", false)
	j = b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	*clock = clock.Add(JoinInviteTTL + time.Second)
	if qs, _ := a.r.Requests(context.Background()); len(qs) != 0 {
		t.Fatalf("an expired invite's request is still listed: %+v", qs)
	}
}

func TestJoinSecretPresentedByASecondKeyIsRefused(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, false)
	jb, jc := b.joiner(jn), c.joiner(jn)
	b.preview(jb, tok)
	if _, err := jc.JoinPreview(context.Background(), tok); !isRefused(err, wire.CodeBadSecret) {
		t.Fatalf("second key: %v", err)
	}
	b.accept(jb, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(jb, time.Minute), wire.JoinStateSigned, "")
	if _, err := jc.JoinPreview(context.Background(), tok); !isRefused(err, wire.CodeBadSecret) {
		t.Fatalf("second key after signing: %v", err)
	}

	body, _ := json.Marshal(wire.JoinRequest{V: wire.JoinVersion, Op: wire.JoinPoll, Invite: secretHash(mustToken(t, tok).Secret)})
	if rp := learnHandle(NewJoinServer(a.r), context.Background(), c, "x", body); rp.Status != 403 || !strings.Contains(string(rp.Body), wire.CodeBadSecret) {
		t.Fatalf("poll by another key: %d", rp.Status)
	}
	wantNodes(t, "members", a.state(room).Members, a.id, b.id)
}

// secretText is the invite secret as the token spells it.
func secretText(tok core.Token) string {
	s, _ := core.EncodeToken(tok)
	code := strings.ReplaceAll(strings.TrimPrefix(s, core.TokenPrefix), "-", "")
	return code[:(core.TokenSecretBytes*8+4)/5]
}
