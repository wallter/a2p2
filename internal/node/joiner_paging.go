package node

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

type paging struct {
	after  int64
	gen    int64
	pinned bool

	held    bool
	pending [][]byte
	kept    map[string]bool
	fresh   int

	pages, bytes int
	spent, moved time.Duration
	from         time.Time
	again        int

	silent, next time.Time

	// unsent: the admin's computer has no accept of this join yet. Read without the hold.
	unsent atomic.Bool
}

const joinSilentShare = 10

var joinPollStatuses = []int{wire.JoinStatusOK, wire.JoinStatusAccepted, wire.JoinStatusForbidden, wire.JoinStatusTooManyRequests, wire.JoinStatusServiceUnavailable}

func (pg *paging) tried(now time.Time, answered bool) {
	if answered {
		pg.silent, pg.next = time.Time{}, time.Time{}
		return
	}
	if pg.silent.IsZero() || now.Before(pg.silent) {
		pg.silent = now
	}
	pg.next = now.Add(min(max(now.Sub(pg.silent)/joinSilentShare, JoinRetry), JoinRetryMax))
}

func (pg *paging) due(now time.Time) bool {
	// The scan itself runs every JoinRetry, so a poll due before the next scan is due now; a longer wait than the ceiling is a clock set back.
	wait := pg.next.Sub(now)
	return wait <= JoinRetry || wait > JoinRetryMax
}

func (j *Joiner) pagingOf(invite string) *paging {
	j.mu.Lock()
	defer j.mu.Unlock()
	pg := j.runs[invite]
	if pg == nil {
		pg = &paging{}
		j.runs[invite] = pg
	}
	return pg
}

// waitsUnsent says whether a join that waits here is unknown to its admin.
func (j *Joiner) waitsUnsent(invite string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	pg := j.runs[invite]
	return pg != nil && pg.unsent.Load()
}

func (pg *paging) read(now time.Time) time.Duration {
	if pg.from.IsZero() {
		return pg.spent
	}
	return pg.spent + now.Sub(pg.from)
}

func (pg *paging) stop(now time.Time) {
	pg.spent, pg.from = pg.read(now), time.Time{}
}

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

func (j *Joiner) overLimit(pg *paging) bool {
	size := 0
	for _, w := range pg.pending {
		size += len(w)
	}
	return len(pg.pending) > j.pendingLimit || size > j.pendingBytes
}

func pageProblem(pg *paging, a wire.JoinAnswer) string {
	size := 0
	for _, e := range a.Entries {
		size += len(e) + 1
	}
	switch {
	case len(a.Entries) > wire.MaxJoinEntries, size > maxJoinPageBytes:
		return ReasonJoinBadPage
	case a.More && (len(a.Entries) == 0 || a.Next <= pg.after):
		return ReasonJoinBadPage
	}
	return ""
}

func (j *Joiner) apply(ctx context.Context, jn store.Join, pg *paging, a wire.JoinAnswer, book *addrbook.Book) (string, error) {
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
			pg.gen = jn.PinnedGen
		case held && sameRoom && gen == jn.Gen && heldLabel != jn.Label:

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

			if l := e.Fields().Label; l != jn.Label {
				return "the room's signed create entry labels it " + display.Isolate(display.EscapeDisplay(l)) +
					", not " + display.Isolate(display.EscapeDisplay(jn.Label)) + " as the preview showed", nil
			}
			if why := remoteLabelProblem(jn.Label); why != "" {
				return "the room cannot be held here: " + why, nil
			}
			if err := j.r.m.hookAt("join:pin"); err != nil {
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

	lack, ids, held, holds := j.r.unheld(jn.Room, wires)
	pg.again += held
	if slices.ContainsFunc(ids, func(id string) bool { return !pg.kept[id] }) || held > 0 && pg.again <= holds {
		pg.moved = pg.read(j.r.m.now())
	}
	var err error
	if len(pg.pending) == 0 {
		_, err = j.r.receiveJoin(ctx, jn, pg.gen, book, pg.held, wires...)
		if errors.Is(err, errServerNotMember) {
			pg.keep(lack, ids)
			pg.fresh = 0
			if !a.More || j.overLimit(pg) {
				return ReasonJoinServerNotMember, nil
			}
			err = nil
		}
	} else {
		pg.keep(lack, ids)
		over := j.overLimit(pg)
		if !a.More || over || pg.fresh >= joinTryAgain {
			_, err = j.r.receiveJoin(ctx, jn, pg.gen, book, pg.held, pg.pending...)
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

	if len(heads) > 0 && slices.Contains(st.Members, jn.Admin) && sameSet(heads, acceptedHeads(rl)) {
		rl.pulled = true
	}
	return signedOutcome(jn, st, self), ""
}

// signedOutcome is the outcome of a join that let this machine, self, into the room of st.
func signedOutcome(jn store.Join, st members.State, self string) JoinOutcome {
	o := JoinOutcome{State: wire.JoinStateSigned, Room: jn.Room, Role: RoleMember, History: st.Permissions[self].All}
	if slices.Contains(st.Admins, self) {
		o.Role = RoleAdmin
	}
	if o.Role != jn.Role || o.History != jn.History {
		o.Note = fmt.Sprintf("the room's log gives this machine the role %s and %s, not what the preview showed (%s, %s): "+
			"a change was made since", o.Role, historyText(o.History), jn.Role, historyText(jn.History))
	}
	return o
}

func historyText(h bool) string {
	if h {
		return "earlier history"
	}
	return "no earlier history"
}
