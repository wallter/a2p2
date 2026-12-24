package node

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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
			if bytes.Contains(raw, []byte(mustToken(t, tok).SecretText())) || bytes.Contains(raw, sec[:]) ||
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

func signChain(t *testing.T, a *lnode, room string, n int) [][]byte {
	t.Helper()
	rl := a.r.rooms[room]
	prev, seq := rl.createID, int64(1)
	var out [][]byte
	for i := 0; i < n; i++ {
		target := fakeNode(i + 1)
		e, err := core.NewEntry(a.key, core.EntryFields{Room: room, Seq: seq + 1, Prev: prev,
			Parents: []string{prev}, Kind: core.EntryAdd, Target: target, TargetKey: testKeys(target), Name: fmt.Sprintf("m%d", i), Created: *a.clock})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Wire())
		prev, seq = e.ID(), seq+1
	}
	return out
}

func TestJoinPollPagesALogLongerThan256Entries(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ws := signChain(t, a, room, 300)
	if res, err := a.r.Receive(context.Background(), room, 0, ws...); err != nil || res[len(res)-1].Disposition != "accepted" {
		t.Fatalf("chain: %v %+v", err, res[len(res)-1])
	}
	joinRoom(t, jn, a, b, room, RoleMember, false)
	var pages []int64
	for _, q := range jn.heard {
		if q.Op == wire.JoinPoll {
			pages = append(pages, q.After)
		}
	}

	if !slices.Equal(pages[len(pages)-2:], []int64{0, 256}) {
		t.Fatalf("poll offsets: %v", pages)
	}
	wa, _ := a.r.Offer(room)
	wb, _ := b.r.Offer(room)
	if len(wa) != 302 || len(wb) != len(wa) {
		t.Fatalf("logs: a %d, b %d", len(wa), len(wb))
	}
	sameState(t, "a and b", a.state(room), b.state(room))
}

func TestJoinerRemovedLaterIsToldRemoved(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateRemoved, wire.CodeRemoved)
	if b.r.rooms[room] != nil {
		t.Fatal("a removed joiner pinned the room")
	}
}

func TestJoinWrongServerKeyStopsTheJoinerBeforeTheSecretLeaves(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, m := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "m", clock)
	jn := newJoinNet()
	jn.serveAt(addrOf(a), m)
	room := a.create("team")
	tok := a.invite(room, "", false)
	_, err := b.joiner(jn).JoinPreview(context.Background(), tok)
	if !errors.Is(err, ErrWrongKey) {
		t.Fatalf("got %v, want wrong_key", err)
	}
	if jn.bodies[addrOf(a)] != 0 || len(jn.heard) != 0 {
		t.Fatalf("the server saw %d bodies", jn.bodies[addrOf(a)])
	}
	if strings.Contains(err.Error(), mustToken(t, tok).SecretText()[:10]) {
		t.Fatal("the error carries the secret")
	}
}

func TestJoinRestartOfEitherSideInEveryStateResumes(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, "", true)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.restart()
	j = b.joiner(jn)
	if _, err := j.JoinAccept(context.Background(), tok, previewOf(j, tok), 0); err == nil {
		t.Fatal("accepted without a preview in this run")
	}
	b.preview(j, tok)
	a.restart()
	if p := b.preview(j, tok); p.State != wire.JoinStatePreviewed || p.Role != RoleAdmin {
		t.Fatalf("preview after the admin restarted: %+v", p)
	}
	b.accept(j, tok, 0)
	a.restart()
	b.restart()
	j = b.joiner(jn)
	wantOutcome(t, b.resume(j, 0), wire.JoinStateAccepted, "")
	q := a.onlyRequest(room)
	if q.Kind != "admin" || q.Action != ActionAdmitAdmin {
		t.Fatalf("request for the second machine: %+v", q)
	}
	a.confirm(q.ID)
	a.restart()
	b.restart()
	j = b.joiner(jn)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	sameState(t, "after join", a.state(room), b.state(room))
	wantNodes(t, "admins", b.state(room).Admins, a.id, b.id)
	b.restart()
	if os := b.resume(b.joiner(jn), time.Minute); len(os) != 0 {
		t.Fatalf("a finished join resumed: %+v", os)
	}
	sameState(t, "after b restarts", a.state(room), b.state(room))
}

