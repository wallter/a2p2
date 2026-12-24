package node

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type upItem struct {
	room    string
	w       wire.PullWant
	at      time.Time
	started bool
}

type upQueue struct {
	items []*upItem
}

var errStaleWant = errors.New("files: the want waited longer than its repeat time")

func upKey(peer, room string, w wire.PullWant) [5]string {
	return [5]string{peer, room, w.M, w.V, w.H}
}

func (f *Files) removeQueuedLocked(peer string, q *upQueue, it *upItem, forget bool) bool {
	i := slices.Index(q.items, it)
	if i < 0 {
		return false
	}
	q.items = slices.Delete(q.items, i, i+1)
	f.upPending--
	if forget {
		delete(f.upKnown, upKey(peer, it.room, it.w))
	}
	return true
}

func (f *Files) pruneLocked(peer string, q *upQueue, now time.Time) {
	for _, it := range slices.Clone(q.items) {
		if now.Sub(it.at) >= core.WantRepeat {
			f.removeQueuedLocked(peer, q, it, true)
		}
	}
}

func (f *Files) admitLocked(room, peer string, ws []wire.PullWant) bool {
	if f.base.Err() != nil {
		return false
	}
	now := f.upNow()
	q, had := f.upq[peer]
	if !had {
		q = &upQueue{}
		f.upq[peer] = q
	}
	f.pruneLocked(peer, q, now)
	pruned := false
	for _, w := range ws {
		k := upKey(peer, room, w)
		if it := f.upKnown[k]; it != nil {
			if !it.started {
				it.at = now
			}
			continue
		}
		if f.upPending >= core.UploadQueueAll && !pruned {
			pruned = true
			for p, o := range f.upq {
				f.pruneLocked(p, o, now)
			}
		}
		if len(q.items) >= core.UploadQueuePeer || f.upPending >= core.UploadQueueAll {
			continue
		}
		it := &upItem{room: room, w: w, at: now}
		q.items = append(q.items, it)
		f.upKnown[k] = it
		f.upPending++
	}
	if len(q.items) == 0 {
		if !had {
			delete(f.upq, peer)
		}
		return false
	}
	return !had
}

func (f *Files) answerWants(room, peer string, ws []wire.PullWant) {
	if len(ws) == 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.admitLocked(room, peer, ws) {
		f.backgroundLocked(func() { f.uploadWorker(peer) })
	}
}

func (f *Files) headUpload(peer string) (*upItem, time.Duration, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := f.upq[peer]
	if q == nil {
		return nil, 0, false
	}
	if f.base.Err() != nil {
		for _, it := range slices.Clone(q.items) {
			f.removeQueuedLocked(peer, q, it, true)
		}
	} else {
		f.pruneLocked(peer, q, f.upNow())
	}
	if len(q.items) == 0 {
		delete(f.upq, peer)
		return nil, 0, false
	}
	it := q.items[0]
	return it, core.WantRepeat - f.upNow().Sub(it.at), true
}

func (f *Files) takenUpload(peer string, it *upItem) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := f.upq[peer]
	if q == nil || f.upNow().Sub(it.at) >= core.WantRepeat || !f.removeQueuedLocked(peer, q, it, false) {
		return false
	}
	it.started = true
	return true
}

func (f *Files) forgetUpload(peer string, it *upItem, drop bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if drop {
		if q := f.upq[peer]; q != nil {
			f.removeQueuedLocked(peer, q, it, false)
		}
	}
	if f.upKnown[upKey(peer, it.room, it.w)] == it {
		delete(f.upKnown, upKey(peer, it.room, it.w))
	}
}

func (f *Files) uploadWorker(peer string) {
	for {
		it, left, ok := f.headUpload(peer)
		if !ok {
			return
		}
		freed := f.tr.freed()
		ctx, cancel := context.WithTimeout(f.base, left)
		err := f.upload(ctx, it.room, peer, it.w, func() bool { return f.takenUpload(peer, it) })
		cancel()
		switch {
		case it.started:
			f.forgetUpload(peer, it, false)
		case errors.Is(err, errPeerBusy) || errors.Is(err, errAllBusy):
			select {
			case <-freed:
			case <-time.After(f.busyRetry):
			case <-f.base.Done():
			}
		case errors.Is(err, errStaleWant) || errors.Is(err, context.DeadlineExceeded) && f.base.Err() == nil:
		default:
			f.forgetUpload(peer, it, true)
		}
	}
}
