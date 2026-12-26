//go:build scale

package scale

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// copies gives every machine the rooms and messages of machine 0, and connects them.
func (w *world) copies() {
	connected := filepath.Join(w.homes[0], "connected") // by an earlier run with SCALE_DIR
	if _, err := os.Stat(connected); err == nil {
		return
	}
	for _, home := range w.homes[1:] {
		copyFile(filepath.Join(w.homes[0], "a2p2.db"), filepath.Join(home, "a2p2.db"))
	}
	w.connect(w.machines)
	check(os.WriteFile(connected, nil, 0o600))
}

func (w *world) startAll(t *testing.T) []*process {
	var ps []*process
	for i := range w.homes {
		ps = append(ps, w.start(t, i))
	}
	return ps
}

type load struct {
	cpu   time.Duration
	bytes int64
}

func usageOf(ps []*process) (l load) {
	for _, p := range ps {
		cpu, n := p.usage()
		l.cpu, l.bytes = l.cpu+cpu, l.bytes+n
	}
	return l
}

func (l load) since(b load) load { return load{l.cpu - b.cpu, l.bytes - b.bytes} }

// TestIdle measures daemons that hold the same rooms and have nothing to say.
func TestIdle(t *testing.T) {
	z := sizeOf(t, size{machines: 3, rooms: 50, agents: 40, messages: 1000})
	w := made(t, z, func(w *world) {
		w.open(0, func(st *store.Store, _ *node.Rooms, _ *node.Surface) { w.write(st, time.Now()) })
	})
	w.copies()
	ps := w.startAll(t)
	time.Sleep(30 * time.Second)
	end := ps[0].profiled(fmt.Sprintf("idle of %d", z.machines))
	const window = 2 * time.Minute // two rounds of waiting pulls
	before, at := usageOf(ps), time.Now()
	time.Sleep(window)
	d := usageOf(ps).since(before)
	end()
	hours := time.Since(at).Hours() * float64(z.machines)
	now, _ := ps[0].memory()
	fmt.Printf("| idle, per machine and hour | CPU %.0f s | %.1f MiB sent and received | memory %.0f MiB |\n",
		d.cpu.Seconds()/hours, 2*float64(d.bytes)/(1<<20)/hours, now) // each byte is sent by one and received by another
}

