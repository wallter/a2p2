package store

import (
	"database/sql"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

// plainPositions is what schema 28 kept: a row for each agent and stream. It is
// the judge of the marks, and what a home of version 28 is made from.
type plainPositions map[[4]string]Cursor // by agent, room, author, epoch

type positionsRun struct {
	t      *testing.T
	r      *rand.Rand
	s      *Store
	path   string
	plain  plainPositions
	agents []string
	heads  map[[3]string]string // the last record's id by room, author, epoch
	log    []string
}

var selfNode = nodeOf(testKey("self"))

var positionRooms = []string{testRoom, "r_ffffffffffffffffffffffffffffffff"}

func newPositionsRun(t *testing.T, seed int64) *positionsRun {
	s, path := openTest(t)
	if err := s.AddRoom(t.Context(), positionRooms[1], "other", "", t0); err != nil {
		t.Fatal(err)
	}
	return &positionsRun{t: t, r: rand.New(rand.NewSource(seed)), s: s, path: path, plain: plainPositions{}, heads: map[[3]string]string{}}
}

func (p *positionsRun) note(format string, a ...any) {
	p.log = append(p.log, fmt.Sprintf(format, a...))
}

func (p *positionsRun) fail(format string, a ...any) {
	p.t.Helper()
	p.t.Fatalf("%s\nafter:\n%v", fmt.Sprintf(format, a...), slices.Clip(p.log))
}

func (p *positionsRun) streams(room string) (out []Stream) {
	if err := p.s.View(p.t.Context(), func(rd *Reader) (err error) { out, err = rd.streamRows(room); return err }); err != nil {
		p.t.Fatal(err)
	}
	return out
}

func (p *positionsRun) next(room string) *core.VerifiedRecord {
	key := testKey(fmt.Sprint("author ", p.r.Intn(2)))
	f := core.RecordFields{Room: room, Epoch: headEpoch(p.r.Intn(3))}
	for _, st := range p.streams(room) {
		if st.Author == nodeOf(key) && st.Epoch == f.Epoch {
			f.Seq, f.Prev = st.Contig+1, p.heads[[3]string{room, st.Author, st.Epoch}]
		}
	}
	if p.r.Intn(4) == 0 {
		f.To = []core.Addressee{{Node: selfNode, Agent: "agent" + strconv.Itoa(len(p.agents))}} // not here yet
	}
	return mk(p.t, key, f)
}

func (p *positionsRun) stored(r *core.VerifiedRecord) {
	f := r.Fields()
	p.heads[[3]string{f.Room, r.Author(), f.Epoch}] = r.ID()
}

// plan is what a walk could have moved: some streams, forwards.
func (p *positionsRun) plan(agent, room string) SeenPlan {
	plan := SeenPlan{Reads: []Read{{Key: "k", Version: "v", Msg: "m"}}}
	all := p.r.Intn(2) == 0
	for _, st := range p.streams(room) {
		c := p.plain[[4]string{agent, room, st.Author, st.Epoch}]
		if c.Pos == st.Contig || !all && p.r.Intn(2) == 0 {
			continue
		}
		c.Author, c.Epoch = st.Author, st.Epoch
		c.Pos += 1 + p.r.Int63n(st.Contig-c.Pos)
		if all {
			c.Pos = st.Contig
		}
		plan.Cursors = append(plan.Cursors, c)
	}
	return plan
}

func (p *positionsRun) saw(agent, room string, plan SeenPlan) {
	for _, c := range plan.Cursors {
		p.plain[[4]string{agent, room, c.Author, c.Epoch}] = c
	}
}

func (p *positionsRun) register() {
	agent := "agent" + strconv.Itoa(len(p.agents))
	undecided := map[[2]string]bool{}
	for _, room := range positionRooms {
		for _, st := range p.streams(room) {
			if p.r.Intn(6) == 0 {
				undecided[[2]string{room, st.Author}] = true
			}
		}
	}
	_, _, err := p.s.RegisterWith(p.t.Context(), selfNode, Agent{Label: agent}, t0, false, LevelAll,
		func(*Reader) (map[[2]string]bool, error) { return undecided, nil })
	if err != nil {
		p.t.Fatal(err)
	}
	p.agents = append(p.agents, agent)
	p.note("register %s, undecided %v", agent, undecided)
	for _, room := range positionRooms {
		for _, st := range p.streams(room) {
			if undecided[[2]string{room, st.Author}] {
				continue
			}
			c := Cursor{Author: st.Author, Epoch: st.Epoch, Start: st.Contig, Pos: st.Contig, Early: st.Contig}
			if err := p.s.View(p.t.Context(), func(rd *Reader) error {
				hs, err := rd.RecordsFromN(room, st.Author, st.Epoch, 1, 1000)
				for _, h := range hs {
					if f := h.Record.Fields(); slices.Contains(f.To, core.Addressee{Node: selfNode, Agent: agent}) {
						c.Pos, c.Early = f.Seq-1, f.Seq-1
						break
					}
				}
				return err
			}); err != nil {
				p.t.Fatal(err)
			}
			p.plain[[4]string{agent, room, st.Author, st.Epoch}] = c
		}
	}
}

func (p *positionsRun) step() {
	ctx, room := p.t.Context(), positionRooms[p.r.Intn(2)]
	switch x := p.r.Intn(100); {
	case x < 45:
		r := p.next(room)
		wantOutcome(p.t, put(p.t, p.s, r, t0), OutcomeStored)
		p.stored(r)
		p.note("record %s %s %d in %s", r.Author()[:4], r.Fields().Epoch, r.Fields().Seq, room[:4])
	case x < 55 && len(p.agents) < 6:
		p.register()
	case x < 80 && len(p.agents) > 0:
		agent := p.agents[p.r.Intn(len(p.agents))]
		plan := p.plan(agent, room)
		if err := p.s.Seen(ctx, agent, room, func(*Reader) (SeenPlan, error) { return plan, nil }); err != nil {
			p.t.Fatal(err)
		}
		p.saw(agent, room, plan)
		p.note("%s saw %+v in %s", agent, plan.Cursors, room[:4])
	case x < 88 && len(p.agents) > 0:
		agent, r := p.agents[p.r.Intn(len(p.agents))], p.next(room)
		plan := p.plan(agent, room)
		if _, err := p.s.Write(ctx, t0, func(rd *Reader) (*core.VerifiedRecord, error) { return r, rd.SeenWithWrite(agent, plan) }); err != nil {
			p.t.Fatal(err)
		}
		p.stored(r)
		p.saw(agent, room, plan)
		p.note("%s answered and saw %+v in %s", agent, plan.Cursors, room[:4])
	case x < 95:
		starts := map[[2]string]int64{}
		for _, st := range p.streams(room) {
			if p.r.Intn(2) == 0 {
				starts[[2]string{st.Author, st.Epoch}] = 1 + p.r.Int63n(st.Contig)
			}
		}
		if err := p.s.tx(ctx, func(tx *sql.Tx) error {
			return applyAccess(tx, room, Access{Frontier: func(st Stream) (int64, error) { return starts[[2]string{st.Author, st.Epoch}], nil }})
		}); err != nil {
			p.t.Fatal(err)
		}
		for k, n := range starts {
			for _, a := range p.agents {
				if _, ok := p.plain[[4]string{a, room, k[0], k[1]}]; !ok {
					p.plain[[4]string{a, room, k[0], k[1]}] = Cursor{Author: k[0], Epoch: k[1], Start: n, Pos: n, Early: n}
				}
			}
		}
		p.note("history of %s starts at %v", room[:4], starts)
	case x < 97:
		if _, err := p.s.LeaveRoom(ctx, room, t0); err != nil {
			p.t.Fatal(err)
		}
		if _, err := p.s.db.Exec(`UPDATE rooms SET left_at = 0 WHERE id = ?`, room); err != nil { // joined again
			p.t.Fatal(err)
		}
		maps.DeleteFunc(p.plain, func(k [4]string, _ Cursor) bool { return k[1] == room })
		p.note("left %s", room[:4])
	}
}

func (p *positionsRun) check() {
	p.t.Helper()
	for _, room := range positionRooms {
		streams := p.streams(room)
		for _, agent := range p.agents {
			var want, got []Cursor
			behind := false
			for _, st := range streams {
				c, ok := p.plain[[4]string{agent, room, st.Author, st.Epoch}]
				if ok {
					want = append(want, c)
				}
				behind = behind || c.Pos < st.Contig
			}
			var silent map[string]string
			if err := p.s.View(p.t.Context(), func(rd *Reader) (err error) {
				if got, err = rd.Cursors(agent, room); err != nil {
					return err
				}
				silent, err = rd.SilentRooms(agent, selfNode, positionRooms, func(string) int64 { return -1 })
				return err
			}); err != nil {
				p.t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				p.fail("%s in %s: positions\n%+v, want\n%+v", agent, room[:4], got, want)
			}
			if _, ok := silent[room]; ok && behind {
				p.fail("%s has not read %s to its end, but it is called silent", agent, room[:4])
			}
		}
	}
}

func (p *positionsRun) run(steps int) {
	for range steps {
		p.step()
		p.check()
	}
}

func seeds(t *testing.T, name string, n int) int {
	if s := os.Getenv(name); s != "" {
		var err error
		if n, err = strconv.Atoi(s); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

// The authors of this test are members, so that no room is held open for them.
func (p *positionsRun) admit() {
	for _, room := range positionRooms {
		var ms []RoomMember
		for i := range 2 {
			ms = append(ms, RoomMember{Node: nodeOf(testKey(fmt.Sprint("author ", i))), Member: true, Admitted: true})
		}
		if err := p.s.ReplaceMembers(p.t.Context(), room, ms, t0); err != nil {
			p.t.Fatal(err)
		}
	}
}

// settle reads everything: only starts that the marks do not say leave a row.
func (p *positionsRun) settle() {
	p.t.Helper()
	for _, room := range positionRooms {
		for _, agent := range p.agents {
			plan := SeenPlan{Reads: []Read{{Key: "k", Version: "v", Msg: "m"}}}
			for _, st := range p.streams(room) {
				if c := p.plain[[4]string{agent, room, st.Author, st.Epoch}]; c.Pos < st.Contig {
					c.Author, c.Epoch, c.Pos = st.Author, st.Epoch, st.Contig
					plan.Cursors = append(plan.Cursors, c)
				}
			}
			if err := p.s.Seen(p.t.Context(), agent, room, func(*Reader) (SeenPlan, error) { return plan, nil }); err != nil {
				p.t.Fatal(err)
			}
			p.saw(agent, room, plan)
		}
	}
	p.check()
	var lagging int
	if err := p.s.db.QueryRow(`SELECT count(*) FROM cursors c JOIN streams s USING (room, author, epoch) WHERE c.pos <> s.contig`).Scan(&lagging); err != nil || lagging != 0 {
		p.fail("%d rows of streams read to their end, %v", lagging, err)
	}
}

// to28 makes the home one of version 28 that holds the same positions.
func (p *positionsRun) to28() {
	p.t.Helper()
	if err := p.s.Close(); err != nil {
		p.t.Fatal(err)
	}
	withDB(p.t, p.path, func(db *sql.DB) {
		if _, err := db.Exec(`DROP TABLE clock; DROP TABLE grants; DROP TABLE remote_log; DROP TABLE cursors; ALTER TABLE registrations DROP COLUMN since;
			CREATE TABLE cursors (agent TEXT NOT NULL, room TEXT NOT NULL, author TEXT NOT NULL, epoch TEXT NOT NULL,
			start INTEGER NOT NULL, pos INTEGER NOT NULL, early INTEGER, PRIMARY KEY (agent, room, author, epoch));
			PRAGMA user_version = 28`); err != nil {
			p.t.Fatal(err)
		}
		for k, c := range p.plain {
			if _, err := db.Exec(`INSERT INTO cursors VALUES (?,?,?,?,?,?,nullif(?,?))`, k[0], k[1], k[2], k[3], c.Start, c.Pos, c.Early, c.Start); err != nil {
				p.t.Fatal(err)
			}
		}
	})
}

func (p *positionsRun) open() {
	p.t.Helper()
	var err error
	if p.s, err = OpenTest(p.path); err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { p.s.Close() })
}
