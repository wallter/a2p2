// The other computers as status shows them: addresses, last contact, and what may
// keep messages from passing.

package node

import (
	"context"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/store"
)

const RecentlyAdmittedFor = 10 * time.Minute

type PeerView struct {
	Node  string
	Name  string
	Addrs []string

	Held []addrbook.HeldAddr

	Mismatches []addrbook.Mismatch
	// OtherVersion: its wire version does not fit this machine's, so no messages pass.
	OtherVersion bool

	LastHeard time.Time

	Joined time.Time

	WaitsConfirm bool

	NoAnswer *NoAnswer
}

func (s *Surface) peers(ctx context.Context, rooms []RoomInfo, peersOnly bool) ([]PeerView, error) {

	waiting := map[string]bool{}
	for _, r := range rooms {
		for _, q := range r.Requests {
			switch q.Action {
			case ActionAdmit, ActionAdmitAdmin:
				waiting[q.Node] = true
			}
		}
	}
	byNode := map[string]*PeerView{}
	var order []string
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		heard, err := rd.LastHeard()
		if err != nil {
			return err
		}
		var joined map[string]time.Time
		if !peersOnly {
			now := s.m.now()
			joined, err = rd.ConfirmedJoins(now.Add(-RecentlyAdmittedFor), now, ActionAdmit, ActionAdmitAdmin, ActionRejoin)
			if err != nil {
				return err
			}
			contact, err := rd.RoomContact()
			if err != nil {
				return err
			}
			for i := range rooms {
				rooms[i].AloneSince = s.aloneSince(rooms[i].ID, contact)
			}
		}
		for _, r := range rooms {
			for _, m := range r.Members {
				if m.Node == s.m.ID {
					continue
				}
				p := byNode[m.Node]
				if p == nil {
					p = &PeerView{Node: m.Node, Name: m.Name, LastHeard: heard[m.Node], WaitsConfirm: waiting[m.Node]}
					if p.LastHeard.IsZero() {
						p.Joined = joined[m.Node]
					}
					if s.book != nil {
						p.OtherVersion = s.book.HasOtherVersion(m.Node)
					}
					if !peersOnly && s.book != nil {
						p.Addrs, p.Held = s.book.Addrs(m.Node), s.book.Held(m.Node)
						p.Mismatches = s.book.Mismatches(m.Node, s.m.now(), QuietAfter)
						p.NoAnswer = s.noAnswer(m.Node, m.Name, rooms, p.LastHeard)
					}
					byNode[m.Node] = p
					order = append(order, m.Node)
				}
			}
		}
		return nil
	})
	out := make([]PeerView, 0, len(order))
	for _, n := range order {
		out = append(out, *byNode[n])
	}
	return out, err
}
