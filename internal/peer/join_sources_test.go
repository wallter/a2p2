package peer

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/node"
)

func atClock(l *sourceLimit) *time.Time {
	now := time.Now()
	l.now = func() time.Time { return now }
	return &now
}

func TestOneIPv6Slash64CannotRefuseOtherJoiners(t *testing.T) {
	t.Parallel()
	l := newSourceLimit()
	atClock(l)
	admitted := 0
	for i := 0; i < 2*maxJoinSources; i++ {
		if ok, _ := l.allow(fmt.Sprintf("2001:db8:1:2::%x", i+1), false); ok {
			admitted++
		}
	}
	if want := joinGroupShare * joinAdmits; admitted != want {
		t.Errorf("one /64 was admitted %d times, its budget is %d", admitted, want)
	}
	for _, honest := range []string{"198.51.100.9", "2001:db8:1:3::1"} {
		if ok, _ := l.allow(honest, false); !ok {
			t.Errorf("an honest joiner at %s was refused", honest)
		}
	}
}

func TestOneAddressOfASharedSlash64KeepsItsOwnJoinBudget(t *testing.T) {
	t.Parallel()
	l := newSourceLimit()
	atClock(l)
	count := func(src string, poll bool, n int) int {
		ok := 0
		for range n {
			if y, _ := l.allow(src, poll); y {
				ok++
			}
		}
		return ok
	}
	if got := count("2001:db8:1:2::1", false, 3*joinAdmits); got != joinAdmits {
		t.Fatalf("one address was admitted %d opens, its budget is %d", got, joinAdmits)
	}
	if got := count("2001:db8:1:2::2", false, joinAdmits); got != joinAdmits {
		t.Fatalf("a neighbour in the same /64 was admitted %d of %d opens", got, joinAdmits)
	}
	if got := count("2001:db8:1:2::2", true, joinPolls); got != joinPolls {
		t.Fatalf("the neighbour's polls: %d of %d", got, joinPolls)
	}
}

func TestJoinRouteReadsNoBodyOnceASourceSpentItsReads(t *testing.T) {
	t.Parallel()
	route := joinV3Route(&countH{})
	var read atomic.Int64
	do := func(op string) int {
		body := &countReader{r: strings.NewReader(`{"v":3,"op":"` + op + `","secret":"x"}`), n: &read}
		r := httptest.NewRequest(http.MethodPost, pathJoinV3, body)
		r.RemoteAddr = "198.51.100.7:4000"
		w := httptest.NewRecorder()
		route.ServeHTTP(w, r)
		return w.Code
	}
	for range joinReads {
		do(wire.JoinOpen)
	}
	before := read.Load()
	if code := do(wire.JoinPoll); code != http.StatusTooManyRequests {
		t.Fatalf("a request past the reads budget: %d", code)
	}
	if read.Load() != before {
		t.Fatal("the body of a request past the reads budget was read")
	}
}

type countReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func TestAFullJoinSourceTableForgetsTheOldestNotTheNewcomer(t *testing.T) {
	set(t, &maxJoinSources, 4)
	l := newSourceLimit()
	now := atClock(l)
	for i := 0; i < maxJoinSources; i++ {
		l.allow(fmt.Sprintf("198.51.100.%d", i+1), false)
		*now = now.Add(time.Second)
	}
	if ok, _ := l.allow("203.0.113.5", false); !ok {
		t.Fatal("a new source was refused while the table was full")
	}
	if l.groups.Len() > maxJoinSources {
		t.Fatalf("the table holds %d sources", l.groups.Len())
	}
	if l.groups.Get("198.51.100.1") != nil || l.groups.Get("198.51.100.4") == nil {
		t.Fatal("the source heard from least recently was not the one forgotten")
	}
}

func TestJoinPollsAreNotRefusedByOpensFromTheSameSource(t *testing.T) {
	t.Parallel()
	h := &countH{}
	route := joinV3Route(h)
	do := func(op string) int {
		body := `{"v":3,"op":"` + op + `","secret":"x"}`
		r := httptest.NewRequest(http.MethodPost, pathJoinV3, bytes.NewReader([]byte(body)))
		r.RemoteAddr = "198.51.100.7:4000"
		w := httptest.NewRecorder()
		route.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < joinAdmits; i++ {
		if code := do(wire.JoinOpen); code != http.StatusOK {
			t.Fatalf("open %d: %d", i, code)
		}
	}
	if code := do(wire.JoinOpen); code != http.StatusTooManyRequests {
		t.Fatalf("an open past the budget: %d", code)
	}
	for i := 0; i < joinPolls; i++ {
		if code := do(wire.JoinPoll); code != http.StatusOK {
			t.Fatalf("poll %d after the opens were spent: %d", i, code)
		}
	}
	if code := do(wire.JoinPoll); code != http.StatusTooManyRequests {
		t.Fatalf("a poll past its budget: %d", code)
	}
}

type memberJoinH struct {
	*joinH
	r *node.Rooms
}

func (h memberJoinH) SharesRoom(n string) bool { return h.r.SharesRoom(n) }

func TestAJoinerThatSharesNoRoomYetJoinsThroughTheStrangersPool(t *testing.T) {
	set(t, &maxStrangerConns, 1)
	ida, idb := newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	h := memberJoinH{joinH: &joinH{js: node.NewJoinServer(a)}, r: a}
	addr := serve(t, ida, h, nil)
	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.Invite(bg, room, "", false, []string{addr})
	if err != nil {
		t.Fatal(err)
	}
	j := node.NewJoiner(b, NewJoinClient(idb), node.JoinerOpts{Name: "bee", Sleep: noSleep})
	p, err := j.JoinPreview(bg, inv.Token)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if o, err := j.JoinAccept(bg, inv.Token, p.ID, 0); err != nil || o.State != wire.JoinStateAccepted {
		t.Fatalf("accept: %+v %v", o, err)
	}
	if a.SharesRoom(idb.NodeID()) {
		t.Fatal("the joiner counts as a member before it is signed")
	}
	qs, err := a.Requests(bg)
	if err != nil || len(qs) != 1 {
		t.Fatalf("requests: %+v %v", qs, err)
	}
	if _, err := a.Confirm(bg, qs[0].ID, true, node.ConfirmOpts{}); err != nil {
		t.Fatal(err)
	}
	if os, err := j.Resume(bg, time.Minute); err != nil || len(os) != 1 || os[0].State != wire.JoinStateSigned {
		t.Fatalf("resume: %+v %v", os, err)
	}
	if !a.SharesRoom(idb.NodeID()) {
		t.Fatal("the signed joiner does not count as a member")
	}
}
