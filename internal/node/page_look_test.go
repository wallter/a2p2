package node

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestALookAfterAMessageWalksOnlyItsRoom(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	// Use fixed IDs with distinct store version slots. Random rooms can share
	// a slot, in which case refreshing both rooms is correct.
	var seq byte
	e.s.m.rand = func(b []byte) { seq++; b[len(b)-1] = seq }
	var rooms []string
	for i := range 6 {
		r, err := e.s.CreateRoom(t.Context(), fmt.Sprint("room", i))
		if err != nil {
			t.Fatal(err)
		}
		e.send(SendInput{Agent: a, Room: r.ID, Text: "post"})
		rooms = append(rooms, r.ID)
	}
	l := newPageLooks(t, e.s)
	l.look(rooms[0])
	if l.walks != 1 || l.rooms != len(rooms)+1 { // and the local room
		t.Fatalf("the first look made %d walks of %d rooms", l.walks, l.rooms)
	}
	l.rooms = 0
	e.send(SendInput{Agent: a, Room: rooms[3], Text: "ship it?", To: []string{e.s.HumanID()}})
	if v := l.look(rooms[0]); l.rooms != 1 || len(v.Questions) != 1 || len(v.Entries) != 1 || len(v.Counts) != len(rooms) {
		t.Fatalf("walked %d rooms; %s, counts %v", l.rooms, shownOnPage(v), v.Counts)
	}
	l.rooms = 0
	if v := l.look(rooms[3]); l.rooms != 1 || len(v.Entries) != 1 {
		t.Fatalf("selecting another room walked %d rooms and gave %s", l.rooms, shownOnPage(v))
	}
	e.read(b)
	l.rooms = 0
	l.look(rooms[0])
	l.look(rooms[3])
	if l.rooms != 0 {
		t.Fatalf("what another agent read made the looks walk %d rooms", l.rooms)
	}
}

// lookWorld is a machine with rooms of its own and rooms shared with another.
type lookWorld struct {
	t           *testing.T
	g           *rand.Rand
	here, other *lnode
	s           *Surface
	rooms       []string // the last three are shared
	agents      []string
	sent        []SendInput // with the id of the message in Replaces
	away        []SendInput // of the other machine
	did         map[string]int
}

const sharedRooms = 3

func newLookWorld(t *testing.T, seed uint64) *lookWorld {
	clock := lclock()
	w := &lookWorld{t: t, g: rand.New(rand.NewPCG(seed, 1)), did: map[string]int{},
		here: newLNode(t, "here", clock), other: newLNode(t, "other", clock)}
	var err error
	if w.s, err = OpenSurface(t.Context(), w.here.m, w.here.r, SurfaceOpts{Name: "here"}); err != nil {
		t.Fatal(err)
	}
	w.rooms = []string{w.s.LocalRoom(), w.here.create("own1"), w.here.create("own2")}
	for i := range sharedRooms {
		room := w.other.create(fmt.Sprint("shared", i))
		w.other.change(room, Change{Kind: core.EntryAdd, Target: w.here.id, Name: "here", History: true})
		w.other.change(room, Change{Kind: core.EntryAdmin, Target: w.here.id})
		w.here.pin(room, w.other)
		w.here.pull(room, w.other)
		w.rooms = append(w.rooms, room)
	}
	w.other.register("far")
	for _, label := range []string{"a", "b"} {
		w.register(label)
	}
	return w
}

func (w *lookWorld) register(label string) {
	a, err := w.s.Register(w.t.Context(), "test", label, "/work")
	if err != nil {
		w.t.Fatal(err)
	}
	w.agents = append(w.agents, a.ID)
}

func randomOf[T any](g *rand.Rand, xs []T) T { return xs[g.IntN(len(xs))] }

func (w *lookWorld) shared() string { return randomOf(w.g, w.rooms[len(w.rooms)-sharedRooms:]) }

