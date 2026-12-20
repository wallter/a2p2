package node

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

const loneLeg = 5 * time.Millisecond

func lone(t *testing.T, net *recNet, w, r *snode, room string, listeners ...*snode) (took time.Duration, wr, rw []sent) {
	t.Helper()
	type hold struct {
		server, peer *snode
		initial      chan struct{}
	}
	var holds []hold
	for _, server := range listeners {
		peer := r
		if server == r {
			peer = w
		}
		initial := loneHold(server, peer, room)
		if initial == nil {
			t.Fatalf("before send, %s is not holding a pull from %s", server.name, peer.name)
		}
		holds = append(holds, hold{server, peer, initial})
	}
	at := net.clock.Now()
	id := w.send(room, "lone")
	for !r.holds(room, id) {
		if net.clock.Now().Sub(at) > time.Second {
			t.Fatalf("the message is not at %s 1 s after it was sent", r.name)
		}
		net.run(t, time.Millisecond)
	}
	took = net.clock.Now().Sub(at)
	net.run(t, 10*time.Second)
	for _, h := range holds {
		if final := loneHold(h.server, h.peer, room); final == nil || final == h.initial {
			t.Fatalf("after delivery, %s is not holding a new pull from %s", h.server.name, h.peer.name)
		}
	}
	for _, s := range net.sent() {
		if s.at.Before(at) || s.at.After(at.Add(10*time.Second)) {
			continue
		}
		switch {
		case s.from == w.id && s.to == r.id:
			wr = append(wr, s)
		case s.from == r.id && s.to == w.id:
			rw = append(rw, s)
		}
	}
	return took, wr, rw
}

func loneHold(server, peer *snode, room string) chan struct{} {
	server.x.mu.Lock()
	defer server.x.mu.Unlock()
	return server.x.waiting[[2]string{room, peer.id}]
}

func describe(ss []sent) string {
	out := ""
	for _, s := range ss {
		out += fmt.Sprintf(" [wait %d ms, offer %d]", s.wait, s.offer)
	}
	return out
}

func TestALoneMessageCostsAFixedNumberOfRequestsAndNoTokenWait(t *testing.T) {
	t.Parallel()
	t.Run("pulled by the outbound-only machine", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			net, a, b, room := outboundPair(t, loneLeg)
			for i := range 3 {
				net.run(t, 5*time.Second)
				took, ab, ba := lone(t, net, a, b, room, a)
				t.Logf("message %d: %v; b to a:%s", i+1, took, describe(ba))

				if took != 3*loneLeg {
					t.Fatalf("message %d held at b %v after it was sent, want %v (three legs)", i+1, took, 3*loneLeg)
				}
				if len(ab) != 0 || len(ba) != 3 || ba[0].wait != 0 || ba[1].wait != 0 || ba[2].wait == 0 {
					t.Fatalf("message %d: a to b %d requests, b to a%s; want none, and a continuation, a closing opening and a waiting pull",
						i+1, len(ab), describe(ba))
				}
			}
		})
	})
	t.Run("between two listening machines", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			net := newRecNet()
			net.oneWay = loneLeg
			a, b := newSNode(t, "a", net), newSNode(t, "b", net)
			room := sgroup(t, a, b)
			schedule(t, net, a, b)
			net.run(t, time.Minute)
			for i := range 3 {
				net.run(t, 5*time.Second)
				took, ab, ba := lone(t, net, a, b, room, a, b)
				t.Logf("message %d: %v; a to b:%s; b to a:%s", i+1, took, describe(ab), describe(ba))
				if took != loneLeg {
					t.Fatalf("message %d held at b %v after it was sent, want %v (the offer's first leg)", i+1, took, loneLeg)
				}
				if !offerThenWait(ab) || len(ba) < 2 || len(ba) > 3 || ba[len(ba)-1].wait == 0 {
					t.Fatalf("message %d: a to b%s, b to a%s; want an offer and a waiting pull, "+
						"and one or two requests followed by a waiting pull", i+1, describe(ab), describe(ba))
				}
			}
		})
	})
	t.Run("offered by the outbound-only machine", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			net, a, b, room := outboundPair(t, loneLeg)
			for i := range 3 {
				net.run(t, 5*time.Second)
				took, ba, ab := lone(t, net, b, a, room, a)
				t.Logf("message %d: %v; b to a:%s", i+1, took, describe(ba))

				if took != loneLeg {
					t.Fatalf("message %d held at a %v after it was sent, want %v (one leg)", i+1, took, loneLeg)
				}
				if len(ab) != 0 || !offerThenWait(ba) {
					t.Fatalf("message %d: a to b %d requests, b to a%s; want none, and an offer and a waiting pull",
						i+1, len(ab), describe(ba))
				}
			}
		})
	})
}

func offerThenWait(requests []sent) bool {
	return len(requests) == 2 && requests[0].offer == 1 && requests[0].wait == 0 &&
		requests[1].offer == 0 && requests[1].wait > 0
}
