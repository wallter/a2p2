package node

// A hub room (docs/DESIGN.md section 4): one always-on member listens, and
// every laptop connects out only and cannot reach any other laptop. The
// star suite runs the whole exchange on the fake clock with the schedulers,
// the files and the joins, and shows that each feature of a room works
// through the hub alone, and that no laptop ever tries another.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// star is one room of hubs and laptops. Only a hub takes connections.
type star struct {
	t     *testing.T
	net   *recNet
	fn    *memFiles
	jn    *starJoins
	hubs  []*snode
	laps  []*snode
	files map[*snode]*Files
	room  string
	// removed is when a laptop was removed from the room: what it sends
	// after is not the star's to answer for (with no member left that it
	// can dial, a scheduler tries every member, as it always has).
	removed map[string]time.Time
}

// seen is the time a feature has to reach every machine: the budget and
// the hub's wake-ups bound it far below this (the star of four spokes, a
// worst delay of a few hundred ms), so it fails only a stall.
const starSeen = 5 * time.Second

// newStar makes hubs named hub, hub2 and laptops l1, l2 ..., all in one
// room that the first hub made, admitted with history. Each machine's
// address book holds the hubs' addresses and nothing else, as an invite
// and the hubs' own words would leave it, and a laptop takes no
// connection.
func newStar(t *testing.T, nHubs, nLaps int) *star { return newStarJitter(t, nHubs, nLaps, 0.5) }

// newStarJitter is newStar with the schedulers' jitter fixed at j in
// [0, 1): 0.5 is none, near 1 the longest back-off.
func newStarJitter(t *testing.T, nHubs, nLaps int, j float64) *star {
	t.Helper()
	net := newRecNet()
	net.oneWay = 5 * time.Millisecond
	s := &star{t: t, net: net, fn: newMemFiles(net.memNet), jn: &starJoins{at: map[string]*snode{}}, files: map[*snode]*Files{}, removed: map[string]time.Time{}}
	for i := range nHubs {
		name := "hub"
		if i > 0 {
			name = fmt.Sprintf("hub%d", i+1)
		}
		h := newSNode(t, name, net)
		s.hubs = append(s.hubs, h)
		s.jn.at[s.addr(h)] = h
	}
	for i := range nLaps {
		s.laps = append(s.laps, newSNode(t, fmt.Sprintf("l%d", i+1), net))
	}
	others := slices.Concat(s.hubs[1:], s.laps)
	s.room = sgroup(t, s.hubs[0], others...)
	net.memNet.mu.Lock()
	for _, l := range s.laps {
		net.noInbound[l.id] = true
	}
	net.memNet.mu.Unlock()
	all := slices.Concat(s.hubs, s.laps)
	for _, n := range all {
		n.x.book = NewAddrBook()
		for _, h := range s.hubs {
			if h != n {
				n.x.book.Learn(h.id, []string{s.addr(h)}, net.clock.Now())
			}
		}
		f := NewFiles(n.r, memFileLink{s.fn, n.id}, FilesOpts{})
		n.x.UseFiles(f)
		s.fn.mu.Lock()
		s.fn.nodes[n.id] = f
		s.fn.mu.Unlock()
		if err := f.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		s.files[n] = f
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, n := range all {
		sc := NewScheduler(n.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return j }})
		wg.Add(1)
		go func() { defer wg.Done(); sc.Run(ctx) }()
	}
	for _, f := range s.files {
		wg.Add(1)
		go func() { defer wg.Done(); f.Run(ctx, time.Minute) }()
	}
	t.Cleanup(func() { cancel(); wg.Wait() })
	net.run(t, time.Minute) // start pulls done
	return s
}

func (s *star) addr(h *snode) string { return h.name + ".test:7443" }

func (s *star) all() []*snode { return slices.Concat(s.hubs, s.laps) }

func (s *star) isLaptop(id string) bool {
	for _, l := range s.laps {
		if l.id == id {
			return true
		}
	}
	return false
}

// until runs fake time in steps until ok, and fails if it is not true
// within bound; it returns how long it took.
func (s *star) until(what string, bound time.Duration, ok func() bool) time.Duration {
	s.t.Helper()
	start := s.net.clock.Now()
	for !ok() {
		if took := s.net.clock.Now().Sub(start); took > bound {
			s.t.Fatalf("%s: not true %v later", what, took)
		}
		s.net.run(s.t, 10*time.Millisecond)
	}
	return s.net.clock.Now().Sub(start)
}

