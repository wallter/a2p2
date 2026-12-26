// A file is read or served only while the room allows it, and stops when that
// ends. What a person permits agents to do is not here.

package node

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

const maxViewTries = 16

var leaseTick = 25 * time.Millisecond

var errNoView = errors.New("files: no consistent view of the room could be read")

type rule func(v *roomView, st members.State) (ok bool, until time.Time, err error)

func (r *Rooms) within(ctx context.Context, room string, now time.Time, fn func(v *roomView, st members.State, seen int64) error) error {
	for tries := 0; tries < maxViewTries; {
		seen, st, pub, err := r.membership(ctx, room)
		if err != nil {
			return err
		}
		_ = r.m.hookAt("files:view")
		stale := false
		err = r.m.st.View(ctx, func(rd *store.Reader) error {

			if r.m.st.Changes() != seen || r.published(room) != pub {
				stale = true
				return nil
			}
			v := r.m.newView(rd, room, now)
			defer func() {
				if v.expiry.clockOnly {
					r.m.pruneDue.Store(true)
				}
			}()
			if err := v.load(); err != nil {
				return err
			}
			return fn(v, st, seen)
		})
		if !stale {
			return err
		}
		tries++
	}
	return errNoView
}

func (r *Rooms) membership(ctx context.Context, room string) (seen int64, st members.State, pub int64, err error) {
	for {
		seen = r.m.st.Changes()
		var wait <-chan struct{}
		st, pub, wait, err = r.stateAt(room)
		if wait == nil {
			return seen, st, pub, err
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return 0, members.State{}, 0, ctx.Err()
		}
	}
}

func (f *Files) within(ctx context.Context, room string, now time.Time, fn func(v *roomView, st members.State, seen int64) error) error {
	return f.r.within(ctx, room, now, fn)
}

func (f *Files) membership(ctx context.Context, room string) (seen int64, st members.State, pub int64, err error) {
	return f.r.membership(ctx, room)
}

func (f *Files) ask(ctx context.Context, room string, now time.Time, r rule) (ok bool, until time.Time, seen int64, err error) {
	err = f.within(ctx, room, now, func(v *roomView, st members.State, s int64) error {
		seen = s
		ok, until, err = r(v, st)
		return err
	})
	if err != nil {
		ok = false
	}
	return ok, until, seen, err
}

func (f *Files) gate(room string, r rule) func() store.Gate {
	return func() store.Gate {
		_ = f.m.hookAt("files:gate")
		seen, st, pub, serr := f.membership(context.Background(), room)
		return func(rd *store.Reader) (bool, error) {
			if serr != nil {
				return false, nil
			}
			if f.m.st.Changes() != seen || f.r.published(room) != pub {
				return false, store.ErrStale
			}
			_ = f.m.hookAt("files:gate-tx")

			now := f.m.now()
			v := f.m.newView(rd, room, now)
			if err := v.load(); err != nil {
				return false, err
			}
			ok, until, err := r(v, st)
			if err != nil || !ok {
				return false, err
			}
			return until.IsZero() || now.Before(until), nil
		}
	}
}

type lease struct {
	f    *Files
	room string
	r    rule
	ctx  context.Context
	stop context.CancelCauseFunc
	once sync.Once
	done chan struct{}

	t0, r0 time.Time

	mu    sync.Mutex
	seen  int64
	until time.Time
}

var errRevoked = errors.New("files: the transfer was stopped: the file may no longer be moved")

func (f *Files) grant(ctx context.Context, room string, r rule) (*lease, error) {
	now := f.m.now()
	ok, until, seen, err := f.ask(ctx, room, now, r)
	if err != nil {
		return nil, err
	}
	if !ok || !until.IsZero() && !now.Before(until) {
		return nil, errRevoked
	}
	l := &lease{f: f, room: room, r: r, done: make(chan struct{}), t0: now, r0: time.Now(), seen: seen, until: until}
	l.ctx, l.stop = context.WithCancelCause(ctx)
	go l.watch()
	return l, nil
}

func (l *lease) valid() bool { return l.validAt(l.f.m.now()) }

func (l *lease) validAt(now time.Time) bool {
	if l.ctx.Err() != nil {
		return false
	}
	l.mu.Lock()
	seen, until := l.seen, l.until
	l.mu.Unlock()
	if l.f.m.st.Changes() == seen && (until.IsZero() || now.Before(until)) {
		return true
	}
	ok, until, seen, err := l.f.ask(context.WithoutCancel(l.ctx), l.room, now, l.r)
	if err != nil || !ok || !until.IsZero() && !now.Before(until) {
		l.stop(errRevoked)
		return false
	}
	l.mu.Lock()
	l.seen, l.until = seen, until
	l.mu.Unlock()
	return true
}

func (l *lease) watch() {
	t := time.NewTicker(leaseTick)
	defer t.Stop()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-l.done:
			return
		case <-t.C:
			if !l.validAt(l.t0.Add(time.Since(l.r0))) {
				return
			}
		}
	}
}

func (l *lease) end() {
	l.once.Do(func() {
		close(l.done)
		l.stop(context.Canceled)
	})
}

type leasedReader struct {
	r interface{ Read([]byte) (int, error) }
	l *lease
}

func (c *leasedReader) Read(p []byte) (int, error) {
	if !c.l.valid() {
		return 0, errRevoked
	}
	if len(p) > 64<<10 {
		p = p[:64<<10]
	}
	return c.r.Read(p)
}
