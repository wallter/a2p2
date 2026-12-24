//go:build scale

package scale

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

// sizes: SCALE_SIZE is MACHINES,ROOMS,AGENTS,MESSAGES. The default is about what one team has today.
func sizeOf(t *testing.T, z size) size {
	if s := os.Getenv("SCALE_SIZE"); s != "" {
		if n, err := fmt.Sscanf(s, "%d,%d,%d,%d", &z.machines, &z.rooms, &z.agents, &z.messages); n != 4 {
			t.Fatal("SCALE_SIZE is MACHINES,ROOMS,AGENTS,MESSAGES: ", err)
		}
	}
	return z
}

// TestOne measures the daemon of one machine that holds everything.
func TestOne(t *testing.T) {
	z := sizeOf(t, size{machines: 3, rooms: 50, agents: 40, messages: 5000})
	w := made(t, z, func(w *world) { w.settle(0) })
	p := w.start(t, 0)
	fmt.Printf("| Call | Median ms | Worst ms | CPU ms |\n|---|---|---|---|\n")
	fmt.Printf("| start | %.0f | | %.0f |\n", ms(p.started), ms(first(p.usage())))
	reader := "reader" + time.Now().Format("150405") // a home that is used again has the last one
	me, other := p.register(reader), p.register("writer")
	busy, none := label(0), localapi.InboxReq{Agent: me}
	room := func(i int) string { return w.rooms[i%len(w.rooms)].id }
	send := func(i int, to ...string) {
		call[localapi.SendResp](p, "send", localapi.SendReq{Agent: other, Room: room(i), Text: text(w.rooms[0].r), To: to})
	}
	inbox := func(q localapi.InboxReq) []localapi.Entry { return call[localapi.InboxResp](p, "inbox", q).Entries }
	busyID := p.register(busy)
	readAll := func() {
		for {
			es := inbox(localapi.InboxReq{Agent: busyID, Limit: 200})
			if len(es) == 0 {
				return
			}
			p.seen(busyID, es)
		}
	}
	readAll()
	p.row("first inbox", 1, func(int) { inbox(none) })
	p.row("send to one", 40, func(i int) { send(i, "agent0000") })
	p.row("send to the room", 40, func(i int) { send(i) })
	p.row("inbox nothing new", 20, func(int) { inbox(none) })
	readAll()
	p.row("inbox nothing new, old agent", 20, func(int) { inbox(localapi.InboxReq{Agent: busyID}) })
	p.row("send, inbox and seen of one", 20, func(i int) {
		send(i, reader)
		es := inbox(none)
		if len(es) != 1 {
			t.Errorf("the inbox has %d entries", len(es))
		}
		p.seen(me, es)
	})
	send(0, reader)
	p.row("unread, for the hook", 20, func(int) { call[localapi.Unread](p, "unread", localapi.UnreadReq{Agent: me, Lines: true}) })
	p.row("history of a room", 20, func(i int) {
		call[localapi.Entries](p, "history", localapi.HistoryReq{Agent: me, Room: room(i), Limit: 20})
	})
	p.row("history of all rooms", 10, func(int) {
		call[localapi.Entries](p, "history", localapi.HistoryReq{Agent: me, Limit: 20})
	})
	p.row("search, found", 10, func(int) {
		call[localapi.Entries](p, "history", localapi.HistoryReq{Agent: me, Limit: 20, Match: "needle"})
	})
	p.row("search, not there", 5, func(int) {
		call[localapi.Entries](p, "history", localapi.HistoryReq{Agent: me, Limit: 20, Match: "zebra"})
	})
	p.row("status", 10, func(int) { call[localapi.Status](p, "status", localapi.StatusReq{}) })
	p.row("whoami", 10, func(int) { call[localapi.IdentityResp](p, "identity", localapi.IdentityReq{Label: reader}) })
	p.row("register a new agent", 5, func(i int) { p.register(fmt.Sprint(reader, i)) })
	g := p.page()
	at := time.Now()
	n := len(g.get("/api/state?room=" + room(0)))
	fmt.Printf("| page, first state (%d KiB) | %.0f | | |\n", n/1024, ms(time.Since(at)))
	p.row("page, state again after a message", 10, func(i int) { send(i); g.get("/api/state?room=" + room(0)) })
	p.row("page, history of a room", 10, func(i int) { g.get("/api/history?room=" + room(i)) })
	now, peak := p.memory()
	fmt.Printf("| memory MiB, now and peak | %.0f | %.0f | |\n", now, peak)
	p.stop()
	p = w.start(t, 0)
	fmt.Printf("| start again | %.0f | | %.0f |\n", ms(p.started), ms(first(p.usage())))
}

func first[A, B any](a A, _ B) A { return a }