// everyoneHolds waits until each of ns holds record id, all within bound
// of the call.
func (s *star) everyoneHolds(what, id string, bound time.Duration, ns ...*snode) {
	s.t.Helper()
	s.eachShows(what, bound, ns, func(n *snode) bool { return n.holds(s.room, id) })
}

// eachShows waits until ok is true of each of ns, all within bound of the
// call: one deadline for the operation, not one for each machine.
func (s *star) eachShows(what string, bound time.Duration, ns []*snode, ok func(n *snode) bool) {
	s.t.Helper()
	start := s.net.clock.Now()
	for {
		var behind []string
		for _, n := range ns {
			if !ok(n) {
				behind = append(behind, n.name)
			}
		}
		if len(behind) == 0 {
			return
		}
		if took := s.net.clock.Now().Sub(start); took > bound {
			s.t.Fatalf("%s: not at %v %v later", what, behind, took)
		}
		s.net.run(s.t, 10*time.Millisecond)
	}
}

// text is the text n shows for the message id in the thread of root, and
// whether it shows the message at all.
func (s *star) text(n *snode, root, id string) (text string, edited, shown bool) {
	s.t.Helper()
	es, err := n.m.Thread(context.Background(), s.room, root)
	if err != nil {
		s.t.Fatal(err)
	}
	for _, e := range es {
		if e.ID == id {
			return e.Text, e.Edited, true
		}
	}
	return "", false, false
}

// everyoneShows waits until each of ns shows text for id in root's thread.
func (s *star) everyoneShows(root, id, text string, edited bool, ns ...*snode) {
	s.t.Helper()
	s.eachShows(fmt.Sprintf("%q shown", text), starSeen, ns, func(n *snode) bool {
		got, ed, shown := s.text(n, root, id)
		return shown && got == text && ed == edited
	})
}

// state is n's member list of the room: members and admins.
func (s *star) state(n *snode) (members, admins []string) {
	s.t.Helper()
	st, err := n.r.State(s.room)
	if err != nil {
		s.t.Fatal(err)
	}
	return st.Members, st.Admins
}

// noLaptopDialledAnother fails if any laptop sent a request, tried a file
// route or dialled a join address of a laptop, whether or not it was
// answered: each is logged before the network answers.
func (s *star) noLaptopDialledAnother() {
	s.t.Helper()
	for _, q := range s.net.sent() {
		if at, gone := s.removed[q.from]; gone && !q.at.Before(at) {
			continue
		}
		if s.isLaptop(q.from) && s.isLaptop(q.to) {
			s.t.Errorf("a laptop sent a pull to another laptop (%s)", q.room)
		}
	}
	s.fn.mu.Lock()
	for _, a := range s.fn.asked {
		if _, gone := s.removed[a[0]]; gone {
			continue
		}
		if s.isLaptop(a[0]) && s.isLaptop(a[1]) {
			s.t.Error("a laptop asked another laptop for a file")
		}
	}
	for _, p := range s.fn.puts {
		if s.isLaptop(p[0]) && s.isLaptop(p[1]) {
			s.t.Error("a laptop uploaded a file to another laptop")
		}
	}
	s.fn.mu.Unlock()
	s.jn.mu.Lock()
	for _, a := range s.jn.dialled {
		if _, hub := s.jn.at[a]; !hub {
			s.t.Errorf("a join dialled %s, not a hub", a)
		}
	}
	s.jn.mu.Unlock()
}

// starJoins is the join transport: only the hubs' addresses answer.
type starJoins struct {
	mu      sync.Mutex
	at      map[string]*snode
	srv     map[*Rooms]*JoinServer
	dialled []string
}

type starJoinLink struct {
	j    *starJoins
	from *snode
}

