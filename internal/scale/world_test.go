//go:build scale

// Package scale measures a2p2 at sizes that no test uses. The build tag keeps it
// out of every test run. It makes throwaway homes with synthetic rooms and
// messages, starts real daemons on them and prints tables:
//
//	SCALE_SIZE=3,500,400,50000 go test -tags scale -count=1 -v -run 'TestOne$' ./internal/scale
//
// SCALE_SIZE is machines, rooms, agents, messages. The tests are TestOne (the calls
// of one machine), TestWaiting (100 agents wait), TestIdle, TestCatchUp and
// TestArrival (several machines on loopback). SCALE_DIR keeps the homes for the
// next run (0.4 GB for the size above), SCALE_PROFILE takes a CPU profile of each row,
// and SCALE_DELAY_MS=40 lets what the machines send each other take 40 ms each way.
package scale

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/store"
)

const (
	days = 25 // the age of the oldest message; text expires after 30
	team = 8  // agents that work in one room
)

type size struct {
	machines, rooms, agents, messages int
	even                              bool // every room is as busy as the others
}

// world is a set of homes that hold the same rooms and messages.
type world struct {
	size
	homes []string
	ids   []*peer.Identity
	rooms []*roomGen
	keys  core.KeySet
	began time.Time
}

// roomGen writes the history of one room.
type roomGen struct {
	id      string
	r       *rand.Rand
	entries [][]byte
	heads   map[int]*core.Record // the last record of each machine
	day     map[int]int
	recent  []*core.Record
	due     []time.Time
}

func label(i int) string { return fmt.Sprintf("agent%04d", i) }

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

// newWorld makes the homes and rooms under dir. Only the first home has a database yet.
func newWorld(dir string, z size) *world {
	w := &world{size: z, keys: core.KeySet{}, began: time.Now().Add(-days * 24 * time.Hour)}
	for i := range z.machines {
		home := filepath.Join(dir, fmt.Sprintf("m%02d", i))
		check(os.MkdirAll(home, 0o700))
		w.homes = append(w.homes, home)
		w.ids = append(w.ids, must(peer.LoadIdentity(home)))
		w.keys.Add(w.ids[i].Key.Public())
	}
	for n := range z.rooms {
		g := &roomGen{r: rand.New(rand.NewSource(int64(n))), heads: map[int]*core.Record{}, day: map[int]int{}}
		var id [16]byte
		g.r.Read(id[:])
		g.id = "r_" + hex.EncodeToString(id[:])
		f := core.EntryFields{Room: g.id, Seq: 1, Kind: core.EntryCreate, Label: fmt.Sprintf("room%04d", n), Created: w.began}
		e := must(core.NewEntry(w.ids[0].Key, f))
		g.entries = append(g.entries, e.Wire())
		for i := 1; i < z.machines; i++ {
			e = must(core.NewEntry(w.ids[0].Key, core.EntryFields{Room: g.id, Seq: int64(i + 1), Prev: e.ID(), Parents: []string{e.ID()},
				Kind: core.EntryAdd, Target: w.ids[i].NodeID(), TargetKey: w.ids[i].Key.Public(), Name: fmt.Sprintf("m%02d", i),
				History: true, Created: w.began}))
			g.entries = append(g.entries, e.Wire())
		}
		w.rooms = append(w.rooms, g)
	}
	r := rand.New(rand.NewSource(1))
	for n := range z.messages {
		x := r.Float64()
		if !z.even {
			x *= r.Float64() // some rooms are much busier
		}
		g := w.rooms[int(float64(z.rooms)*x)]
		g.due = append(g.due, w.began.Add(time.Duration(n)*(days*24*time.Hour/time.Duration(z.messages))))
	}
	return w
}