func TestJoinAgainAfterLeavingLocallySignsNoNewGrant(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	if err := b.r.Leave(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	signs := a.r.signs
	tok := a.invite(room, RoleAdmin, true)
	j := b.joiner(jn)
	if p := b.preview(j, tok); p.Role != RoleMember {
		t.Fatalf("a member's preview shows the role it has: %+v", p)
	}
	b.accept(j, tok, 0)
	q := a.onlyRequest(room)
	if q.Action != ActionRejoin || q.Node != b.id {
		t.Fatalf("request: %+v", q)
	}
	if c := a.confirm(q.ID); len(c.Entries) != 0 || c.Reason != ReasonNoGrant {
		t.Fatalf("confirmation: %+v", c)
	}
	if a.r.signs != signs {
		t.Fatal("a grant was signed for a machine that is still a member")
	}
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	sameState(t, "after joining again", a.state(room), b.state(room))
}

func TestJoinRestoredMachineThatKnowsNoCurrentMemberCatchesUp(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	jn.serve(c)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, "", false)
	snap := filepath.Join(t.TempDir(), "b-copy.db")
	b.st.Close()
	copyDB(t, b.path, snap)
	b.open()

	joinRoom(t, jn, a, c, room, "", false)
	b.pull(room, a)
	b.confirm(b.onlyRequest(room).ID)
	a.pull(room, b)
	c.pull(room, b)
	wantNodes(t, "admins", c.state(room).Admins, a.id, b.id, c.id)
	b.change(room, Change{Kind: core.EntryRemove, Target: a.id})
	c.pull(room, b)
	c.confirm(c.onlyRequest(room).ID)
	wantNodes(t, "members now", c.state(room).Members, b.id, c.id)

	b.st.Close()
	copyDB(t, snap, b.path)
	b.open()
	wantNodes(t, "the restored copy's members", b.state(room).Members, a.id, b.id)
	tok := c.invite(room, "", false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	if q := c.onlyRequest(room); q.Action != ActionRejoin || q.Node != b.id {
		t.Fatalf("request on c: %+v", q)
	}
	signs := c.r.signs
	c.confirm(c.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	if c.r.signs != signs {
		t.Fatal("a grant was signed for a machine that is still a member")
	}
	sameState(t, "restored b caught up", c.state(room), b.state(room))
}

func TestJoinBootstrapThreeMachinesFromNothingThenAFourthAsAMember(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	confirmed := map[string]int{}
	approve := func(n *lnode) Confirmation {
		t.Helper()
		confirmed[n.name]++
		return n.confirm(n.onlyRequest(room).ID)
	}
	accept := func(n *lnode, admin *lnode, tok string) *Joiner {
		t.Helper()
		j := n.joiner(jn)
		n.preview(j, tok)
		confirmed[n.name]++
		n.accept(j, tok, 0)
		return j
	}

	jb := accept(b, a, a.invite(room, "", false))
	if got := approve(a); len(got.Entries) != 1 || got.Effect != EffectApplied {
		t.Fatalf("second machine: %+v", got)
	}
	wantOutcome(t, b.resume(jb, time.Minute), wire.JoinStateSigned, "")
	wantNodes(t, "admins", b.state(room).Admins, a.id, b.id)

	tok := a.invite(room, "", false)
	jc := c.joiner(jn)
	if p := c.preview(jc, tok); p.Role != RoleAdmin {
		t.Fatalf("third machine's preview: %+v", p)
	}
	confirmed["c"]++
	c.accept(jc, tok, 0)
	got := approve(a)
	if len(got.Entries) != 2 || got.Effect != EffectPending {
		t.Fatalf("third machine: %+v", got)
	}
	wantOutcome(t, c.resume(jc, time.Minute), wire.JoinStateSigned, "")
	wantNodes(t, "members", c.state(room).Members, a.id, b.id, c.id)
	if info, _ := c.r.Info(context.Background(), room); len(info.Pending) != 1 || info.Pending[0].Target != c.id {
		t.Fatalf("c sees its promotion waiting: %+v", info.Pending)
	}
	b.pull(room, a)
	if q := b.onlyRequest(room); q.Seconds != got.Entry || q.Node != c.id {
		t.Fatalf("b's request: %+v", q)
	}
	if got := approve(b); got.Effect != EffectApplied {
		t.Fatalf("b seconds: %+v", got)
	}
	a.pull(room, b)
	c.pull(room, b)
	for _, n := range []*lnode{a, b, c} {
		wantNodes(t, n.name+" admins", n.state(room).Admins, a.id, b.id, c.id)
		if qs := n.requests(room); len(qs) != 0 {
			t.Fatalf("%s has requests left: %+v", n.name, qs)
		}
	}
	if want := map[string]int{"a": 2, "b": 2, "c": 1}; fmt.Sprint(confirmed) != fmt.Sprint(want) {
		t.Fatalf("confirmations %v, want %v", confirmed, want)
	}
	if a.r.signs != 3 || b.r.signs != 1 || c.r.signs != 0 {
		t.Fatalf("signs: a %d, b %d, c %d", a.r.signs, b.r.signs, c.r.signs)
	}

	a.register("alice")
	m1 := a.send(room, "alice", "before")
	for _, history := range []bool{true, false} {
		d := newLNode(t, fmt.Sprintf("d-%v", history), clock)
		tok := a.invite(room, "", history)
		jd := d.joiner(jn)
		if p := d.preview(jd, tok); p.Role != RoleMember || p.History != history {
			t.Fatalf("fourth machine's preview: %+v", p)
		}
		d.accept(jd, tok, 0)
		if q := a.onlyRequest(room); q.Kind != "add" || q.Action != ActionAdmit || q.History != history {
			t.Fatalf("fourth machine's request: %+v", q)
		}
		a.confirm(a.onlyRequest(room).ID)
		wantOutcome(t, d.resume(jd, time.Minute), wire.JoinStateSigned, "")
		d.register("dan")
		m2 := a.send(room, "alice", "after")
		for _, r := range a.records(room) {
			d.take(r)
		}
		if es := d.inbox(room, "dan"); len(es) != 1 || es[0].ID != m2 {
			t.Fatalf("history %v: inbox %+v", history, es)
		}
		want := map[bool]string{false: store.ReasonNotAdmitted, true: store.ReasonLive}[history]
		if h, _ := d.held(room, m1); h.Reason != want {
			t.Fatalf("history %v: earlier text %+v", history, h)
		}
		wantNodes(t, "admins", d.state(room).Admins, a.id, b.id, c.id)
	}
}

func TestJoinRequestsAreStrictAndOpensAreRateLimited(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	tok := mustToken(t, a.invite(room, "", false))
	s := NewJoinServer(a.r)
	ctx := context.Background()
	cr := cred(tok, b.id)
	h := secretHash(tok.Secret)
	for _, c := range []struct{ name, body string }{
		{"duplicate key", `{"v":3,"op":"open",` + cr + `,"name":"b","name":"c"}`},
		{"case variant", `{"v":3,"op":"open",` + strings.Replace(cr, `"proof"`, `"Proof"`, 1) + `,"name":"b"}`},
		{"null", `{"v":3,"op":"open",` + cr + `,"name":"b","x":null}`},
		{"after zero on open", `{"v":3,"op":"open",` + cr + `,"name":"b","after":0}`},
		{"after on open", `{"v":3,"op":"open",` + cr + `,"name":"b","after":3}`},
		{"empty addrs", `{"v":3,"op":"open",` + cr + `,"name":"b","addrs":[]}`},
		{"no name", `{"v":3,"op":"open",` + cr + `}`},
		{"version", `{"v":1,"op":"open",` + cr + `,"name":"b"}`},
		{"no proof", `{"v":3,"op":"open","invite":"` + h + `","name":"b"}`},
		{"no invite", `{"v":3,"op":"open","proof":"` + strings.Repeat("a", 96) + `","name":"b"}`},
		{"proof in upper case", `{"v":3,"op":"open",` + cr[:len(cr)-97] + strings.ToUpper(cr[len(cr)-97:len(cr)-1]) + `","name":"b"}`},
		{"short proof", `{"v":3,"op":"open","invite":"` + h + `","proof":"` + strings.Repeat("a", 94) + `","name":"b"}`},
		{"proof on poll", `{"v":3,"op":"poll",` + cr + `}`},
		{"trailing data", `{"v":3,"op":"open",` + cr + `,"name":"b"} x`},
	} {

		if rp := learnHandle(s, ctx, b, "src", []byte(c.body)); rp.Status != http.StatusBadRequest {
			t.Fatalf("%s: %d", c.name, rp.Status)
		}
	}
	ok := `{"v":3,"op":"open",` + cr + `,"name":"b","unknown":[1]}`
	for i := 0; i < wire.OpensPerMinute; i++ {
		if rp := learnHandle(s, ctx, b, "src", []byte(ok)); rp.Status != http.StatusOK {
			t.Fatalf("open %d: %d", i, rp.Status)
		}
	}
	rp := learnHandle(s, ctx, b, "src", []byte(ok))
	if rp.Status != http.StatusTooManyRequests || rp.RetryAfter <= 0 || rp.RetryAfter > time.Minute {
		t.Fatalf("eleventh open: %d %v", rp.Status, rp.RetryAfter)
	}
	if rp := learnHandle(s, ctx, b, "other", []byte(ok)); rp.Status != http.StatusTooManyRequests {
		t.Fatalf("another source, same key: %d", rp.Status)
	}
	*clock = clock.Add(time.Minute)
	if rp := learnHandle(s, ctx, b, "src", []byte(ok)); rp.Status != http.StatusOK {
		t.Fatalf("a minute later: %d", rp.Status)
	}
	if strings.Contains(string(rp.Body), cr[len(cr)-97:len(cr)-1]) || strings.Contains(string(rp.Body), tok.SecretText()) {
		t.Fatal("an answer carries the proof or the secret")
	}
}

func TestJoinWhoseRequestFailsRevalidationIsRevoked(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	q := a.onlyRequest(room)
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "b"})
	signs := a.r.signs
	c, err := a.r.Confirm(context.Background(), q.ID, true, ConfirmOpts{})
	if err != nil || c.State != store.RequestFailed {
		t.Fatalf("confirm: %+v %v", c, err)
	}
	if a.r.signs != signs {
		t.Fatal("a failed revalidation signed something")
	}
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateRefused, wire.CodeRevoked)
}