// TestCatchUp measures a machine that has the room but none of its messages.
func TestCatchUp(t *testing.T) {
	z := sizeOf(t, size{machines: 2, rooms: 1, agents: 16, messages: 5000})
	w := made(t, z, func(w *world) {
		w.open(0, func(st *store.Store, _ *node.Rooms, _ *node.Surface) { w.write(st, time.Now()) })
	})
	_ = os.Remove(filepath.Join(w.homes[1], "a2p2.db"))
	w.addRooms(1)
	w.connect(1)
	from, to := w.start(t, 0), w.start(t, 1)
	endFrom, endTo := from.profiled("catch up, giving"), to.profiled("catch up, taking")
	last := call[localapi.Entries](from, "history", localapi.HistoryReq{Room: w.rooms[0].id, Limit: 1}).Entries[0].ID
	at := time.Now()
	var firstAt time.Duration
	for {
		es := call[localapi.Entries](to, "history", localapi.HistoryReq{Room: w.rooms[0].id, Limit: 1}).Entries
		if len(es) > 0 && firstAt == 0 {
			firstAt = time.Since(at)
		}
		if len(es) > 0 && es[0].ID == last {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	took := time.Since(at)
	endFrom()
	endTo()
	gave, n := from.usage()
	got, _ := to.usage()
	_, peak := to.memory()
	fmt.Printf("| fetch %d messages | first after %.1f s, all after %.1f s | %.1f MiB, %.1f KiB a message | CPU giving %.1f s, taking %.1f s | peak %.0f MiB |\n",
		z.messages, firstAt.Seconds(), took.Seconds(), float64(n)/(1<<20), float64(n)/1024/float64(z.messages), gave.Seconds(), got.Seconds(), peak)
}

// TestArrival measures the time from a send to the end of a wait on another
// machine, alone and while ten rooms are busy.
func TestArrival(t *testing.T) {
	z := sizeOf(t, size{machines: 3, rooms: 50, agents: 40, messages: 5000})
	w := made(t, z, func(w *world) {
		w.open(0, func(st *store.Store, _ *node.Rooms, _ *node.Surface) { w.write(st, time.Now()) })
	})
	w.copies()
	ps := w.startAll(t)
	writer, reader := ps[0].register("writer"), ps[1].register("reader")
	var noise []string
	for _, p := range ps {
		noise = append(noise, p.register("noise"))
	}
	time.Sleep(30 * time.Second) // until the pulls of the start are done
	node1 := call[localapi.Status](ps[1], "status", localapi.StatusReq{}).Node
	measure := func(what string) {
		var took []time.Duration
		before := usageOf(ps)
		began := time.Now()
		for range 40 {
			got := make(chan []localapi.Entry)
			go func() {
				got <- call[localapi.InboxResp](ps[1], "inbox", localapi.InboxReq{Agent: reader, WaitMS: 30_000}).Entries
			}()
			time.Sleep(200 * time.Millisecond)
			at := time.Now()
			call[localapi.SendResp](ps[0], "send", localapi.SendReq{Agent: writer, Room: w.rooms[0].id, Text: "ping", To: []string{"reader@" + node1}})
			es := <-got
			took = append(took, time.Since(at))
			if len(es) != 1 {
				t.Errorf("%d entries arrived", len(es))
			}
			ps[1].seen(reader, es)
		}
		slices.Sort(took)
		d := usageOf(ps).since(before)
		fmt.Printf("| send to arrival, %s | %.0f | %.0f | %.0f | %.0f | CPU of all %.2f s a second |\n", what,
			ms(took[4]), ms(took[20]), ms(took[36]), ms(took[39]), d.cpu.Seconds()/time.Since(began).Seconds())
	}
	fmt.Printf("| with %v each way | 10 %% within ms | half | 90 %% | all | |\n|---|---|---|---|---|---|\n", delay())
	measure("other rooms idle")
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for n := range 10 { // each room gets a post every two seconds
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := n % len(ps)
			for i := 0; ctx.Err() == nil; i++ {
				call[localapi.SendResp](ps[p], "send", localapi.SendReq{Agent: noise[p], Room: w.rooms[1+n%(z.rooms-1)].id, Text: "status " + words})
				select {
				case <-ctx.Done():
				case <-time.After(2 * time.Second):
				}
			}
		}()
	}
	end := ps[1].profiled("arrival, busy")
	measure("ten rooms busy")
	end()
	stop()
	wg.Wait()
}

// TestWaiting measures many agents of one machine that wait when a post to everyone comes.
func TestWaiting(t *testing.T) {
	z := sizeOf(t, size{machines: 3, rooms: 50, agents: 40, messages: 5000})
	w := made(t, z, func(w *world) { w.settle(0) })
	p := w.start(t, 0)
	const waiters = 100
	room := w.rooms[0].id
	ids := make([]string, waiters)
	for i := range ids {
		ids[i] = p.register(fmt.Sprintf("waiter%03d", i))
		call[localapi.LevelResp](p, "level", localapi.LevelReq{Agent: ids[i], Room: room, Level: store.LevelAll})
	}
	writer := p.register("writer")
	end := p.profiled("waiting")
	fmt.Printf("| %d waiting agents | first told ms | last told ms | CPU ms to start waiting | CPU ms to tell all |\n|---|---|---|---|---|\n", waiters)
	for round := range 5 {
		var wg sync.WaitGroup
		told := make([]time.Time, waiters)
		mail := make([][]localapi.Entry, waiters)
		idle, _ := p.usage()
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				mail[i] = call[localapi.MailResp](p, "wait", localapi.MailReq{InboxReq: localapi.InboxReq{Agent: id, WaitMS: 60_000}}).Entries
				told[i] = time.Now()
			}()
		}
		for cpu := time.Duration(-1); ; { // until all have looked and wait
			time.Sleep(500 * time.Millisecond)
			now, _ := p.usage()
			if now-cpu < 5*time.Millisecond {
				break
			}
			cpu = now
		}
		ready, _ := p.usage()
		at := time.Now()
		call[localapi.SendResp](p, "send", localapi.SendReq{Agent: writer, Room: room, Text: "@everyone stop and read this"})
		wg.Wait()
		done, _ := p.usage()
		slices.SortFunc(told, time.Time.Compare)
		fmt.Printf("| round %d | %.0f | %.0f | %.0f | %.0f |\n", round+1, ms(told[0].Sub(at)), ms(told[waiters-1].Sub(at)), ms(ready-idle), ms(done-ready))
		for i, id := range ids {
			if len(mail[i]) != 1 {
				t.Fatalf("waiter %d got %d entries", i, len(mail[i]))
			}
			p.seen(id, mail[i])
		}
	}
	end()
}
