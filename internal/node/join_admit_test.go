package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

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
	if strings.Contains(string(rp.Body), cr[len(cr)-97:len(cr)-1]) || strings.Contains(string(rp.Body), secretText(tok)) {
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

func TestARoomWhoseLogHoldsForkEvidenceCanBeJoined(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	c, d, e := newLNode(t, "c", clock), newLNode(t, "d", clock), newLNode(t, "e", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id, Name: "bee"})
	b.pin(room, a)
	b.pull(room, a)

	addD := b.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee"})
	fork := signFork(t, b, room, addD.Entry, e.id)
	if res, err := b.r.Receive(context.Background(), room, 0, fork); err != nil ||
		res[0].Disposition != members.Refused || res[0].Reason != members.ReasonForkRefused {
		t.Fatalf("b's own fork: %+v %v", res, err)
	}

	refused := 0
	for _, x := range a.pull(room, b) {
		if x.Disposition == members.Refused && x.Reason == members.ReasonForkRefused {
			refused++
		}
	}
	if refused != 1 {
		t.Fatalf("a kept %d refused entries, want the fork as evidence", refused)
	}

	tok := a.invite(room, RoleMember, false)
	j := c.joiner(jn)
	c.preview(j, tok)
	if o := c.accept(j, tok, 0); o.State != wire.JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	a.confirm(a.onlyRequest(room).ID)
	outs := c.resume(j, time.Minute)
	if len(outs) != 1 || outs[0].State != wire.JoinStateSigned {
		t.Fatalf("join outcome %+v: a room with fork evidence must stay joinable", outs)
	}
	sa, sc := a.state(room), c.state(room)
	if !slices.Contains(sc.Members, c.id) || !slices.Equal(sa.Members, sc.Members) || !slices.Equal(sa.Admins, sc.Admins) {
		t.Fatalf("after the join: a %v %v, c %v %v", sa.Members, sa.Admins, sc.Members, sc.Admins)
	}
}