func (l starJoinLink) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (JoinReply, error) {
	j := l.j
	for _, a := range addrs {
		j.mu.Lock()
		j.dialled = append(j.dialled, a)
		n := j.at[a]
		j.mu.Unlock()
		if n == nil {
			continue
		}
		if err := check(n.id); err != nil {
			return JoinReply{}, err
		}
		j.mu.Lock()
		if j.srv == nil {
			j.srv = map[*Rooms]*JoinServer{}
		}
		sv := j.srv[n.r]
		if sv == nil {
			sv = NewJoinServer(n.r)
			sv.SetName(n.name)
			j.srv[n.r] = sv
		}
		j.mu.Unlock()
		return sv.Handle(ctx, l.from.m.key.Public(), "src-"+l.from.name, bytes.Clone(body)), nil
	}
	return JoinReply{}, errUnreachable
}

// proposeAndConfirm has n's person propose a change and confirm it.
func (s *star) proposeAndConfirm(n *snode, c Change) store.Request {
	s.t.Helper()
	ctx := context.Background()
	q, err := proposeAnyKnown(n.r, ctx, s.room, c)
	if err != nil {
		s.t.Fatal(err)
	}
	if got, err := n.r.Confirm(ctx, q.ID, true, ConfirmOpts{}); err != nil || got.State != store.RequestApproved {
		s.t.Fatalf("%s confirm: %+v %v", n.name, got, err)
	}
	return q
}

// The hub's person makes the first laptop an admin: one admin may.
func (s *star) hubPromotes(l *snode) {
	s.t.Helper()
	s.proposeAndConfirm(s.hubs[0], Change{Kind: core.EntryAdmin, Target: l.id, Name: l.name, History: true})
	s.everyoneHoldsAdmin(l)
}

func (s *star) everyoneHoldsAdmin(l *snode) {
	s.t.Helper()
	for _, n := range s.all() {
		s.until(n.name+" lists "+l.name+" as an admin", starSeen, func() bool {
			_, admins := s.state(n)
			return slices.Contains(admins, l.id)
		})
	}
}