// step does one thing that may change what the person has unread.
func (w *lookWorld) step(ctx context.Context, n int) (what string) {
	var err error
	post := func(in SendInput) {
		var s Sent
		if s, err = w.s.Send(ctx, in); err == nil && in.Replaces == "" {
			w.sent = append(w.sent, SendInput{Agent: in.Agent, Room: in.Room, Replaces: s.ID})
		}
	}
	page := func(room string) PageInboxView {
		v, perr := w.s.PageInbox(ctx, room)
		if perr != nil {
			w.t.Fatal(perr)
		}
		return v
	}
	text := randomOf(w.g, []string{"text ", "for @human: ", "ship it? "}) + fmt.Sprint(n)
	switch k := w.g.IntN(100); {
	case k < 14:
		what = "post"
		post(SendInput{Agent: randomOf(w.g, w.agents), Room: randomOf(w.g, w.rooms), Text: text})
	case k < 24:
		what = "to the person"
		post(SendInput{Agent: randomOf(w.g, w.agents), Room: randomOf(w.g, w.rooms), Text: text, To: []string{w.s.HumanID()}, Choices: randomOf(w.g, [][]string{nil, {"yes", "no"}})})
	case k < 32 && len(w.sent) > 0:
		what = "replace or withdraw"
		in := randomOf(w.g, w.sent)
		in.Text = randomOf(w.g, []string{"", text})
		post(in)
	case k < 46:
		what = "read"
		v := page(randomOf(w.g, w.rooms))
		es := append(v.Entries, v.Questions...)
		es = es[:min(len(es), 1+w.g.IntN(4))]
		if err = w.s.Listed(ctx, w.s.HumanID(), es); err == nil && w.g.IntN(4) > 0 {
			for _, e := range es {
				_, serr := w.s.Seen(ctx, w.s.HumanID(), []store.Read{{Key: e.Key, Version: e.Version}})
				err = cmp.Or(err, serr)
			}
		}
	case k < 52:
		what = "answer or handle a question"
		if qs := page("").Questions; len(qs) > 0 {
			if q := randomOf(w.g, qs); w.g.IntN(2) == 0 {
				post(SendInput{Agent: w.s.HumanID(), ReplyTo: q.ID, Text: "yes"})
			} else {
				_, err = w.s.PersonAck(ctx, q.ID, q.Version)
			}
		}
	case k < 66:
		what = "written far away"
		w.here.tick()
		if len(w.away) > 0 && w.g.IntN(3) == 0 {
			in := randomOf(w.g, w.away)
			if w.g.IntN(2) == 0 {
				_, err = w.other.m.Withdraw(ctx, in.Room, "far", in.Replaces)
			} else {
				_, err = w.other.m.Replace(ctx, in.Room, "far", in.Replaces, text)
			}
			break
		}
		d := Draft{Room: w.shared(), Agent: "far", Text: text}
		if w.g.IntN(3) == 0 {
			d.To = []core.Addressee{{Node: w.here.id, Agent: HumanLabel}}
		}
		var s Sent
		if s, err = w.other.m.Send(ctx, d); err == nil {
			w.away = append(w.away, SendInput{Room: d.Room, Replaces: s.ID})
		}
	case k < 80:
		what = "delivery"
		room := w.shared()
		rs := w.other.records(room)
		for _, r := range rs[:w.g.IntN(len(rs)+1)] {
			w.here.take(r)
		}
	case k < 88:
		what = "level"
		var rooms []string // all
		if w.g.IntN(3) > 0 {
			rooms = []string{randomOf(w.g, w.rooms)}
		}
		_, err = w.here.m.SetLevels(ctx, rooms, HumanLabel, randomOf(w.g, []string{store.LevelAll, store.LevelAddressed, store.LevelNone}))
	case k < 91:
		what = "new agent"
		w.register(fmt.Sprint("new", n))
	case k < 95:
		what = "days go by"
		*w.here.clock = w.here.clock.Add(time.Duration(1+w.g.IntN(12)) * 24 * time.Hour)
	case k < 97:
		what = "texts end"
		err = w.here.m.Prune(ctx)
	case k < 98 && len(w.rooms) > sharedRooms+1:
		what = "leave a room"
		if err = w.s.Leave(ctx, w.rooms[1]); err == nil {
			w.rooms = slices.Delete(w.rooms, 1, 2)
		}
	case k < 99:
		what = "a member leaves"
		room := w.shared()
		if slices.Contains(w.here.state(room).Members, w.other.id) {
			w.here.change(room, Change{Kind: core.EntryRemove, Target: w.other.id})
		}
	default:
		what = "a room is set aside"
		if n > 150 { // no way back
			room := w.shared()
			w.here.r.quarantine(room, "x", "test")
			w.here.m.wakes.touch(room)
		}
	}
	if err == nil {
		w.did[what]++
	}
	return what
}

// TestAKeptLookEqualsAWholeWalk makes random changes, and after each compares a
// look through what is kept with one that walks all rooms.
func TestAKeptLookEqualsAWholeWalk(t *testing.T) {
	t.Parallel()
	seeds, steps := uint64(12), 220
	if raceDetector { // about ten times as slow, and what is tested is no race
		seeds = 3
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			w := newLookWorld(t, seed)
			ctx := t.Context()
			kept := 0
			for n := range steps {
				what := w.step(ctx, n)
				for _, room := range []string{"", randomOf(w.g, w.rooms)} {
					walked := 0
					w.s.scanned = func(rooms int, _ time.Time) { walked += rooms }
					got, err := w.s.LookAtPage(ctx, room)
					w.s.scanned = nil
					if err != nil {
						t.Fatal(err)
					}
					kept += len(w.s.page.of) - walked
					want, err := w.s.PageInbox(ctx, room)
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("step %d, after %s, room %q:\nkept   %s %v %v %d\nwalked %s %v %v %d\n%+v\n%+v", n, what, room,
							shownOnPage(got), got.Counts, got.Mentions, got.Waiting, shownOnPage(want), want.Counts, want.Mentions, want.Waiting, got, want)
					}
				}
			}
			if kept == 0 {
				t.Fatal("nothing was ever kept")
			}
			t.Log("done, by kind:", w.did, "; parts used again:", kept)
		})
	}
}
