package main

// a2p2 invite at a terminal stays until the other computer asks to join, and
// asks there what a2p2 confirm would ask.

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// typed gives one line to each read, as a terminal does.
type typed []string

func (l *typed) Read(p []byte) (int, error) {
	if len(*l) == 0 {
		return 0, io.EOF
	}
	n := copy(p, (*l)[0])
	*l = (*l)[1:]
	return n, nil
}

type invited struct {
	out, errOut string
	err         error
}

// inviting starts a2p2 invite at a terminal and gives the invite it printed.
func (d *daemonForCLI) inviting(t *testing.T, input io.Reader, args ...string) (token string, done chan invited) {
	t.Helper()
	d.input, d.outTerm, d.stream = input, true, make(chan string, 64)
	stream, done := d.stream, make(chan invited, 1)
	go func() {
		out, serr, err := d.run(t, true, "", "invite", args...)
		done <- invited{out, serr, err}
	}()
	select {
	case line := <-stream:
		return strings.TrimSpace(line), done
	case r := <-done:
		t.Fatalf("no invite: %q %v", r.errOut, r.err)
	}
	return "", nil
}

func ended(t *testing.T, done chan invited) invited {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(20 * time.Second):
		t.Fatal("invite did not end")
		return invited{}
	}
}

func (d *daemonForCLI) requests(t *testing.T) []localapi.Request {
	t.Helper()
	var qs localapi.RequestsResp
	if err := d.cl.Call(context.Background(), "requests", localapi.Empty{}, &qs); err != nil {
		t.Fatal(err)
	}
	return qs.Requests
}

func TestInviteAtATerminalWaitsForTheOtherComputerAndAsks(t *testing.T) {
	t.Parallel()
	a, b := wholeDaemon(t), wholeDaemon(t)
	token, done := a.inviting(t, &typed{"yes\n", "yes\n"}, "design")
	if _, serr, err := b.run(t, true, "yes\n", "join", token, "--no-wait"); err != nil {
		t.Fatalf("join: %q %v", serr, err)
	}
	r := ended(t, done)
	var st localapi.Status
	if err := b.cl.Call(t.Context(), "status", localapi.StatusReq{}, &st); err != nil {
		t.Fatal(err)
	}
	if r.err != nil || !strings.Contains(r.errOut, "Waiting for the other computer. Ctrl-C leaves; the invite stays valid.") ||
		!strings.Contains(r.errOut, "Approve request q_") || !strings.Contains(r.errOut, node.Fingerprint(st.Node)) ||
		!strings.Contains(r.out, " joined ") || strings.Contains(r.errOut, "Then run a2p2 confirm here") {
		t.Fatalf("%q %q %v", r.out, r.errOut, r.err)
	}
	surfacetest.Eventually(t, 20*time.Second, "the room", func() bool { return b.hasRoom(t, "design") })
}

// Only a yes given to the question counts, not one typed while waiting.
func TestAYesTypedAheadDoesNotApprove(t *testing.T) {
	t.Parallel()
	a, b := wholeDaemon(t), wholeDaemon(t)
	token, done := a.inviting(t, strings.NewReader("yes\nyes\n"), "design")
	if _, serr, err := b.run(t, true, "yes\n", "join", token, "--no-wait"); err != nil {
		t.Fatalf("join: %q %v", serr, err)
	}
	r := ended(t, done)
	if r.err == nil || !strings.Contains(r.err.Error(), "a2p2 confirm q_") || !strings.Contains(r.errOut, "no answer") || len(a.requests(t)) != 1 {
		t.Fatalf("%q %v %v", r.errOut, r.err, a.requests(t))
	}
}