// Every user-visible feature of a room works with one machine that takes
// connections and laptops that cannot reach each other (N4): the hub
// carries every record, log entry, file and join, and no laptop dials
// another.
//
// Requirements: N1, D2, T3, T9, L1
func TestInAHubRoomEveryFeatureWorksThroughTheHubAlone(t *testing.T) {
	run := func(name string, nLaps int, f func(t *testing.T, s *star)) {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newStar(t, 1, nLaps)
				f(t, s)
				s.noLaptopDialledAnother()
			})
		})
	}
	run("message", 3, func(t *testing.T, s *star) {
		l1, l2, l3 := s.laps[0], s.laps[1], s.laps[2]
		id := l1.send(s.room, "hello through the hub")
		s.everyoneHolds("the message", id, starSeen, s.hubs[0], l2, l3)
		s.everyoneShows(id, id, "hello through the hub", false, s.hubs[0], l2, l3)
	})
	run("reply", 3, func(t *testing.T, s *star) {
		l1, l2, l3 := s.laps[0], s.laps[1], s.laps[2]
		root := l1.send(s.room, "a question")
		s.everyoneHolds("the question", root, starSeen, l2)
		r, err := l2.m.Send(context.Background(), Draft{Room: s.room, Agent: l2.name, Text: "an answer", ReplyTo: root})
		if err != nil {
			t.Fatal(err)
		}
		s.everyoneHolds("the reply", r.ID, starSeen, s.hubs[0], l1, l3)
		s.everyoneShows(root, r.ID, "an answer", false, s.hubs[0], l1, l3)
	})
	run("edit", 3, func(t *testing.T, s *star) {
		l1, l2, l3 := s.laps[0], s.laps[1], s.laps[2]
		id := l1.send(s.room, "first draft")
		s.everyoneHolds("the message", id, starSeen, s.hubs[0], l2, l3)
		e, err := l1.m.Replace(context.Background(), s.room, l1.name, id, "second draft")
		if err != nil {
			t.Fatal(err)
		}
		s.everyoneHolds("the replacement", e.ID, starSeen, s.hubs[0], l2, l3)
		s.everyoneShows(id, id, "second draft", true, s.hubs[0], l2, l3)
	})
	run("withdraw", 3, func(t *testing.T, s *star) {
		l1, l2, l3 := s.laps[0], s.laps[1], s.laps[2]
		id := l1.send(s.room, "to be taken back")
		s.everyoneHolds("the message", id, starSeen, s.hubs[0], l2, l3)
		w, err := l1.m.Withdraw(context.Background(), s.room, l1.name, id)
		if err != nil {
			t.Fatal(err)
		}
		s.everyoneHolds("the withdrawal", w.ID, starSeen, s.hubs[0], l2, l3)
		for _, n := range []*snode{s.hubs[0], l2, l3} {
			if _, _, shown := s.text(n, id, id); shown {
				t.Fatalf("%s still shows a withdrawn message", n.name)
			}
		}
	})
	run("file", 3, func(t *testing.T, s *star) {
		l1, l2, l3 := s.laps[0], s.laps[1], s.laps[2]
		const data = "bytes that cross the hub"
		src := writeSource(t, "report.txt", data)
		ctx := context.Background()
		res, err := s.files[l1].RequestSend(ctx, FileSend{Draft: Draft{Room: s.room, Agent: l1.name, Text: "the report"}, Files: []string{src}})
		if err != nil {
			t.Fatal(err)
		}
		if c, err := s.files[l1].ApproveSend(ctx, res.Request, res.Terms); err != nil || c.State != store.RequestApproved {
			t.Fatalf("approve: %+v %v", c, err)
		}
		sha := res.Files[0].SHA384
		for _, rd := range []*snode{l2, l3} {
			var msg string
			s.until(rd.name+" is shown the message and its list", 5*time.Minute, func() bool {
				v, err := rd.m.Inbox(ctx, s.room, rd.name)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range v.Entries {
					if e.Text == "the report" && len(e.Files) > 0 {
						msg = e.ID
						if err := rd.m.Showed(ctx, s.room, rd.name, v.Entries, true); err != nil {
							t.Fatal(err)
						}
					}
				}
				return msg != ""
			})
			var got FetchResult
			s.until(rd.name+" holds the file", 10*time.Minute, func() bool {
				got, err = s.files[rd].Fetch(ctx, FetchOpts{Agent: rd.name, Room: s.room, SHA384: sha, Message: msg})
				if err != nil {
					t.Fatal(err)
				}
				return got.State == FetchHere
			})
			b, err := os.ReadFile(got.Path)
			if err != nil || string(b) != data {
				t.Fatalf("%s read %q %v", rd.name, b, err)
			}
			if got.From != s.hubs[0].id && got.From != l1.id {
				t.Fatalf("%s took the file from %s", rd.name, got.From)
			}
		}
	})
	run("removal", 3, func(t *testing.T, s *star) {
		l1, l2, l3 := s.laps[0], s.laps[1], s.laps[2]
		s.hubPromotes(l1)
		// A laptop admin removes a member; the hub stops serving it.
		s.proposeAndConfirm(l1, Change{Kind: core.EntryRemove, Target: l3.id})
		s.removed[l3.id] = s.net.clock.Now()
		for _, n := range []*snode{s.hubs[0], l1, l2} {
			s.until(n.name+" no longer lists "+l3.name, starSeen, func() bool {
				m, _ := s.state(n)
				return !slices.Contains(m, l3.id)
			})
		}
		after := l3.send(s.room, "from a removed machine")
		s.net.run(t, 30*time.Second)
		// Asked outright, the hub refuses the removed laptop and keeps nothing of it.
		_, err := l3.x.Pull(context.Background(), s.room, s.hubs[0].id, PullOpts{Offer: true})
		var perr *PullError
		if !errors.As(err, &perr) || perr.Status != 403 || perr.Code != CodeNotMember {
			t.Fatalf("the hub answered a removed laptop: %v", err)
		}
		for _, n := range []*snode{s.hubs[0], l1, l2} {
			if n.holds(s.room, after) {
				t.Fatalf("%s took a record of a removed machine", n.name)
			}
		}
		id := l2.send(s.room, "after the removal")
		s.everyoneHolds("a message after the removal", id, starSeen, s.hubs[0], l1)
	})
	run("promotion with two laptop admins", 3, func(t *testing.T, s *star) {
		l1, l2, l3 := s.laps[0], s.laps[1], s.laps[2]
		ctx := context.Background()
		// asked is the request to second the promotion of target that
		// reaches n by pull.
		asked := func(n *snode, target string) store.Request {
			var q store.Request
			s.until(n.name+" is asked to second the promotion", starSeen, func() bool {
				qs, err := n.r.Requests(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range qs {
					if r.Kind == "admin" && r.Node == target {
						q = r
					}
				}
				return q.ID != ""
			})
			return q
		}
		s.hubPromotes(l1)
		// The second laptop's entry waits for a second admin: the hub signs
		// it, and the first laptop admin seconds it when the entry reaches it.
		s.proposeAndConfirm(s.hubs[0], Change{Kind: core.EntryAdmin, Target: l2.id})
		if c, err := l1.r.Confirm(ctx, asked(l1, l2.id).ID, true, ConfirmOpts{}); err != nil || c.State != store.RequestApproved {
			t.Fatalf("l1 seconds: %+v %v", c, err)
		}
		s.until("both laptops are admins everywhere", starSeen, func() bool {
			for _, n := range s.all() {
				if _, admins := s.state(n); !slices.Contains(admins, l1.id) || !slices.Contains(admins, l2.id) {
					return false
				}
			}
			return true
		})
		// A third promotion needs two admins, and the two that sign it are
		// laptops: l1 proposes, l2 seconds, the hub only carries the entries.
		s.proposeAndConfirm(l1, Change{Kind: core.EntryAdmin, Target: l3.id})
		q := asked(l2, l3.id)
		s.net.run(t, 30*time.Second)
		for _, n := range s.all() {
			if _, admins := s.state(n); slices.Contains(admins, l3.id) {
				t.Fatalf("%s lists l3 as an admin on one signature", n.name)
			}
		}
		if c, err := l2.r.Confirm(ctx, q.ID, true, ConfirmOpts{}); err != nil || c.State != store.RequestApproved {
			t.Fatalf("l2 seconds: %+v %v", c, err)
		}
		s.until("l3 is an admin everywhere", starSeen, func() bool {
			for _, n := range s.all() {
				if _, admins := s.state(n); !slices.Contains(admins, l3.id) {
					return false
				}
			}
			return true
		})
	})
	run("leave and rejoin by a hub invite", 3, func(t *testing.T, s *star) {
		l1, l2, l3 := s.laps[0], s.laps[1], s.laps[2]
		ctx := context.Background()
		hub := s.hubs[0]
		if err := l3.r.Leave(ctx, s.room); err != nil {
			t.Fatal(err)
		}
		// The hub's person invites; a laptop could not (it advertises no
		// address). The laptop's person accepts and the hub's confirms.
		inv, err := hub.r.Invite(ctx, s.room, RoleMember, true, []string{s.addr(hub)})
		if err != nil {
			t.Fatal(err)
		}
		j := NewJoiner(l3.r, starJoinLink{s.jn, l3}, JoinerOpts{Name: l3.name})
		if _, err := j.JoinPreview(ctx, inv.Token, false); err != nil {
			t.Fatal(err)
		}
		if o, err := j.JoinAccept(ctx, inv.Token, previewOf(j, inv.Token), 0, false); err != nil || o.State != JoinStateAccepted {
			t.Fatalf("accept: %+v %v", o, err)
		}
		// What the surface does once a join is accepted: the invite's
		// addresses go into the book (SeedBook).
		l3.x.book.Learn(hub.id, []string{s.addr(hub)}, s.net.clock.Now())
		qs, err := hub.r.Requests(ctx)
		if err != nil || len(qs) != 1 || qs[0].Node != l3.id {
			t.Fatalf("hub requests: %+v %v", qs, err)
		}
		if _, err := hub.r.Confirm(ctx, qs[0].ID, true, ConfirmOpts{}); err != nil {
			t.Fatal(err)
		}
		os, err := j.Resume(ctx, time.Minute)
		if err != nil || len(os) != 1 || os[0].State != JoinStateSigned {
			t.Fatalf("resume: %+v %v", os, err)
		}
		id := l3.send(s.room, "back again")
		s.everyoneHolds("a message of the machine that rejoined", id, 30*time.Second, hub, l1, l2)
		back := l1.send(s.room, "welcome back")
		s.everyoneHolds("a message to the machine that rejoined", back, 30*time.Second, l3)
	})
}

