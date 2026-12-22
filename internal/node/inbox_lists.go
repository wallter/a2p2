package node

import (
	"context"
	"sync"
	"time"
)

// FileListHold is the longest a waiting read holds back for file lists that
// have not arrived yet. A list normally follows its message within 100 ms, so
// this leaves room for a slow link. The next ask after a failed one is
// core.ListRetrySoon (5 s) away, so a longer hold would mostly delay the mail
// of an author that has gone offline.
const FileListHold = 1500 * time.Millisecond

// maxListHolds bounds the versions remembered as held. Forgetting one costs a
// single repeated hold.
const maxListHolds = 1024

// listHolds remembers when each message version with a pending file list
// stops holding back waiting reads. It is shared by all agents and kept in
// memory only, so a list that never comes delays its message once.
type listHolds struct {
	mu    sync.Mutex
	until map[string]time.Time
}

// limit returns when the last of the versions stops holding back a read. The
// time of a version is fixed the first time it is asked for. More versions
// than it can remember hold nothing back, since they would do so every time.
func (h *listHolds) limit(versions []string, now time.Time) time.Time {
	if len(versions) > maxListHolds {
		return time.Time{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var last time.Time
	for _, ver := range versions {
		until, ok := h.until[ver]
		if !ok {
			until = now.Add(FileListHold)
			h.add(ver, until)
		}
		if until.After(last) {
			last = until
		}
	}
	return last
}

func (h *listHolds) add(ver string, until time.Time) {
	if h.until == nil {
		h.until = map[string]time.Time{}
	}
	if len(h.until) >= maxListHolds {
		oldest := ""
		for v, t := range h.until {
			if oldest == "" || t.Before(h.until[oldest]) {
				oldest = v
			}
		}
		delete(h.until, oldest)
	}
	h.until[ver] = until
}

// listHold is the time one waiting read may spend holding back. Its limit is
// fixed at the first hold, so messages arriving one after another cannot
// extend it.
type listHold struct {
	holds    *listHolds
	deadline time.Time // of the caller
	by       time.Time
}

// wait holds the read back while one of the versions may still get its file
// list, until the wake or the limit. It reports whether the caller must look
// again before it answers.
func (h *listHold) wait(ctx context.Context, versions []string, wake <-chan struct{}) (bool, error) {
	if len(versions) == 0 {
		return false, nil
	}
	now := time.Now()
	if h.by.IsZero() {
		h.by = now.Add(FileListHold)
		if h.deadline.Before(h.by) {
			h.by = h.deadline
		}
	}
	until := h.holds.limit(versions, now)
	if h.by.Before(until) {
		until = h.by
	}
	if !now.Before(until) {
		return false, nil
	}
	waitUntil(ctx, wake, until, nil)
	return true, ctx.Err()
}

// pendingLists returns the versions a look would answer with whose file list
// has not arrived. A marked wait shows at most one message but reports all it
// counted, a thread watch shows only what is new in the thread, and any other
// read shows the page that fits.
func (s *Surface) pendingLists(w *inboxWindow, watch *threadWatch, label string, v InboxView, thread []Entry, page func(InboxView) (InboxView, error)) []string {
	if w != nil && w.filter.mark {
		return w.unlisted
	}
	var out []string
	if watch != nil {
		for _, e := range thread {
			if e.FilesPending && s.newInThread(e, watch, label) {
				out = append(out, e.Version)
			}
		}
		return out
	}
	if len(unlisted(v.Entries)) == 0 {
		return nil
	}
	v, err := page(v)
	if err != nil {
		return nil // the read is refused, which needs no list
	}
	return unlisted(v.Entries)
}

func unlisted(es []Entry) []string {
	var out []string
	for _, e := range es {
		if e.FilesPending {
			out = append(out, e.Version)
		}
	}
	return out
}

// lookAtLevel returns the page an inbox shows at a level that is not set yet.
// It holds back here, before the level changes, so that a page refused for
// its size leaves the level as it was.
func (s *Surface) lookAtLevel(ctx context.Context, label, room string, o InboxOpts, f inboxFilter, limit int, set []RoomLevel, hold *listHold) (InboxView, error) {
	for {
		var wake <-chan struct{}
		done := func() {}
		if o.Wait > 0 {
			x := s.m.wakes.waitInbox(label, room, nil, o.Rooms...)
			wake, done = x.ch, func() { s.m.wakes.doneInbox(x) }
		}
		v, err := s.inbox(ctx, label, room, o.Level, newInboxWindow(f, limit))
		if err == nil {
			v.LevelsSet = set
			v, err = s.pageOf(ctx, o, v, limit, false)
		}
		again := false
		if err == nil && o.Wait > 0 {
			again, err = hold.wait(ctx, unlisted(v.Entries), wake)
		}
		done()
		if err != nil {
			return InboxView{}, err
		}
		if !again {
			return v, nil
		}
	}
}