// next signs the room's next record.
func (w *world) next(n int, at time.Time) *core.VerifiedRecord {
	g := w.rooms[n]
	member := func() (machine, agent int) {
		a := (n*7 + g.r.Intn(team)) % w.agents
		return a % w.machines, a
	}
	from, agent := member()
	key := w.ids[from].Key
	f := core.RecordFields{Room: g.id, Agent: label(agent), Created: at, Kind: core.KindMessage}
	last := g.heads[from]
	if day := int(at.Sub(w.began)/(24*time.Hour)) + 1; last == nil || g.day[from] != day { // each daemon starts once a day
		f.Seq, f.Epoch, g.day[from] = 1, fmt.Sprintf("%08x%08x", day, from+1), day
		if last != nil {
			f.Links = []core.Link{{Epoch: last.Fields().Epoch, Seq: last.Fields().Seq, ID: last.ID()}}
		}
	} else {
		f.Seq, f.Epoch, f.Prev = last.Fields().Seq+1, last.Fields().Epoch, last.ID()
	}
	var old *core.Record
	if len(g.recent) > 0 {
		old = g.recent[g.r.Intn(len(g.recent))]
	}
	switch x := g.r.Intn(100); {
	case old != nil && x < 4 && old.Author() == key.NodeID():
		f.Kind, f.Ref, f.Agent, f.Version, f.Text = core.KindReplace, old.ID(), old.Fields().Agent, at.UnixMilli(), text(g.r)
	case old != nil && x < 34:
		of := old.Fields()
		f.Parent, f.Thread, f.Text = old.ID(), of.Thread, text(g.r)
		if f.Thread == "" {
			f.Thread = old.ID()
		}
		f.To = []core.Addressee{{Node: old.Author(), Agent: of.Agent}}
	case x < 75:
		to, a := member()
		f.To, f.Text = []core.Addressee{{Node: w.ids[to].NodeID(), Agent: label(a)}}, text(g.r)
	case x < 82:
		f.Text = "@everyone " + text(g.r)
	default:
		f.Text = text(g.r)
	}
	rec := must(core.NewRecord(key, f))
	g.heads[from] = rec
	if f.Kind == core.KindMessage {
		if g.recent = append(g.recent, rec); len(g.recent) > 10 {
			g.recent = g.recent[1:]
		}
	}
	return must(rec.Verified(w.keys.Lookup))
}

const words = "the build of branch passes on linux but not mac so please look at test file and say which change you want first " +
	"error in func handler returns nil when store is closed retry after migration review patch lines 120 to 180 needle "

// text is 100 bytes to 4 KB long, mostly short.
func text(r *rand.Rand) string {
	n := 100 + int(3900*r.Float64()*r.Float64()*r.Float64())
	ws := strings.Fields(words)
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(ws[r.Intn(len(ws))])
		b.WriteByte(" \n"[r.Intn(12)/11])
	}
	return b.String()
}

// open runs fn on what a daemon of machine i would hold open.
func (w *world) open(i int, fn func(st *store.Store, rooms *node.Rooms, s *node.Surface)) {
	ctx := context.Background()
	st := must(store.OpenTest(filepath.Join(w.homes[i], "a2p2.db")))
	defer st.Close()
	m := node.NewMachine(st, w.ids[i].Key, node.MachineOpts{})
	rooms := must(node.OpenRooms(ctx, m))
	s := must(node.OpenSurface(ctx, m, rooms, node.SurfaceOpts{Name: filepath.Base(w.homes[i])}))
	defer s.Close()
	fn(st, rooms, s)
	check(st.Scrub(ctx))
}

// addRooms gives the store the rooms with all their members, and no message.
func (w *world) addRooms(i int) {
	ctx := context.Background()
	st := must(store.OpenTest(filepath.Join(w.homes[i], "a2p2.db")))
	for n, g := range w.rooms {
		e := must(must(core.ParseEntry(g.entries[0])).Verified(nil))
		row := store.LogRow{ID: e.ID(), Author: e.Author(), Seq: 1, Header: e.Header(), Sig: e.Sig(), State: store.LogAccepted}
		must(st.CreateLogRoom(ctx, g.id, fmt.Sprintf("room%04d", n), row,
			[]store.RoomMember{{Node: e.Author(), Member: true, Admin: true, Admitted: true}}, w.began))
	}
	check(st.Close())
	w.open(i, func(_ *store.Store, rooms *node.Rooms, _ *node.Surface) {
		for _, g := range w.rooms {
			must(rooms.Receive(ctx, g.id, 0, g.entries...))
		}
	})
}

