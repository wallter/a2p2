package node

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

type MemberInfo struct {
	Node  string
	Name  string
	Admin bool
}

type LogChange struct {
	Entry  string
	Kind   string
	Author string
	Target string
	State  string
	Reason string
}

func RecordForkText(n int) string {
	return "Signed records conflict at " + positionsText(n) + " in this room. See a2p2 room list ROOM for record IDs. " +
		"For 24 hours after each machine's latest conflict, a2p2 doctor lists the machine and what to check."
}

type ForkInfo struct {
	Author  string
	Seq     int64
	Entries [2]string
	Open    bool
}

type RoomInfo struct {
	MayBeRemoved bool
	// Quiet marks a room a short status leaves out (quiet_rooms.go).
	Quiet bool
	// AloneSince is the last contact with another computer about the room, if that is long ago.
	AloneSince time.Time

	Note     string
	ID       string
	Label    string
	CreateID string
	Gen      int64
	Members  []MemberInfo
	Admins   []string
	Pending  []LogChange
	NoEffect []LogChange
	Forks    []ForkInfo

	Conflicts     []store.RecordConflict
	MoreConflicts bool
	Limits        []string
	Requests      []store.Request
}

const (
	LimitOneAdmin = "one admin so far: if that machine is lost or stolen, the room cannot be repaired. " +
		"Add a second: a2p2 room admin ROOM MACHINE"
	LimitTwoAdmins = "With two admins, losing one still leaves an admin who can add and remove machines, but the " +
		"lost key cannot be retired and no new admin can be named."
)

func (r *Rooms) Info(ctx context.Context, room string) (RoomInfo, error) {
	info, err := r.roomInfo(room)
	if err != nil {
		return RoomInfo{}, err
	}
	qs, err := r.pending(ctx, room)
	if err != nil {
		return RoomInfo{}, err
	}
	info.Requests = qs
	return info, nil
}

func (r *Rooms) roomInfo(room string) (RoomInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl, err := r.room(room)
	if err != nil {
		return RoomInfo{}, err
	}
	return r.info(rl), nil
}

func requestExpired(q store.Request, now time.Time) bool {
	if !q.Deadline.IsZero() && !now.Before(q.Deadline) {
		return true
	}
	return q.Kind == store.RequestSendFiles && !q.Created.IsZero() && !now.Before(q.Created.Add(core.StagingLife))
}

func (r *Rooms) pending(ctx context.Context, room string) ([]store.Request, error) {
	qs, err := r.m.st.Requests(ctx, room, store.RequestPending)
	if err != nil {
		return nil, err
	}
	now := r.m.now()
	return slices.DeleteFunc(qs, func(q store.Request) bool { return requestExpired(q, now) }), nil
}

func (r *Rooms) List(ctx context.Context) ([]RoomInfo, error) {
	qs, err := r.pending(ctx, "")
	if err != nil {
		return nil, err
	}
	rooms, _, err := r.listWithRequests(qs)
	return rooms, err
}

func (r *Rooms) listWithRequests(qs []store.Request) ([]RoomInfo, []store.Request, error) {
	r.mu.Lock()
	ids := sortedIDs(r.rooms)
	r.mu.Unlock()
	var out []RoomInfo
	for _, id := range ids {
		info, err := r.roomInfo(id)
		if err == ErrNoRoom {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		out = append(out, info)
	}
	if len(qs) == 0 {
		return out, nil, nil
	}
	byRoom := make(map[string]*RoomInfo, len(out))
	for i := range out {
		byRoom[out[i].ID] = &out[i]
	}
	kept := qs[:0]
	for _, q := range qs {
		if room := byRoom[q.Room]; room != nil {
			room.Requests = append(room.Requests, q)
			kept = append(kept, q)
		}
	}
	return out, kept, nil
}

func (r *Rooms) info(rl *roomLog) RoomInfo {
	st := rl.st
	info := RoomInfo{ID: rl.id, Label: r.ShownLabel(rl.id, rl.label), CreateID: rl.createID, Gen: rl.gen, Admins: slices.Clone(st.Admins)}
	for _, n := range st.Members {
		info.Members = append(info.Members, MemberInfo{Node: n, Name: rl.cache[n].Name, Admin: slices.Contains(st.Admins, n)})
	}
	for _, id := range sortedIDs(rl.ents) {
		v, row := rl.ents[id], rl.state[id]
		f := v.Fields()
		if f.Kind == core.EntryCreate {
			continue
		}
		c := LogChange{Entry: id, Kind: string(f.Kind), Author: v.Author(), Target: f.Target, State: row.State, Reason: row.Reason}
		if row.State != store.LogAccepted {
			info.NoEffect = append(info.NoEffect, c)
			continue
		}
		eff := st.Effects[id]
		switch {
		case eff.Applied:
		case eff.Reason == members.ReasonNeedsSecond:
			c.Reason = eff.Reason
			info.Pending = append(info.Pending, c)
		default:
			c.Reason = eff.Reason
			info.NoEffect = append(info.NoEffect, c)
		}
	}
	for _, pair := range rl.mach.Evidence() {
		a := rl.ents[pair[0]]
		if a == nil {
			continue
		}
		info.Forks = append(info.Forks, ForkInfo{Author: a.Author(), Seq: a.Fields().Seq, Entries: pair,
			Open: slices.Contains(st.Admins, a.Author())})
	}
	switch len(st.Admins) {
	case 1:
		info.Limits = []string{LimitOneAdmin}
	case 2:
		info.Limits = []string{LimitTwoAdmins}
	}
	return info
}