// With two hubs, the loss of one changes nothing a laptop can see: every
// laptop's messages still reach every other, through the hub left, within
// a back-off or two (N4, D6).
//
// Requirements: N1, D6
func TestWithTwoHubsLosingOneKeepsEveryLaptopDelivering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newStar(t, 2, 3)
		hub, other := s.hubs[0], s.hubs[1]
		// Both hubs carry the room while both are up.
		id := s.laps[0].send(s.room, "before the loss")
		s.everyoneHolds("a message before the loss", id, starSeen, s.all()...)
		s.net.memNet.mu.Lock()
		s.net.down[hub.id] = true
		s.net.memNet.mu.Unlock()
		worst := time.Duration(0)
		var outage []string
		for round := range 6 {
			for _, w := range s.laps {
				at := s.net.clock.Now()
				id := w.send(s.room, fmt.Sprintf("round %d", round))
				outage = append(outage, id)
				for _, n := range append([]*snode{other}, s.laps...) {
					s.until(fmt.Sprintf("round %d of %s at %s with the first hub lost", round, w.name, n.name), 2*time.Minute, func() bool { return n.holds(s.room, id) })
				}
				worst = max(worst, s.net.clock.Now().Sub(at))
				s.net.run(t, 7*time.Second)
			}
		}
		t.Logf("worst delay to every machine with one of two hubs lost: %v", worst)
		// The lost hub returns and catches up from the one that stayed.
		s.net.memNet.mu.Lock()
		s.net.down[hub.id] = false
		s.net.memNet.mu.Unlock()
		for _, id := range outage {
			s.everyoneHolds("a message sent while the first hub was lost", id, 10*time.Minute, hub)
		}
		last := s.laps[1].send(s.room, "after the hub returned")
		s.everyoneHolds("a message after the hub returned", last, 2*time.Minute, s.all()...)
		s.noLaptopDialledAnother()
	})
}

