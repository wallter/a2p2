package peer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

type secretH struct {
	*pullH
	s atomic.Pointer[node.SecretServer]
}

func (h *secretH) ServeSecretGet(ctx context.Context, from, room, msg, id string) ([]byte, time.Duration, error) {
	return h.s.Load().ServeSecretGet(ctx, from, room, msg, id)
}

func (h *secretH) ServeSecretPut(ctx context.Context, from, room, msg, id string, data []byte, remaining time.Duration) error {
	return h.s.Load().ServeSecretPut(ctx, from, room, msg, id, data, remaining)
}

type clock struct{ t atomic.Int64 }

func (c *clock) now() time.Time          { return time.Unix(0, c.t.Load()).UTC() }
func (c *clock) advance(d time.Duration) { c.t.Add(int64(d)) }

func newClock() *clock {
	c := &clock{}
	c.t.Store(time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC).UnixNano())
	return c
}

func newSPM(t *testing.T, name string, secrets bool, clk *clock) *pm {
	t.Helper()
	p := newPMOpts(t, name, false, node.MachineOpts{Secrets: secrets, Now: clk.now})
	h := &secretH{pullH: &pullH{}}
	p.h = h.pullH
	p.addr = serve(t, p.id, h, nil)
	p.x = node.NewExchange(p.r, p.cl, node.ExchangeOpts{Book: p.book, Addrs: func() []string { return []string{p.addr} }})
	h.x.Store(p.x)
	h.s.Store(node.NewSecretServer(p.r))
	return p
}

func newSecretID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func newSecretBytes(t *testing.T) []byte {
	t.Helper()
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return []byte(hex.EncodeToString(b))
}

func (p *pm) sendSecret(room, id string) string {
	p.t.Helper()
	s, err := p.m.Send(bg, node.Draft{Room: room, Agent: p.agent, Text: "a secret is on its way", Secret: id})
	if err != nil {
		p.t.Fatal(err)
	}
	return s.ID
}

