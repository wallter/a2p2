package node

import (
	"context"
	"encoding/json"
	"github.com/wallter/a2p2/internal/display"
	"slices"
	"strconv"
	"strings"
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
		"For 24 hours after each machine's latest conflict, a2p2 alerts lists the machine and what to check."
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
	LimitOneAdmin = "While a room has had only one admin, that key is the room: a thief holding it can show a " +
		"different history to a machine that never received the real one, and a fork it signs cannot be settled."
	LimitTwoAdmins = "With two admins, losing one still leaves an admin who can add and remove machines, but the " +
		"lost key cannot be retired and no new admin can be named."
)

const (
	AlertRequest = "request"
	AlertFork    = "fork"
	AlertMissing = "missing"

	AlertQuestion = "question"

	AlertNetwork = "network"

	AlertRemoved = "removed"

	AlertPermission = "permission"
)

const MissingAlertAfter = 24 * time.Hour

const maxMissingAlerts = 100

type Alert struct {
	Kind  string
	ID    string
	Room  string
	Text  string
	Since time.Time

	Node string
}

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

type roomReport struct {
	rooms []RoomInfo
	forks map[string][]store.ForkAuthor
}

func (r *Rooms) report(ctx context.Context) (roomReport, error) {
	rooms, err := r.List(ctx)
	if err != nil {
		return roomReport{}, err
	}
	return r.reportForRooms(ctx, rooms)
}

func (r *Rooms) reportForRooms(ctx context.Context, rooms []RoomInfo) (roomReport, error) {
	ids := make([]string, len(rooms))
	for i := range rooms {
		ids[i] = rooms[i].ID
	}
	forks, err := r.m.st.ForkAuthors(ctx, ids)
	return roomReport{rooms: rooms, forks: forks}, err
}

func (report roomReport) forkIDs(r *Rooms) idForms {
	var keys []string
	for _, authors := range report.forks {
		for _, a := range authors {
			keys = append(keys, a.Author)
		}
	}
	for _, room := range report.rooms {
		for _, f := range room.Forks {
			keys = append(keys, f.Author)
		}
	}
	if len(keys) == 0 {
		return idForms{}
	}
	return report.machineIDs(r, keys)
}

func (report roomReport) machineIDs(r *Rooms, keys []string) idForms {
	for _, room := range report.rooms {
		for _, m := range room.Members {
			keys = append(keys, m.Node)
		}
	}
	ids, _ := r.displayIDs(nil, keys)
	return ids
}

func (r *Rooms) Alerts(ctx context.Context) ([]Alert, error) {
	report, err := r.report(ctx)
	if err != nil {
		return nil, err
	}
	return r.alertsForRooms(ctx, report)
}

func (r *Rooms) alertsForRooms(ctx context.Context, report roomReport) ([]Alert, error) {
	ids := report.forkIDs(r)
	var out []Alert
	labels := map[string]string{}
	for _, info := range report.rooms {
		labels[info.ID] = info.Label
		for _, q := range info.Requests {
			out = append(out, Alert{Kind: AlertRequest, ID: q.ID, Room: info.ID, Since: q.Created,
				Text: requestText(q, info.Label, info.Members)})
		}
		for _, f := range info.Forks {
			if f.Open {
				out = append(out, Alert{Kind: AlertFork, ID: f.Entries[1], Room: info.ID,
					Text: "machine " + ids.node(f.Author) + " signed two different log entries at position " +
						strconv.FormatInt(f.Seq, 10) + "; another admin's removal of it settles which stands"})
			}
		}
	}
	out = append(out, report.recordForkAlerts(r.m.now(), ids)...)
	ms, err := r.missing(ctx, labels)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		out = append(out, Alert{Kind: AlertMissing, ID: m.ID, Room: m.Room, Since: m.Created,
			Text: "the text of record " + m.ID + " has not arrived here in the day since it was written; " +
				"no machine this one reached could hand it over"})
	}
	return out, nil
}

const RecordForkAlertFor = 24 * time.Hour

