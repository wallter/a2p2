package node

import (
	"context"
	"encoding/json"
	"github.com/wallter/a2p2/internal/display"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const (
	AlertRequest = "request"
	AlertFork    = "fork"
	AlertMissing = "missing"

	AlertQuestion = "question"

	AlertNetwork = "network"

	AlertRemoved = "removed"

	AlertPermission = "permission"

	AlertStorage = "storage"

	AlertClock = "clock"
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
	if own := r.OwnClockText(); own != "" {
		out = append(out, Alert{Kind: AlertClock, ID: "clock", Text: own})
	}
	return append(out, r.aheadAlerts()...), nil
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