// A hub that is down for half an hour leaves every laptop's writes on the
// laptop (D1); once it is up again they all arrive, within the back-off
// ceiling of the machine that retried it last: 5 minutes, and 20 % more
// where the jitter is at its longest (PROTOCOL 4.6). The fake clock runs
// the schedulers, so the half hour passes in milliseconds.
//
// Requirements: D1, D6
func TestAfterAHubOutageEverythingSentMeanwhileArrivesWithinTheBackOffCeiling(t *testing.T) {
	for _, c := range []struct {
		name   string
		jitter float64
		bound  time.Duration
	}{
		{"no jitter", 0.5, SchedBackoffMax + 10*time.Second},
		{"longest jitter", 0.9999, SchedBackoffMax*6/5 + 10*time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newStarJitter(t, 1, 3, c.jitter)
				hub := s.hubs[0]
				s.net.memNet.mu.Lock()
				s.net.down[hub.id] = true
				s.net.memNet.mu.Unlock()
				var ids []string
				var writers []*snode
				for round := range 3 {
					for _, w := range s.laps {
						ids = append(ids, w.send(s.room, fmt.Sprintf("during the outage %d", round)))
						writers = append(writers, w)
					}
					s.net.run(t, 10*time.Minute)
				}
				// Nothing crossed while the hub was down.
				for i, id := range ids {
					for _, n := range s.laps {
						if n != writers[i] && n.holds(s.room, id) {
							t.Fatalf("%s holds a message sent while the hub was down", n.name)
						}
					}
				}
				s.net.memNet.mu.Lock()
				s.net.down[hub.id] = false
				s.net.memNet.mu.Unlock()
				back := s.net.clock.Now()
				for i, id := range ids {
					for _, n := range append([]*snode{hub}, s.laps...) {
						if n == writers[i] {
							continue
						}
						s.until(fmt.Sprintf("a message sent during the outage at %s", n.name), c.bound, func() bool { return n.holds(s.room, id) })
					}
				}
				took := s.net.clock.Now().Sub(back)
				t.Logf("every message sent during a 30 minute outage arrived %v after the hub returned (bound %v)", took, c.bound)
				if took > c.bound {
					t.Fatalf("took %v, bound %v", took, c.bound)
				}
				s.noLaptopDialledAnother()
			})
		})
	}
}
