// Computers that do not answer, and rooms without contact for long. Messages that
// got no reply are in unanswered.go.

package node

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// AloneAfter is how long no other computer may have been in contact about a
// room before this one says so. An idle room is pulled every minute and one
// that fails at least every SchedBackoffMax, so it is no pause between rounds.
const AloneAfter = 2 * SchedBackoffMax

// NoAnswer says that a computer answers at none of the addresses this one dials.
type NoAnswer struct {
	Addrs []string `json:"addrs"`
	// Since is empty when a check found it and no round before failed.
	Since string `json:"since,omitempty"`
	Text  string `json:"text"`
}

func timeShown(t time.Time) string { return t.Local().Format("Jan 02 15:04") }

// noAnswer is nil while the computer may answer, or has been in contact since
// by dialling this one. The rooms are where to look for one it can invite to.
func (s *Surface) noAnswer(node, name string, rooms []RoomInfo, heard time.Time) *NoAnswer {
	if s.book == nil || s.net.State == NetworkOff {
		return nil
	}
	addrs, since := s.book.Silent(node)
	if len(addrs) == 0 || heard.After(since) {
		return nil
	}
	return s.noAnswerAt(node, name, rooms, addrs, since)
}

func (s *Surface) noAnswerAt(node, name string, rooms []RoomInfo, addrs []string, since time.Time) *NoAnswer {
	if name == "" {
		name = Fingerprint(node)
	}
	n := &NoAnswer{Addrs: addrs, Text: display.EscapeDisplay(name) + " does not answer at " + display.EscapeDisplay(strings.Join(addrs, ", "))}
	if !since.IsZero() {
		n.Since = since.UTC().Format(time.RFC3339)
		n.Text += " since " + timeShown(since)
	}
	n.Text += ". Is it on, and are both computers online? If its address changed, "
	i := slices.IndexFunc(rooms, func(r RoomInfo) bool { return r.ID != s.local && slices.Contains(r.Admins, node) })
	if i < 0 {
		n.Text += "it tells the new one when it next reaches this computer or another member."
		return n
	}
	room := rooms[i].Label
	if !core.ValidLabel(room) || reservedLocal(room) {
		room = rooms[i].ID // what a shell and the other computer take as it is
	}
	n.Text += "run a2p2 invite " + room + " there and a2p2 join here."
	return n
}

// aloneSince is when another computer was last in contact about the room, if
// that is long ago, and zero else.
func (s *Surface) aloneSince(room string, contact map[string]time.Time) time.Time {
	at, ok := contact[room]
	now := s.m.now()
	// Just started, this one has not had the time to ask yet.
	if !ok || room == s.local || now.Sub(at) < AloneAfter || now.Sub(s.opened) < AloneAfter {
		return time.Time{}
	}
	return at
}

func AloneText(since time.Time) string {
	return "No other computer has taken messages of this room since " + timeShown(since) + "."
}

// cutNote says that a message may reach nobody else for now: the computers it
// is for do not answer, or none has been in contact about the room.
func (s *Surface) cutNote(ctx context.Context, sent Sent) string {
	if sent.Room == s.local {
		return ""
	}
	info, err := s.r.Info(ctx, sent.Room)
	if err != nil {
		return ""
	}
	rooms := []RoomInfo{info}
	s.named(rooms)
	goesTo := slices.DeleteFunc(rooms[0].Members, func(m MemberInfo) bool {
		return m.Node == s.m.ID || len(sent.To) > 0 && !slices.ContainsFunc(sent.To, func(a core.Addressee) bool { return a.Node == m.Node })
	})
	var silent []string
	var contact map[string]time.Time
	if err := s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, m := range goesTo {
			if s.noAnswer(m.Node, m.Name, rooms, time.Time{}) == nil {
				continue // the usual case costs no query
			}
			heard, err := rd.LastHeard(m.Node)
			if err != nil {
				return err
			}
			if n := s.noAnswer(m.Node, m.Name, rooms, heard[m.Node]); n != nil {
				silent = append(silent, n.Text)
			}
		}
		var err error
		contact, err = rd.RoomContact(sent.Room)
		return err
	}); err != nil || len(goesTo) == 0 {
		return ""
	}
	since := s.aloneSince(sent.Room, contact)
	switch {
	case len(silent) > 0 && (len(sent.To) > 0 || len(silent) == len(goesTo)):
		return strings.Join(silent[:min(len(silent), maxNoted)], " ")
	case !since.IsZero() && (len(sent.To) == 0 || s.m.now().Sub(since) <= QuietAfter): // later, awayNote says it
		return AloneText(since)
	}
	return ""
}
