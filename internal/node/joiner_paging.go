package node

// The paging of one join's signed answer: its runs, its bounds, and the
// pages applied and verified.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// paging is the reading of one join's signed log, over its runs.
type paging struct {
	after  int64 // the last page's next
	gen    int64 // the generation the room is held at, once pinned or found
	pinned bool  // this run's pin made it; each run starts without it
	// held: the room was held here before this join, so the admin
	// machine's entries count only if it is a member here or they make it
	// one (receiveJoin); pending are the entries kept until they do.
	held    bool
	pending [][]byte
	kept    map[string]bool // the ids of pending
	fresh   int             // entries kept since pending was last given
	// The bounds of the join over its runs: signed pages and bytes read;
	// the time spent reading in runs that ended (spent), and since from in
	// the current one (zero between runs); the reading time at the last
	// page that moved the join on (moved); and how many entries held here
	// the pages brought (again).
	pages, bytes int
	spent, moved time.Duration
	from         time.Time
	again        int
}

// read is the time spent reading the answer so far, at now.
func (pg *paging) read(now time.Time) time.Duration {
	if pg.from.IsZero() {
		return pg.spent
	}
	return pg.spent + now.Sub(pg.from)
}

// stop ends the current run's clock at now.
func (pg *paging) stop(now time.Time) {
	pg.spent, pg.from = pg.read(now), time.Time{}
}

// keep adds to pending the entries of wires (with ids) it does not hold
// yet, and reports how many it added.
func (pg *paging) keep(wires [][]byte, ids []string) int {
	if pg.kept == nil {
		pg.kept = map[string]bool{}
	}
	n := 0
	for i, w := range wires {
		if !pg.kept[ids[i]] {
			pg.kept[ids[i]] = true
			pg.pending = append(pg.pending, w)
			n++
		}
	}
	pg.fresh += n
	return n
}

// over reports whether pending passes maxJoinPending or maxJoinPendingBytes.
func (pg *paging) over() bool {
	size := 0
	for _, w := range pg.pending {
		size += len(w)
	}
	return len(pg.pending) > maxJoinPending || size > maxJoinPendingBytes
}

// pageProblem says why a signed page breaks the paging rules (PROTOCOL
// 5.2), or "": at most MaxJoinEntries entries and maxJoinPageBytes bytes,
// as a server of any version pages them, and a page that says more
// follows must hold entries and move past the last one.
func pageProblem(pg *paging, a JoinAnswer) string {
	size := 0
	for _, e := range a.Entries {
		size += len(e) + 1
	}
	switch {
	case len(a.Entries) > MaxJoinEntries, size > maxJoinPageBytes:
		return ReasonJoinBadPage
	case a.More && (len(a.Entries) == 0 || a.Next <= pg.after):
		return ReasonJoinBadPage
	}
	return ""
}