func TestAnInviteWithNoRoleMakesAMember(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	inv, err := a.r.Invite(context.Background(), room, "", false, []string{addrOf(a)})
	if err != nil {
		t.Fatal(err)
	}
	tok := mustToken(t, inv.Token)
	if got, err := a.st.GetInvite(context.Background(), secretHash(tok.Secret)); err != nil || got.Role != RoleMember {
		t.Fatalf("the invite's role: %q %v", got.Role, err)
	}
	j := b.joiner(jn)
	if p := b.preview(j, inv.Token); p.Role != RoleMember {
		t.Fatalf("the preview's role: %q", p.Role)
	}
	if o := b.accept(j, inv.Token, 0); o.State != wire.JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	b.pull(room, a)
	for _, n := range []*lnode{a, b} {
		st := n.state(room)
		wantNodes(t, n.name+" members", st.Members, a.id, b.id)
		wantNodes(t, n.name+" admins", st.Admins, a.id)
	}
}

func TestResumeContinuesPastWrongKeyJoinAndSignsNext(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a1, a2, imp, b := newLNode(t, "a1", clock), newLNode(t, "a2", clock), newLNode(t, "imp", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a1)
	jn.serve(a2)
	room1 := a1.create("first")
	room2 := a2.create("second")
	tok1 := a1.invite(room1, RoleMember, false)
	tok2 := a2.invite(room2, RoleMember, false)

	j := b.joiner(jn)
	b.preview(j, tok1)
	if o := b.accept(j, tok1, 0); o.State != wire.JoinStateAccepted {
		t.Fatalf("accept 1: %+v", o)
	}
	*clock = clock.Add(time.Second)
	b.preview(j, tok2)
	if o := b.accept(j, tok2, 0); o.State != wire.JoinStateAccepted {
		t.Fatalf("accept 2: %+v", o)
	}

	// First join now hits a machine with the wrong key; second join is approved.
	jn.serveAt(addrOf(a1), imp)
	a2.confirm(a2.onlyRequest(room2).ID)

	os, err := j.Resume(context.Background(), time.Minute)
	if !errors.Is(err, ErrWrongKey) {
		t.Fatalf("resume err = %v, want ErrWrongKey", err)
	}
	if len(os) != 1 || os[0].Room != room2 || os[0].State != wire.JoinStateSigned {
		t.Fatalf("resume outcomes = %+v, want room2 signed", os)
	}
	if st := b.state(room2); !slices.Contains(st.Members, b.id) {
		t.Fatalf("b not member of room2: %+v", st)
	}
	// First join must remain accepted (not ended on ErrWrongKey).
	pending, err := b.st.Joins(context.Background(), store.JoinAccepted)
	if err != nil || len(pending) != 1 || pending[0].Room != room1 {
		t.Fatalf("pending joins = %+v, err = %v; want room1 still accepted", pending, err)
	}
}