// write signs the messages due before end and stores them in the order of time, about.
func (w *world) write(st *store.Store, end time.Time) {
	const slices = 40
	for range slices {
		var wg sync.WaitGroup
		slots := make(chan struct{}, 8)
		out := make([][]*core.VerifiedRecord, len(w.rooms))
		for n, g := range w.rooms {
			k := 0
			for k < len(g.due) && k < 1+w.messages/len(w.rooms)/slices*2 && g.due[k].Before(end) {
				k++
			}
			if k == 0 {
				continue
			}
			wg.Add(1)
			slots <- struct{}{}
			go func() {
				defer func() { <-slots; wg.Done() }()
				for _, at := range g.due[:k] {
					out[n] = append(out[n], w.next(n, at))
				}
				g.due = g.due[k:]
			}()
		}
		wg.Wait()
		left := 0
		for n, rs := range out {
			left += len(rs)
			w.put(st, w.rooms[n].id, rs)
		}
		if left == 0 {
			return
		}
	}
	w.write(st, end)
}

func (w *world) put(st *store.Store, room string, rs []*core.VerifiedRecord) {
	if len(rs) == 0 {
		return
	}
	now := time.Now()
	must(st.Exchange(context.Background(), room, 0, func(tx *store.Tx) error {
		for _, r := range rs {
			out, err := tx.PutRecordPlanned(r, 0, func(*store.Reader) (store.RecordPlan, error) { return store.RecordPlan{Now: now}, nil })
			if err != nil || out != store.OutcomeStored {
				return fmt.Errorf("put: %s %v", out, err)
			}
		}
		return nil
	}))
}

// settle registers the agents of machine i, writes the last tenth of the
// messages and lets every agent read all but its newest mail.
func (w *world) settle(i int) {
	ctx := context.Background()
	last := time.Now().Add(-days * 24 * time.Hour / 10)
	w.open(i, func(st *store.Store, _ *node.Rooms, _ *node.Surface) { w.write(st, last) })
	w.open(i, func(st *store.Store, _ *node.Rooms, s *node.Surface) {
		var ids []string
		for a := i; a < w.agents; a += w.machines {
			ids = append(ids, must(s.Register(ctx, "bench", label(a), "/work")).ID)
		}
		for _, end := range []time.Time{time.Now().Add(-6 * time.Hour), time.Now()} {
			w.write(st, end)
			if end.After(last.Add(days * 24 * time.Hour / 10)) {
				break
			}
			for _, id := range ids[:min(len(ids), 10)] { // the others have never looked: draining them all takes minutes
				drain(s, id)
			}
		}
	})
}

func drain(s *node.Surface, agent string) {
	ctx := context.Background()
	for {
		v := must(s.Inbox(ctx, agent, "", node.InboxOpts{Limit: 200}))
		if len(v.Entries) == 0 {
			return
		}
		reads := make([]store.Read, 0, len(v.Entries))
		for _, e := range v.Entries {
			reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
		}
		must(s.Seen(ctx, agent, reads))
	}
}

func copyFile(from, to string) {
	in := must(os.Open(from))
	defer in.Close()
	out := must(os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600))
	must(io.Copy(out, in))
	check(out.Close())
}

// made returns the world of size z whose machine 0 has the database that make
// writes. With SCALE_DIR set the homes stay there, and
// the next run goes on with them.
func made(t *testing.T, z size, make func(*world)) *world {
	at := time.Now()
	dir := os.Getenv("SCALE_DIR")
	if dir == "" {
		dir = must(os.MkdirTemp("/tmp", "a2p2scale"))
		t.Cleanup(func() { os.RemoveAll(dir) })
	} else {
		dir = filepath.Join(dir, fmt.Sprintf("%s-%d-%d-%d-%d", t.Name(), z.machines, z.rooms, z.agents, z.messages))
	}
	w := newWorld(dir, z)
	db := filepath.Join(w.homes[0], "a2p2.db")
	if _, err := os.Stat(filepath.Join(dir, "made")); err != nil {
		w.addRooms(0)
		make(w)
		check(os.WriteFile(filepath.Join(dir, "made"), nil, 0o600))
	}
	size := float64(must(os.Stat(db)).Size())
	fmt.Printf("\n%d machines, %d rooms, %d agents, %d messages: ready in %.0f s, database %.0f MiB, %.1f KiB a message\n\n",
		z.machines, z.rooms, z.agents, z.messages, time.Since(at).Seconds(), size/(1<<20), size/1024/float64(max(1, z.messages)))
	return w
}
