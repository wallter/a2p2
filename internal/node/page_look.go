// What the person has unread, as the page, status, doctor and Remote Control
// show it: package node keeps what each room gave, so that a look walks only the
// rooms that changed.

package node

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

type PageInboxView struct {
	Mentions           map[string]int
	Entries, Questions []Entry
	Counts             map[string]int
	Waiting            int
}

// pagePartLife is how long the part of a room may be reused when nothing says
// that it changed. All that is known to change it ends it at once: a write
// (store.MailVersion), a change held in memory (roomWakes) and the end of a text
// (inboxExpiry). The life bounds how long a cause that somebody forgets hides mail.
const pagePartLife = time.Minute

// pageSelections is of how many rooms, those selected last, the entries are kept.
const pageSelections = 4

// pageParts is what the rooms gave the last looks at the person's unread mail.
// The zero value is ready.
type pageParts struct {
	mu       sync.Mutex // held during a walk, so that two looks at once cost one
	of       map[string]*pagePart
	selected []string // the rooms whose parts have their entries, the oldest first
}

// pagePart is what one room gives a look. Its entries are not yet labelled:
// short-id marks follow the membership held in memory, so they are worked out on
// a copy at every use.
type pagePart struct {
	version int64 // read before the room was
	built   time.Time
	view    InboxView
	pageWindow
	nodes map[string]bool
}

func (p *pagePart) current(version int64, now time.Time) bool {
	age := now.Sub(p.built)
	return p.version == version && age >= 0 && age < pagePartLife && p.view.expiry.stable(now)
}

// pageVersion only grows, and does with every change of what a look may show of the room.
func (s *Surface) pageVersion(room string) int64 {
	_, inMemory := s.m.wakes.sub(room)
	return s.m.st.MailVersion(HumanLabel, room) + int64(inMemory)
}

// selectRoom keeps the entries of the room too from now on.
func (p *pageParts) selectRoom(room string) {
	if slices.Contains(p.selected, room) {
		return
	}
	delete(p.of, room)
	if len(p.selected) == pageSelections {
		delete(p.of, p.selected[0])
		p.selected = p.selected[1:]
	}
	p.selected = append(p.selected, room)
}

// refresh walks the rooms whose parts no longer hold.
func (s *Surface) refresh(ctx context.Context, p *pageParts, rs []store.LogRoom) error {
	now := s.m.now()
	parts := make(map[string]*pagePart, len(rs))
	var changed []store.LogRoom
	for _, r := range rs {
		version := s.pageVersion(r.ID)
		if old := p.of[r.ID]; old != nil && old.current(version, now) {
			parts[r.ID] = old
			continue
		}
		part := &pagePart{version: version, built: now, nodes: map[string]bool{},
			pageWindow: pageWindow{self: s.m.ID, forPerson: s.forPerson, counts: map[string]int{}}}
		if slices.Contains(p.selected, r.ID) {
			part.room = r.ID
		}
		parts[r.ID], changed = part, append(changed, r)
	}
	if len(changed) > 0 {
		err := s.eachRoom(ctx, HumanLabel, changed, map[string]string{}, func(room string) *inboxWindow {
			w := newInboxWindow(inboxFilter{}, MaxInboxLimit)
			w.page, w.nodes = &parts[room].pageWindow, parts[room].nodes
			return w
		}, func(room string, v InboxView) {
			sortEntries(v.Entries)
			parts[room].view = v
		})
		if err != nil {
			return err
		}
	}
	p.of = parts
	return nil
}

// LookAtPage is what the person has unread: the entries of the selected room,
// the questions of every room, and a count per room.
func (s *Surface) LookAtPage(ctx context.Context, room string) (PageInboxView, error) {
	return s.lookAtPage(ctx, &s.page, room)
}

func (s *Surface) lookAtPage(ctx context.Context, p *pageParts, room string) (PageInboxView, error) {
	if room == "" {
		room = s.local
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.selectRoom(room)
	rs, err := s.readRooms(ctx, "")
	if err != nil {
		return PageInboxView{}, err
	}
	if err := s.refresh(ctx, p, rs); err != nil {
		return PageInboxView{}, err
	}
	out := PageInboxView{Counts: map[string]int{}}
	nodes := map[string]bool{}
	for _, r := range rs {
		part := p.of[r.ID]
		if r.ID == room {
			out.Entries = slices.Clone(part.view.Entries)
		}
		out.Questions = append(out.Questions, part.questions...)
		out.Waiting += len(part.view.Waiting)
		maps.Copy(out.Counts, part.counts)
		maps.Copy(nodes, part.nodes)
		if len(part.mentions) > 0 && out.Mentions == nil {
			out.Mentions = map[string]int{}
		}
		maps.Copy(out.Mentions, part.mentions)
	}
	if len(out.Entries) == 0 && len(out.Questions) == 0 {
		return out, nil
	}
	sortEntries(out.Questions)
	return out, s.labelEntriesWith(ctx, s.shownLabels(rs), slices.Collect(maps.Keys(nodes)), out.Entries, out.Questions)
}
