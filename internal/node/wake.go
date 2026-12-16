package node

// Per-room wake-ups, in memory (step 5b). The store counts every write
// transaction in one global counter (store.Changes), which says that
// something changed but not where. A waiting pull (PROTOCOL 4.4 step
// 9) and the scheduler's re-issue on a local write (DESIGN 4) need to
// hear of a change to one room only, so that a write in one room does not
// wake every waiting pull: each write that can change a room's summary or
// log touches that room here after it has committed.
//
// Local writes use the reading rules of [R7] to avoid waking unrelated
// inboxes. Replacements, withdrawals and changes from peers still wake
// the whole room because they can change earlier entries.

import (
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// roomSet is the key touched when the set of rooms held changes (a room
// pinned, created or left): the scheduler starts or stops its loops.
const roomSet = ""

// everyRoom is the key under which an Inbox of every room waits: it is
// woken by a change of any room.
const everyRoom = "\x00every"

// roomWakes hands out, per room, a channel closed at the next change of
// that room. The zero value is ready to use.
type roomWakes struct {
	mu  sync.Mutex
	ch  map[string]chan struct{}
	seq map[string]uint64 // touches per room
	all uint64            // touches of every room
	// inbox is, per room (or everyRoom), the Inbox calls waiting in it.
	inbox map[string]inboxGroups
	// woke counts the inbox waiters woken (tests).
	woke uint64
}

// Each room groups waits by agent. A thread watch reads the whole thread
// regardless of addressee, so it also registers under the root ID.
type inboxGroups map[string]*inboxSlot

// A waiter belongs to one or two rooms. Each slot tracks its position
// in one group so cancellation takes constant time even for shared labels.
type inboxSlot struct {
	*inboxWaiter
	room, group string
	prev, next  *inboxSlot // neighboring waiters in this group
	also        *inboxSlot // next registration of this waiter
}

// Only the first registration covers ordinary mail in the requested rooms.
func (s *inboxSlot) primary() bool { return s == &s.mail }

// Agent labels cannot contain NUL.
func threadGroup(root string) string { return "\x00" + root }

// inboxWaiter is one Inbox call between its look and the next. Its
// channel is closed by any touch of a room it waits in, except a record
// this machine wrote that cannot show the agent anything (touchWrite).
type inboxWaiter struct {
	mail inboxSlot // ordinary waits need only this registration
	ch   chan struct{}
	// levels is the agent's reading level in each room as the look read
	// it. Until then any relevant message wakes it.
	levels map[string]string
	closed bool
}

// sub is wait, and the number of touches of room so far: a caller that
// remembers it can tell later whether room changed since, though it took
// no channel in between (the scheduler's mark of a write not yet offered).
func (w *roomWakes) sub(room string) (<-chan struct{}, uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waitLocked(room), w.seq[room] + w.all
}

// wait returns a channel closed by the next touch of room. A caller takes
// it before it looks at the room, so a change committed after the look is
// never missed.
func (w *roomWakes) wait(room string) <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waitLocked(room)
}

// waitLocked keeps the channel and the touch count in the same snapshot.
func (w *roomWakes) waitLocked(room string) <-chan struct{} {
	if w.ch == nil {
		w.ch = map[string]chan struct{}{}
	}
	c := w.ch[room]
	if c == nil {
		c = make(chan struct{})
		w.ch[room] = c
	}
	return c
}

// touch wakes everything waiting on any of rooms.
func (w *roomWakes) touch(rooms ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, room := range rooms {
		w.bump(room)
		w.wakeInbox(room, "", nil)
	}
}

// bump counts a touch of room and closes its channel. The caller holds mu.
func (w *roomWakes) bump(room string) {
	if w.seq == nil {
		w.seq = map[string]uint64{}
	}
	w.seq[room]++
	// Alerts subscribe once before their look, even when a room is
	// created during it. No room enumeration or per-room helpers.
	if c := w.ch[everyRoom]; c != nil {
		close(c)
		delete(w.ch, everyRoom)
	}
	if c := w.ch[room]; c != nil {
		close(c)
		delete(w.ch, room)
	}
}

// touchAll wakes everything waiting on any room (a pass of pruning, which
// can change the summary of every room).
func (w *roomWakes) touchAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.all++
	for room, c := range w.ch {
		close(c)
		delete(w.ch, room)
	}
	w.wakeInbox(roomSet, "", nil)
}