func rawSecret(t *testing.T, from *Identity, to *pm, method, path string, hdr map[string]string, body []byte) (int, http.Header, []byte) {
	t.Helper()
	tr := linkClient(t, from, true).Transport.(*http.Transport)
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(bg, method, "https://"+to.addr+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, resp.Header, buf.Bytes()
}

const notHeldBody = `{"error":"not_held"}`

func TestOverTLSAListedMemberFetchesTheSecretAndAnUnlistedOneGetsNotHeld(t *testing.T) {
	t.Parallel()
	clk := newClock()
	a := newSPM(t, "alice", true, clk)
	b := newSPM(t, "bob", true, clk)
	d := newSPM(t, "dora", true, clk)
	room := group(t, a, b, d)
	id, data := newSecretID(t), newSecretBytes(t)
	msg := a.sendSecret(room, id)
	if err := a.m.HoldSecret(room, msg, id, []string{b.node()}, data, time.Hour); err != nil {
		t.Fatal(err)
	}
	path := secretPathOf(room, msg, id)
	code, h, body := rawSecret(t, b.id, a, http.MethodGet, path, nil, nil)
	ms, _ := strconv.ParseInt(h.Get(headerSecretRemain), 10, 64)
	if code != 200 || !bytes.Equal(body, data) || h.Get("Content-Type") != "application/octet-stream" ||
		ms < 1 || ms > time.Hour.Milliseconds() {
		t.Fatalf("listed member: %d %q %v", code, body, h)
	}
	b.knows(a)
	got, rem, err := NewSecretClient(b.cl).GetSecret(bg, a.node(), room, msg, id)
	if err != nil || !bytes.Equal(got, data) || rem < 1 {
		t.Fatalf("client: %q %v %v", got, rem, err)
	}
	d.knows(a)
	if _, _, err := NewSecretClient(d.cl).GetSecret(bg, a.node(), room, msg, id); !errors.Is(err, wire.ErrSecretNotHeld) {
		t.Fatalf("unlisted member: %v", err)
	}
	code, _, body = rawSecret(t, d.id, a, http.MethodGet, path, nil, nil)
	if code != 404 || string(body) != notHeldBody {
		t.Fatalf("unlisted: %d %q", code, body)
	}
	code, _, _ = rawSecret(t, newID(t), a, http.MethodGet, path, nil, nil)
	if code != 403 {
		t.Fatalf("non-member: %d", code)
	}
	a.m.InvalidateSecret(room, msg)
	code, _, body = rawSecret(t, b.id, a, http.MethodGet, path, nil, nil)
	if code != 404 || string(body) != notHeldBody {
		t.Fatalf("after invalidate: %d %q", code, body)
	}
}

func TestOverTLSAWithdrawnCarryingMessageIsNotServed(t *testing.T) {
	t.Parallel()
	clk := newClock()
	a := newSPM(t, "alice", true, clk)
	b := newSPM(t, "bob", true, clk)
	room := group(t, a, b)
	id, data := newSecretID(t), newSecretBytes(t)
	msg := a.sendSecret(room, id)
	if err := a.m.HoldSecret(room, msg, id, []string{b.node()}, data, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.Withdraw(bg, room, a.agent, msg); err != nil {
		t.Fatal(err)
	}
	code, _, body := rawSecret(t, b.id, a, http.MethodGet, secretPathOf(room, msg, id), nil, nil)
	if code != 404 || string(body) != notHeldBody {
		t.Fatalf("withdrawn: %d %q", code, body)
	}
}

func TestOverTLSTheAuthorPutsToARecipientAndARepeatDoesNotExtendTheExpiry(t *testing.T) {
	t.Parallel()
	clk := newClock()
	a := newSPM(t, "alice", true, clk)
	b := newSPM(t, "bob", true, clk)
	room := group(t, a, b)
	id, data := newSecretID(t), newSecretBytes(t)
	msg := a.sendSecret(room, id)
	a.knows(b)
	c := NewSecretClient(a.cl)
	if err := c.PutSecret(bg, b.node(), room, msg, id, data, time.Minute); !errors.Is(err, wire.ErrSecretNotHeld) {
		t.Fatalf("before the carrying message is stored: %v", err)
	}
	b.mustPull(room, a, node.PullOpts{})
	if err := c.PutSecret(bg, b.node(), room, msg, id, data, time.Minute); err != nil {
		t.Fatal(err)
	}
	if got, ok := b.m.TakeSecret(bg, room, msg, id); !ok || !bytes.Equal(got, data) {
		t.Fatalf("take: %q %v", got, ok)
	}
	if err := c.PutSecret(bg, b.node(), room, msg, id, data, time.Hour); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	clk.advance(2 * time.Minute)
	if _, ok := b.m.TakeSecret(bg, room, msg, id); ok {
		t.Fatal("a repeat extended the expiry")
	}
}

func TestOverTLSAPutFromAMachineThatIsNotTheAuthorIsNotHeld(t *testing.T) {
	t.Parallel()
	clk := newClock()
	a := newSPM(t, "alice", true, clk)
	b := newSPM(t, "bob", true, clk)
	d := newSPM(t, "dora", true, clk)
	room := group(t, a, b, d)
	id, data := newSecretID(t), newSecretBytes(t)
	msg := a.sendSecret(room, id)
	b.mustPull(room, a, node.PullOpts{})
	d.knows(b)
	if err := NewSecretClient(d.cl).PutSecret(bg, b.node(), room, msg, id, data, time.Minute); !errors.Is(err, wire.ErrSecretNotHeld) {
		t.Fatalf("not the author: %v", err)
	}
	other := newSecretID(t)
	a.knows(b)
	if err := NewSecretClient(a.cl).PutSecret(bg, b.node(), room, msg, other, data, time.Minute); !errors.Is(err, wire.ErrSecretNotHeld) {
		t.Fatalf("wrong secret id: %v", err)
	}
	if _, ok := b.m.TakeSecret(bg, room, msg, id); ok {
		t.Fatal("kept a refused secret")
	}
}

func TestOverTLSAPutThatBreaksTheBoundsOrReachesAMachineWithSecretsOffKeepsNothing(t *testing.T) {
	t.Parallel()
	clk := newClock()
	a := newSPM(t, "alice", true, clk)
	b := newSPM(t, "bob", true, clk)
	off := newSPM(t, "oscar", false, clk)
	room := group(t, a, b, off)
	id, data := newSecretID(t), newSecretBytes(t)
	msg := a.sendSecret(room, id)
	b.mustPull(room, a, node.PullOpts{})
	off.mustPull(room, a, node.PullOpts{})
	path := secretPathOf(room, msg, id)
	ok := map[string]string{headerSecretRemain: "60000"}
	big := bytes.Repeat([]byte("x"), wire.SecretMaxBytes+1)
	for name, c := range map[string]struct {
		hdr  map[string]string
		body []byte
		to   *pm
	}{
		"too large":    {ok, big, b},
		"empty":        {ok, nil, b},
		"no remaining": {nil, data, b},
		"zero":         {map[string]string{headerSecretRemain: "0"}, data, b},
		"negative":     {map[string]string{headerSecretRemain: "-5"}, data, b},
		"not a number": {map[string]string{headerSecretRemain: "soon"}, data, b},
		"overflowing":  {map[string]string{headerSecretRemain: "9223372036854775807"}, data, b},
		"secrets off":  {ok, data, off},
	} {
		code, _, body := rawSecret(t, a.id, c.to, http.MethodPut, path, c.hdr, c.body)
		if code != 404 || string(body) != notHeldBody {
			t.Errorf("%s: %d %q", name, code, body)
		}
	}
	if _, kept := b.m.TakeSecret(bg, room, msg, id); kept {
		t.Fatal("kept a refused secret")
	}
	if _, kept := off.m.TakeSecret(bg, room, msg, id); kept {
		t.Fatal("a machine with secrets off kept one")
	}
}

func TestOverTLSASecretRouteRefusesBadPathsAndOtherMethods(t *testing.T) {
	t.Parallel()
	clk := newClock()
	a := newSPM(t, "alice", true, clk)
	b := newSPM(t, "bob", true, clk)
	room := group(t, a, b)
	id := newSecretID(t)
	msg := a.sendSecret(room, id)
	for name, p := range map[string]string{
		"short secret": secretPathOf(room, msg, id[:30]),
		"upper hex":    secretPathOf(room, msg, strings.ToUpper(id)),
		"short msg":    secretPathOf(room, msg[:10], id),
		"bad room":     secretPathOf("r_x", msg, id),
		"missing part": pathSecretV3 + room + "/" + msg,
		"extra part":   secretPathOf(room, msg, id) + "/x",
	} {
		code, _, body := rawSecret(t, b.id, a, http.MethodGet, p, nil, nil)
		if code != 404 || string(body) != notHeldBody {
			t.Errorf("%s: %d %q", name, code, body)
		}
	}
	for _, m := range []string{http.MethodHead, http.MethodPost, http.MethodDelete} {
		code, h, _ := rawSecret(t, b.id, a, m, secretPathOf(room, msg, id), nil, nil)
		if code != http.StatusMethodNotAllowed || h.Get("Allow") != "GET, PUT" {
			t.Errorf("%s: %d %q", m, code, h.Get("Allow"))
		}
	}
}

func TestOverTLSAWithdrawalOrReplacementAppliedOnTheRecipientEndsItsSecret(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"withdraw", "replace"} {
		t.Run(how, func(t *testing.T) {
			clk := newClock()
			a := newSPM(t, "alice", true, clk)
			b := newSPM(t, "bob", true, clk)
			room := group(t, a, b)
			id, data := newSecretID(t), newSecretBytes(t)
			msg := a.sendSecret(room, id)
			b.mustPull(room, a, node.PullOpts{})
			a.knows(b)
			c := NewSecretClient(a.cl)
			if err := c.PutSecret(bg, b.node(), room, msg, id, data, time.Hour); err != nil {
				t.Fatal(err)
			}
			if got, ok := b.m.TakeSecret(bg, room, msg, id); !ok || !bytes.Equal(got, data) {
				t.Fatalf("before: %q %v", got, ok)
			}
			clk.advance(time.Second)
			var err error
			if how == "withdraw" {
				_, err = a.m.Withdraw(bg, room, a.agent, msg)
			} else {
				_, err = a.m.Replace(bg, room, a.agent, msg, "a corrected note")
			}
			if err != nil {
				t.Fatal(err)
			}
			b.mustPull(room, a, node.PullOpts{})
			if _, ok := b.m.TakeSecret(bg, room, msg, id); ok {
				t.Fatal("took a secret whose message was " + how + "n")
			}
			if err := c.PutSecret(bg, b.node(), room, msg, id, data, time.Hour); !errors.Is(err, wire.ErrSecretNotHeld) {
				t.Fatalf("repeat put: %v", err)
			}
		})
	}
}

func TestOverTLSAPutFailsOverToTheNextAddressWhenTheFirstDoesNotAnswer(t *testing.T) {
	t.Parallel()
	clk := newClock()
	a := newSPM(t, "alice", true, clk)
	b := newSPM(t, "bob", true, clk)
	room := group(t, a, b)
	id, data := newSecretID(t), newSecretBytes(t)
	msg := a.sendSecret(room, id)
	a.knows(b)
	b.mustPull(room, a, node.PullOpts{})
	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := dead.Addr().String()
	dead.Close()
	a.book.Replace(b.node(), []string{deadAddr, b.addr}, time.Now())
	a.book.Worked(b.node(), deadAddr)
	if a.book.Addrs(b.node())[0] != deadAddr {
		t.Fatalf("the dead address is not first: %v", a.book.Addrs(b.node()))
	}
	if err := NewSecretClient(a.cl).PutSecret(bg, b.node(), room, msg, id, data, time.Minute); err != nil {
		t.Fatalf("put with a dead first address: %v", err)
	}
	if got, ok := b.m.TakeSecret(bg, room, msg, id); !ok || !bytes.Equal(got, data) {
		t.Fatalf("take: %q %v", got, ok)
	}
}

func TestOverTLSASecretTransferErrorNamesNoRoomMessageOrSecretId(t *testing.T) {
	t.Parallel()
	clk := newClock()
	a := newSPM(t, "alice", true, clk)
	b := newSPM(t, "bob", true, clk)
	room := group(t, a, b)
	id, data := newSecretID(t), newSecretBytes(t)
	msg := a.sendSecret(room, id)
	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := dead.Addr().String()
	dead.Close()
	a.book.Replace(b.node(), []string{deadAddr}, time.Now())
	c := NewSecretClient(a.cl)
	err = c.PutSecret(bg, b.node(), room, msg, id, data, time.Minute)
	_, _, gerr := c.GetSecret(bg, b.node(), room, msg, id)
	for _, e := range []error{err, gerr} {
		if e == nil || strings.Contains(e.Error(), room) || strings.Contains(e.Error(), msg) || strings.Contains(e.Error(), id) {
			t.Fatalf("error %v", e)
		}
	}
}