func (report roomReport) recordForkAlerts(now time.Time, ids idForms) []Alert {
	var out []Alert
	for _, info := range report.rooms {
		for _, fa := range report.forks[info.ID] {
			if now.Sub(fa.Newest) >= RecordForkAlertFor {
				continue
			}
			name := display.EscapeDisplay(recordedName(info.Members, fa.Author))
			who := "(" + ids.node(fa.Author) + ")"
			if name != "" {
				who = display.Isolate(name) + " " + who
			}
			out = append(out, Alert{Kind: AlertFork, ID: "rf-" + info.ID + "-" + fa.Author, Room: info.ID, Since: fa.Newest,
				Text: "Machine " + who + " signed conflicting messages at " + positionsText(fa.Positions) + " in room " +
					display.Isolate(display.EscapeDisplay(info.Label)) + " (" + info.ID + "). Ask its person whether they restored it from a backup or " +
					"copied its a2p2 folder to another computer. If neither, its key may be stolen: remove it from the room."})
		}
	}
	return out
}

func positionsText(n int) string {
	if n == 1 {
		return "1 position"
	}
	return strconv.Itoa(n) + " positions"
}

func (r *Rooms) missing(ctx context.Context, rooms map[string]string) ([]store.MissingRecord, error) {
	now := r.m.now()
	var out []store.MissingRecord
	var after store.MissingRecord
	for len(out) < maxMissingAlerts {
		page, err := r.m.st.MissingBetween(ctx, now.Add(-store.Retention), now.Add(-MissingAlertAfter), after, maxMissingAlerts)
		if err != nil {
			return nil, err
		}
		for _, m := range page {
			if _, ok := rooms[m.Room]; !ok {
				continue
			}
			ok, err := r.wantedText(ctx, m)
			if err != nil {
				return nil, err
			}
			if ok && len(out) < maxMissingAlerts {
				out = append(out, m)
			}
		}
		if len(page) < maxMissingAlerts {
			break
		}
		after = page[len(page)-1]
	}
	return out, nil
}

func (r *Rooms) wantedText(ctx context.Context, m store.MissingRecord) (bool, error) {
	r.mu.Lock()
	rl, err := r.room(m.Room)
	if err != nil {
		r.mu.Unlock()
		return false, nil
	}
	perm, member := rl.st.Permissions[r.m.ID]
	from := readFrom(perm, rl.lookup(nil))
	r.mu.Unlock()
	if !member {
		return false, nil
	}
	wanted := false
	err = r.m.view(ctx, m.Room, func(v *roomView) error {
		h, err := v.get(m.ID)
		if err != nil || h == nil {
			return err
		}
		if h.author == r.m.ID {
			wanted = true
			return nil
		}
		acc, err := textAccess(v, perm, h.author, h.f, h.id)
		if err != nil || acc != store.TextReadable {
			return err
		}
		for _, id := range from[h.author] {
			head, err := v.get(id)
			if err != nil {
				return err
			}
			if head == nil || head.author != h.author || head.id == h.id || v.descends(head, h) {
				return nil
			}
		}
		wanted = true
		return nil
	})
	return wanted, err
}

func requestText(q store.Request, label string, members []MemberInfo) string {
	if q.Kind == store.RequestNetwork {
		return "networking " + q.Action + ": " + NetworkText(networkOf(q))
	}
	if q.Kind == store.RequestSendFiles {
		return fileSendText(q, label)
	}
	m := "machine " + Fingerprint(q.Node) + machineNames(q, members)
	room := "room " + display.Isolate(display.EscapeDisplay(label)) + " (" + q.Room + ")"
	hist := map[bool]string{true: "with earlier history", false: "without earlier history"}[q.History]
	var s string
	switch q.Action {
	case ActionAdmit:
		s = "add " + m + " to " + room + " as a member, " + hist
	case ActionAdmitAdmin:
		s = "add " + m + " to " + room + " as an admin, " + hist
	case ActionPromote:
		s = "make " + m + ", a member of " + room + ", an admin"
	case ActionRemove:
		s = "remove " + m + " from " + room
	case ActionRejoin:
		s = "let " + m + ", already a member of " + room + " as " + an(q.Role) + ", " + hist +
			", fetch the room's log again; approving changes nothing"
	default:
		s = q.Action + " " + m + " in " + room
	}
	if q.Seconds != "" {
		s += ", seconding another admin's entry"
	}
	return s
}