func TestLeavingTheWaitKeepsTheInvite(t *testing.T) {
	t.Parallel()
	a, b := wholeDaemon(t), wholeDaemon(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	a.ctx = ctx
	token, done := a.inviting(t, &typed{"yes\n"}, "design")
	cancel(signalled{os.Interrupt})
	r := ended(t, done)
	if exitStatus(r.err) != 130 || !strings.Contains(r.err.Error(), "the invite stays valid") {
		t.Fatalf("%d %v", exitStatus(r.err), r.err)
	}
	a.ctx = nil
	if _, serr, err := b.run(t, true, "yes\n", "join", token, "--no-wait"); err != nil {
		t.Fatalf("the invite after leaving: %q %v", serr, err)
	}
}

// What happens elsewhere ends the wait too: a yes on the page, a no, and a
// member that joins again, which nobody confirms.
func TestTheWaitEndsWhenTheRequestIsDecidedElsewhere(t *testing.T) {
	t.Parallel()
	a, b := wholeDaemon(t), wholeDaemon(t)
	c := newCmd(t.Context(), "invite")
	var said strings.Builder
	c.errOut = &said
	look := func(token string) (*localapi.Request, bool, error) { return c.joinerAsks(a.cl, token) }
	invite := func(answers string) string {
		out, serr, err := a.run(t, true, answers, "invite", "design")
		if err != nil {
			t.Fatalf("invite: %q %v", serr, err)
		}
		return strings.TrimSpace(out)
	}
	join := func(token string) {
		if _, serr, err := b.run(t, true, "yes\n", "join", token, "--no-wait"); err != nil {
			t.Fatalf("join: %q %v", serr, err)
		}
	}
	answers := "yes\n" // for the network
	for _, approve := range []bool{false, true} {
		token := invite(answers)
		answers = ""
		if q, over, err := look(token); q != nil || over || err != nil {
			t.Fatalf("nobody joined yet: %v %v %v", q, over, err)
		}
		join(token)
		q, over, err := look(token)
		if q == nil || over || err != nil || q.ID != a.requests(t)[0].ID {
			t.Fatalf("a request waits: %v %v %v", q, over, err)
		}
		if err := a.cl.Call(t.Context(), "confirm", localapi.ConfirmReq{ID: q.ID, Approve: approve, Terms: q.Terms, Text: q.Text}, nil); err != nil {
			t.Fatal(err)
		}
		if q, over, err := look(token); q != nil || !over || (err == nil) != approve {
			t.Fatalf("decided elsewhere, %v: %v %v %v", approve, q, over, err)
		}
	}
	surfacetest.Eventually(t, 20*time.Second, "the room", func() bool { return b.hasRoom(t, "design") })
	token := invite("")
	join(token)
	if q, over, err := look(token); q != nil || !over || err != nil {
		t.Fatalf("a member joined again: %v %v %v", q, over, err)
	}
	if n := strings.Count(said.String(), "The other computer is in the room."); n != 2 {
		t.Fatalf("said %d times: %q", n, said.String())
	}
}

func TestInviteReturnsAtOnceForAProgram(t *testing.T) {
	t.Parallel()
	d := wholeDaemon(t)
	if _, serr, err := d.run(t, true, "yes\n", "invite", "design"); err != nil || !strings.Contains(serr, "Then run a2p2 confirm here") {
		t.Fatalf("stdout in a pipe: %q %v", serr, err)
	}
	d.outTerm = true
	if out, serr, err := d.run(t, true, "", "invite", "design", "--json"); err != nil || !strings.Contains(out, `"token"`) || strings.Contains(serr, "Waiting") {
		t.Fatalf("--json: %q %q %v", out, serr, err)
	}
}

func TestInviteOffersTheNextFreePortWhenTheDefaultIsTaken(t *testing.T) {
	old := canListen
	t.Cleanup(func() { canListen = old })
	canListen = func(addr string) bool { return !strings.HasSuffix(addr, ":7423") }
	d := wholeDaemon(t)
	_, serr, err := d.run(t, true, "yes\n", "invite", "design")
	if err != nil || !strings.Contains(serr, "Another program has port 7423") || !strings.Contains(serr, "listen on 0.0.0.0:7424") ||
		strings.Count(serr, "Type yes") != 1 {
		t.Fatalf("%q %v", serr, err)
	}
	var st localapi.Status
	if err := d.cl.Call(t.Context(), "status", localapi.StatusReq{}, &st); err != nil || st.Network.Listen != "0.0.0.0:7424" {
		t.Fatalf("listens on %q %v", st.Network.Listen, err)
	}
}
