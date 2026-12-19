package node

import (
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const roomSet = ""

const everyRoom = "\x00every"

type roomWakes struct {
	mu  sync.Mutex
	ch  map[string]chan struct{}
	seq map[string]uint64
	all uint64

	inbox map[string]inboxGroups

	woke uint64
}

type inboxGroups map[string]*inboxSlot

type inboxSlot struct {
	*inboxWaiter
	room, group string
	prev, next  *inboxSlot
	also        *inboxSlot
	extraRoom   bool
}

func (s *inboxSlot) primary() bool { return s == &s.mail || s.extraRoom }

func threadGroup(root string) string { return "\x00" + root }

type inboxWaiter struct {
	mail inboxSlot
	ch   chan struct{}

	levels map[string]string
	closed bool
}

func (w *roomWakes) sub(room string) (<-chan struct{}, uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waitLocked(room), w.seq[room] + w.all
}

func (w *roomWakes) wait(room string) <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waitLocked(room)
}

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

func (w *roomWakes) touch(rooms ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, room := range rooms {
		w.bump(room)
		w.wakeInbox(room, "", nil)
	}
}

func (w *roomWakes) bump(room string) {
	if w.seq == nil {
		w.seq = map[string]uint64{}
	}
	w.seq[room]++

	if c := w.ch[everyRoom]; c != nil {
		close(c)
		delete(w.ch, everyRoom)
	}
	if c := w.ch[room]; c != nil {
		close(c)
		delete(w.ch, room)
	}
}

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
			return true
		})
	default:
		w.wakeInbox(room, "", nil)
	}
}

func (w *roomWakes) touchInbox(room, agent string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wakeInbox(room, agent, nil)
}

func (w *roomWakes) wakeInbox(room, group string, match func(*inboxSlot) bool) {
	wake := func(head *inboxSlot) {
		for slot := head; slot != nil; {
			next := slot.next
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

func (w *roomWakes) close(x *inboxWaiter) {
	if x.closed {
		return
	}
	w.removeInbox(x)
	w.woke++
	close(x.ch)
}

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

func (w *roomWakes) waitInbox(agent, room string, watch *threadWatch, rooms ...string) *inboxWaiter {
	if len(rooms) > 0 {
		room = rooms[0]
	} else if room == "" {
		room = everyRoom
	}
	var x *inboxWaiter
	if watch == nil {
		x = new(inboxWaiter)
		for i := 1; i < len(rooms); i++ {
			x.mail.also = &inboxSlot{inboxWaiter: x, room: rooms[i], extraRoom: true, group: agent, also: x.mail.also}
		}
	} else {

		t := new(struct {
			inboxWaiter
			reply inboxSlot
		})
		x = &t.inboxWaiter
		t.reply = inboxSlot{inboxWaiter: x, room: watch.room, group: threadGroup(watch.thread)}
		x.mail.also = &t.reply
		if room != everyRoom && room != watch.room {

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

func (w *roomWakes) setLevels(x *inboxWaiter, levels map[string]string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	x.levels = levels
}

func (w *roomWakes) doneInbox(x *inboxWaiter) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !x.closed {
		w.removeInbox(x)
	}
}

func (w *roomWakes) inboxWoken() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.woke
}