func fileSendText(q store.Request, label string) string {
	iso := func(s string) string { return display.Isolate(display.EscapeDisplay(s)) }
	room := " to room " + iso(label) + " (" + q.Room + ")"
	var d store.SendDraft
	if err := json.Unmarshal([]byte(q.Draft), &d); err != nil {
		return "send a message with files" + room
	}
	names := make([]string, len(d.Files))
	for i, f := range d.Files {
		names[i] = iso(f.Name)
	}
	return "send a message by agent " + iso(d.Agent) + room + " with files " + strings.Join(names, ", ")
}

const (
	NameFromMachine = "machine"

	NameFromAdmin = "admin"

	NameFromHere = "here"
)

func nameFrom(q store.Request) string {
	switch {
	case q.Name == "" || q.Kind == store.RequestNetwork || q.Kind == store.RequestSendFiles:
		return ""
	case q.Seconds != "":
		return NameFromAdmin
	case !q.Deadline.IsZero():
		return NameFromMachine
	}
	return NameFromHere
}

func (r *Rooms) memberNames(room string) []MemberInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.memberNamesLocked(room)
}

func (r *Rooms) memberNamesLocked(room string) []MemberInfo {
	if room == "" {
		return nil
	}
	rl, err := r.room(room)
	if err != nil {
		return nil
	}
	out := make([]MemberInfo, 0, len(rl.st.Members))
	for _, n := range rl.st.Members {
		out = append(out, MemberInfo{Node: n, Name: rl.cache[n].Name, Admin: slices.Contains(rl.st.Admins, n)})
	}
	return out
}

func recordedName(members []MemberInfo, node string) string {
	for _, mi := range members {
		if mi.Node == node {
			return mi.Name
		}
	}
	return ""
}

const maxSameName = 3

func machineNames(q store.Request, members []MemberInfo) string {
	recRaw := recordedName(members, q.Node)
	name, rec := display.EscapeDisplay(q.Name), display.EscapeDisplay(recRaw)
	if name != "" {
		name = display.Isolate(name)
	}
	if rec != "" {
		rec = display.Isolate(rec)
	}
	var parts []string
	switch {
	case q.Seconds == "" && name != "":
		parts = append(parts, name)
	case q.Seconds == "":
	case name == "" && rec != "":
		parts = append(parts, "recorded in the room as \""+rec+"\"")
	case name == "":
	case rec == "" || rec == name:
		parts = append(parts, "named \""+name+"\" by the admin who signed the first entry")
	default:
		parts = append(parts, "recorded in the room as \""+rec+"\"", "named \""+name+"\" by the admin who signed the first entry")
	}
	shown := func(n string) bool {
		return n != "" && (q.Name != "" && strings.EqualFold(n, q.Name) || q.Seconds != "" && recRaw != "" && strings.EqualFold(n, recRaw))
	}
	var same []string
	count := 0
	for _, mi := range members {
		if mi.Node != q.Node && shown(mi.Name) {
			if count++; len(same) < maxSameName {
				same = append(same, Fingerprint(mi.Node))
			}
		}
	}
	switch {
	case count == 1:
		parts = append(parts, "machine "+same[0]+" in the room has this name too")
	case count > 1:
		s := "machines " + strings.Join(same, ", ")
		if count > len(same) {
			s += " and " + strconv.Itoa(count-len(same)) + " more"
		}
		parts = append(parts, s+" in the room have this name too")
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

func an(role string) string {
	if role == "admin" {
		return "an admin"
	}
	return "a " + role
}

func Fingerprint(node string) string {
	var b strings.Builder
	for i := 0; i < len(node); i += 4 {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(node[i:min(i+4, len(node))])
	}
	return b.String()
}

func short(node string) string { return core.ShortNode(node) }