// apply takes one signed page. The first time, it finds the generation to
// apply under: the one this join's own pin recorded (a run that pinned and
// was interrupted); or the room held at the generation recorded with the
// preview, with that create entry (a machine restored from a copy, or one
// still holding it); or else it pins the room by the create entry id the
// preview showed, after checking the entry, in one write that checks the
// join is still accepted and the generation still the one recorded, and
// takes the generation from that write. It then gives the entries to
// Receive as one batch under that generation. It returns what failed, or
// "".
func (j *Joiner) apply(ctx context.Context, jn store.Join, pg *paging, a JoinAnswer) (string, error) {
	if !validJoinRoom(a.Room) || a.Room.ID != jn.Room || a.Room.Create != jn.CreateID {
		return "the admin machine's signed answer names another room", nil
	}
	if why := pageProblem(pg, a); why != "" {
		return why, nil
	}
	wires := make([][]byte, len(a.Entries))
	for i, e := range a.Entries {
		wires[i] = e
	}
	if pg.gen == 0 {
		j.r.mu.Lock()
		gen, held, err := j.r.m.st.RoomGen(ctx, jn.Room)
		rl := j.r.rooms[jn.Room]
		sameRoom := rl != nil && rl.createID == jn.CreateID
		heldLabel := ""
		if rl != nil {
			heldLabel = rl.label
		}
		j.r.mu.Unlock()
		if err != nil {
			return "", err
		}
		switch {
		case jn.PinnedGen != 0:
			pg.gen = jn.PinnedGen // receiveJoin refuses it if the room was left since
		case held && sameRoom && gen == jn.Gen && heldLabel != jn.Label:
			// A preview raced by a pin: the room stays, the join goes no
			// further. (A join this machine pinned itself was pinned
			// under the label it approved, checked below.)
			return j.r.labelChanged(jn.Room, heldLabel, jn.Label), nil
		case held && sameRoom && gen == jn.Gen:
			pg.gen, pg.held = gen, true
		case held:
			return ReasonJoinLeft, nil
		default:
			if pg.after != 0 || len(wires) == 0 {
				return ReasonJoinNoCreate, nil
			}
			e, err := core.ParseEntry(wires[0])
			if err != nil || e.ID() != jn.CreateID || e.Fields().Room != jn.Room || e.Fields().Kind != core.EntryCreate {
				return ReasonJoinNoCreate, nil
			}
			// The label pinned is the one the person approved (F12).
			if l := e.Fields().Label; l != jn.Label {
				return "the room's signed create entry labels it " + Isolate(EscapeDisplay(l)) +
					", not " + Isolate(EscapeDisplay(jn.Label)) + " as the preview showed", nil
			}
			if why := remoteLabelProblem(jn.Label); why != "" {
				return "the room cannot be held here: " + why, nil
			}
			if err := hookAt("join:pin"); err != nil {
				return "", err
			}
			gen, err := j.r.pinJoin(ctx, wires[0], jn.Invite, jn.Gen)
			if errors.Is(err, store.ErrStaleGeneration) {
				return ReasonJoinLeft, nil
			}
			if err != nil {
				return "", err
			}
			pg.gen, pg.pinned = gen, true
		}
	}
	// A room held here, or one this machine is a member of already: the
	// answer counts only from a member here, or once it makes the admin
	// machine one (F7, receiveJoin). Entries that do not are kept, without
	// those held here or kept already, within maxJoinPending and
	// maxJoinPendingBytes. Once some are kept, they are given again when
	// joinTryAgain more are, on the last page, and before a limit ends the
	// join; a page that brings nothing new is not given again at all.
	// A page moves the join on if it brings an entry this machine lacks,
	// or entries it holds while those pages brought no more of them than
	// it holds: a log read again from the start after a restart moves on,
	// a page of held entries sent over and over does not for long.
	lack, ids, held, holds := j.r.unheld(jn.Room, wires)
	pg.again += held
	if slices.ContainsFunc(ids, func(id string) bool { return !pg.kept[id] }) || held > 0 && pg.again <= holds {
		pg.moved = pg.read(j.r.m.now())
	}
	var err error
	if len(pg.pending) == 0 {
		_, err = j.r.receiveJoin(ctx, jn.Room, pg.gen, jn.Admin, pg.held, wires...)
		if errors.Is(err, errServerNotMember) {
			pg.keep(lack, ids)
			pg.fresh = 0 // all of it was just tried
			if !a.More || pg.over() {
				return ReasonJoinServerNotMember, nil
			}
			err = nil
		}
	} else {
		pg.keep(lack, ids)
		over := pg.over()
		if !a.More || over || pg.fresh >= joinTryAgain {
			_, err = j.r.receiveJoin(ctx, jn.Room, pg.gen, jn.Admin, pg.held, pg.pending...)
			switch {
			case errors.Is(err, errServerNotMember) && (!a.More || over):
				return ReasonJoinServerNotMember, nil
			case errors.Is(err, errServerNotMember):
				pg.fresh, err = 0, nil
			case err == nil:
				pg.pending, pg.kept, pg.fresh = nil, nil, 0
			}
		}
	}
	if errors.Is(err, ErrStaleGeneration) || errors.Is(err, ErrNoRoom) {
		return ReasonJoinLeft, nil
	}
	if err != nil {
		return "", err
	}
	if len(a.Entries) > 0 {
		pg.after = a.Next
	}
	return "", nil
}

// verify, after the last page. The log is the truth: this machine must
// have accepted every head the admin machine advertised (otherwise an
// entry it accepted was refused or never arrived here) and be a member of
// the pinned room in its own state. The join lifts the not_caught_up
// gate only if those heads are this log's heads. The outcome then
// reports the role and history permission that state gives, with a note
// if they differ from the preview.
func (j *Joiner) verify(jn store.Join, pg *paging, heads []string) (JoinOutcome, string) {
	j.r.mu.Lock()
	defer j.r.mu.Unlock()
	rl := j.r.rooms[jn.Room]
	if rl == nil || rl.gen != pg.gen {
		return JoinOutcome{}, ReasonJoinLeft
	}
	for _, h := range heads {
		if rl.state[h].State != store.LogAccepted {
			return JoinOutcome{}, ReasonJoinMissing
		}
	}
	self := j.r.m.ID
	st := rl.st
	if !slices.Contains(st.Members, self) {
		return JoinOutcome{}, ReasonJoinNotMember
	}
	// The heads of the admin machine's last page are the heads of the log
	// here, every one and nothing else, and it is a member here: the
	// room's log is caught up (maySign). An answer with no heads, from a
	// machine that is not a member, or whose heads are older entries this
	// log has gone past (a list of ancestors that hides newer entries)
	// opens nothing (F7). A log here ahead of the admin machine's waits
	// for a pull.
	if len(heads) > 0 && slices.Contains(st.Members, jn.Admin) && sameSet(heads, acceptedHeads(rl)) {
		rl.pulled = true
	}
	o := JoinOutcome{State: JoinStateSigned, Room: jn.Room, Role: RoleMember, History: st.Permissions[self].All}
	if slices.Contains(st.Admins, self) {
		o.Role = RoleAdmin
	}
	if o.Role != jn.Role || o.History != jn.History {
		o.Note = fmt.Sprintf("the room's log gives this machine the role %s and %s, not what the preview showed (%s, %s): "+
			"a change was made since", o.Role, historyText(o.History), jn.Role, historyText(jn.History))
	}
	return o, ""
}

func historyText(h bool) string {
	if h {
		return "earlier history"
	}
	return "no earlier history"
}