// touchWrite wakes thread watches and selects candidate inboxes by local
// addressee before checking reading levels. Even a message addressed only
// to another machine can change a thread watched here.
func (w *roomWakes) touchWrite(room, self string, f core.RecordFields) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.bump(room)
	if f.Kind == core.KindMessage && f.Thread != "" {
		w.wakeInbox(room, threadGroup(f.Thread), nil)
	}
	switch {
	case f.Kind == core.KindMessage && len(f.To) > 0:
		for _, a := range f.To {
			if a.Node == self && a.Agent != f.Agent {
				w.wakeInbox(room, a.Agent, func(x *inboxSlot) bool { return x.primary() && x.levels[room] != store.LevelNone })
			}
		}
	case f.Kind == core.KindHandled:
		w.wakeInbox(room, f.Agent, (*inboxSlot).primary)
	case f.Kind == core.KindMessage:
		everyone := core.MarkedForEveryone(f.Text)
		w.wakeInbox(room, "", func(x *inboxSlot) bool {
			if !x.primary() || x.group == f.Agent {
				return false
			}
			switch x.levels[room] {
			case store.LevelNone:
				return false
			case store.LevelAddressed:
				return everyone
			}
			return true // all, or still reading the level
		})
	default:
		w.wakeInbox(room, "", nil)
	}
}

// touchInbox wakes only the agent whose level or receipt changed.
func (w *roomWakes) touchInbox(room, agent string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wakeInbox(room, agent, nil)
}

// wakeInbox selects one group (empty means all) in room and everyRoom.
// A room-set change reaches all rooms. The caller holds mu. Closing a
// waiter deletes it from every group it belongs to, even during iteration.
func (w *roomWakes) wakeInbox(room, group string, match func(*inboxSlot) bool) {
	wake := func(head *inboxSlot) {
		for slot := head; slot != nil; {
			next := slot.next // close unlinks this slot from all its rooms
			if match == nil || match(slot) {
				w.close(slot.inboxWaiter)
			}
			slot = next
		}
	}
	visit := func(groups inboxGroups) {
		if group != "" {
			wake(groups[group])
			return
		}
		for _, xs := range groups {
			wake(xs)
		}
	}
	if room == roomSet {
		for _, groups := range w.inbox {
			visit(groups)
		}
		return
	}
	visit(w.inbox[room])
	visit(w.inbox[everyRoom])
}

// close wakes x and takes it off every list. The caller holds mu.
func (w *roomWakes) close(x *inboxWaiter) {
	if x.closed {
		return
	}
	w.removeInbox(x)
	w.woke++
	close(x.ch)
}

// removeInbox unregisters a waiter after a wake or cancellation.
// The caller holds mu.
func (w *roomWakes) removeInbox(x *inboxWaiter) {
	x.closed = true
	for slot := &x.mail; slot != nil; slot = slot.also {
		groups := w.inbox[slot.room]
		if slot.prev != nil {
			slot.prev.next = slot.next
		} else if slot.next != nil {
			groups[slot.group] = slot.next
		} else {
			delete(groups, slot.group)
			if len(groups) == 0 {
				delete(w.inbox, slot.room)
			}
		}
		if slot.next != nil {
			slot.next.prev = slot.prev
		}
		slot.prev, slot.next = nil, nil
	}
}

// waitInbox registers an Inbox of agent in room ("": every room) before it
// looks, so that a change committed after the look is never missed; its
// level in each room is not known until setLevels. The caller ends it with
// doneInbox.
func (w *roomWakes) waitInbox(agent, room string, watch *threadWatch) *inboxWaiter {
	if room == "" {
		room = everyRoom
	}
	var x *inboxWaiter
	if watch == nil {
		x = new(inboxWaiter)
	} else {
		// The reply registration lives as long as the inbox wait.
		t := new(struct {
			inboxWaiter
			reply inboxSlot
		})
		x = &t.inboxWaiter
		t.reply = inboxSlot{inboxWaiter: x, room: watch.room, group: threadGroup(watch.thread)}
		x.mail.also = &t.reply
		if room != everyRoom && room != watch.room {
			// Keep level and receipt changes in the watched room visible.
			t.reply.also = &inboxSlot{inboxWaiter: x, room: watch.room, group: agent}
		}
	}
	x.ch = make(chan struct{})
	x.mail.inboxWaiter, x.mail.room, x.mail.group = x, room, agent
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.inbox == nil {
		w.inbox = make(map[string]inboxGroups)
	}
	for slot := &x.mail; slot != nil; slot = slot.also {
		groups := w.inbox[slot.room]
		if groups == nil {
			groups = make(inboxGroups)
			w.inbox[slot.room] = groups
		}
		slot.next = groups[slot.group]
		if slot.next != nil {
			slot.next.prev = slot
		}
		groups[slot.group] = slot
	}
	return x
}

// setLevels gives x the agent's level in each room its look read. A level
// changed since that look has already woken x (touchInbox after SetLevel).
func (w *roomWakes) setLevels(x *inboxWaiter, levels map[string]string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	x.levels = levels
}

// doneInbox takes x off the lists; it is no longer woken.
func (w *roomWakes) doneInbox(x *inboxWaiter) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !x.closed {
		w.removeInbox(x)
	}
}

// inboxWoken is how many inbox waiters were woken so far (tests).
func (w *roomWakes) inboxWoken() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.woke
}
