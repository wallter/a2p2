package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// allowSide is a machine with its surfaces, networking as its store
// records it, and a count of what it dialled.
type allowSide struct {
	*lnode
	jn    *joinNet
	s     *Surface
	dials int
}

type countingJoin struct {
	joinLink
	n *int
}

func (c countingJoin) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (JoinReply, error) {
	*c.n++
	return c.joinLink.Join(ctx, addrs, check, body)
}

func newAllowSide(t *testing.T, name string, clock *time.Time, jn *joinNet) *allowSide {
	a := &allowSide{lnode: newLNode(t, name, clock), jn: jn}
	a.surface()
	return a
}

// surface opens the surfaces as a run of the daemon does: with the
// networking decided last.
func (a *allowSide) surface() {
	a.t.Helper()
	ctx := context.Background()
	net, err := LoadNetwork(ctx, a.st)
	if err != nil {
		a.t.Fatal(err)
	}
	j := a.joiner(a.jn)
	j.t = countingJoin{joinLink{a.jn, a.lnode}, &a.dials}
	a.s, err = OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: a.name, Joiner: j, Network: net,
		Addrs: func() []string {
			if net.State == NetworkOn {
				return []string{addrOf(a.lnode)}
			}
			return nil
		}})
	if err != nil {
		a.t.Fatal(err)
	}
	a.jn.serve(a.lnode)
}

// again is a restart of the daemon, with its first look at the permissions.
func (a *allowSide) again() {
	a.t.Helper()
	a.restart()
	a.surface()
	a.settle()
}

func (a *allowSide) settle() {
	a.t.Helper()
	if err := a.s.SettleAllowances(context.Background()); err != nil {
		a.t.Fatal(err)
	}
	if err := a.r.DecideAllowed(context.Background()); err != nil {
		a.t.Fatal(err)
	}
}

func (a *allowSide) give(ask AllowAsk) AllowanceView {
	a.t.Helper()
	if !ask.Join && ask.Listen == "" {
		ask.Listen = "0.0.0.0:7423"
	}
	o, err := a.s.OfferAllow(context.Background(), ask)
	if err != nil {
		a.t.Fatalf("%s offer: %v", a.name, err)
	}
	v, err := a.s.GiveAllow(context.Background(), ask, o.Allowance.Expires, o.Text)
	if err != nil {
		a.t.Fatalf("%s give: %v", a.name, err)
	}
	return v
}

// netOn turns networking on under the permission and applies it.
func (a *allowSide) netOn() Network {
	a.t.Helper()
	n, err := a.s.AllowedNet(context.Background(), "claude-a2p2", Network{})
	if err != nil {
		a.t.Fatalf("%s net: %v", a.name, err)
	}
	a.surface()
	return n
}

func (a *allowSide) allowedInvite(room string) string {
	a.t.Helper()
	inv, err := a.s.AllowedInvite(context.Background(), "claude-a2p2", room)
	if err != nil {
		a.t.Fatalf("%s invite: %v", a.name, err)
	}
	return inv.Token
}

func (a *allowSide) record(id string) store.Allowance {
	a.t.Helper()
	x, err := a.st.GetAllowance(context.Background(), id)
	if err != nil {
		a.t.Fatal(err)
	}
	return x
}

func (a *allowSide) text(id string) string {
	a.t.Helper()
	vs, err := a.s.Allowances(context.Background())
	if err != nil {
		a.t.Fatal(err)
	}
	for _, v := range vs {
		if v.ID == id {
			return v.Title + "\n" + strings.Join(v.Lines, "\n")
		}
	}
	a.t.Fatalf("no permission %s", id)
	return ""
}

func wantUsed(t *testing.T, a *allowSide, id string, used int, why string) {
	t.Helper()
	if x := a.record(id); x.Used != used || x.Why != why {
		t.Fatalf("permission: used %d, ended %q (refused: %s); want %d, %q", x.Used, x.Why, x.Refusal, used, why)
	}
}

func wantRefusal(t *testing.T, what string, err error, code, text string) {
	t.Helper()
	var ue *UserError
	if !errors.As(err, &ue) || ue.CodeOf() != code || !strings.Contains(ue.Msg, text) {
		t.Fatalf("%s: %v, want %s %q", what, err, code, text)
	}
}

// allowPair is two machines, networking off, with a room on a.
func allowPair(t *testing.T) (clock *time.Time, jn *joinNet, a, b *allowSide, room string) {
	clock, jn = lclock(), newJoinNet()
	a, b = newAllowSide(t, "a", clock, jn), newAllowSide(t, "b", clock, jn)
	return clock, jn, a, b, a.create("gpu")
}

// ready gives both permissions, for days with both ids, and turns
// networking on with them.
func ready(t *testing.T, a, b *allowSide, room string) (pa, pb AllowanceView) {
	t.Helper()
	pa = a.give(AllowAsk{Room: room, Machines: []string{b.id}, Lasts: 3 * 24 * time.Hour})
	pb = b.give(AllowAsk{Join: true, Machines: []string{a.id}, Lasts: 3 * 24 * time.Hour})
	a.netOn()
	b.netOn()
	return pa, pb
}

func (a *allowSide) allowedJoin(token string) (JoinOutcome, error) {
	return a.s.AllowedJoin(context.Background(), "codex-b", token, time.Minute)
}

// hook sets testHook for the rest of the test.
func hook(t *testing.T, at string, fn func() error) {
	t.Helper()
	testHook = func(p string) error {
		if p == at {
			return fn()
		}
		return nil
	}
	t.Cleanup(func() { testHook = nil })
}
