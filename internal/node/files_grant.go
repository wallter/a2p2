package node

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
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

type fileCheck struct {
	known      bool
	member     bool
	selfMember bool
	mf         *store.MessageFiles
	ref        core.FileRef
	isList     bool

	listed    bool
	textUntil time.Time
	mayRead   bool
	how       string
	size      int64
	held      bool
	mode      string
	listBad   bool
	lapsed    bool
	wanting   bool
	wantUntil time.Time
	want      store.FileWant
	part      store.FilePart
	hasPart   bool
	fits      bool
	selfAuth  bool
}

func (f *Files) check(ctx context.Context, room, msg, sha, peer string) (fileCheck, error) {
	var c fileCheck
	if !core.ValidRoom(room) || !validRecordID(msg) || !core.ValidSHA384(sha) {
		return c, nil
	}
	err := f.within(ctx, room, f.m.now(), func(v *roomView, st members.State, _ int64) (err error) {
		c, err = f.decide(v, st, msg, sha, peer)
		return err
	})
	if errors.Is(err, ErrNoRoom) {
		return fileCheck{}, nil
	}
	return c, err
}

func (f *Files) decide(v *roomView, st members.State, msg, sha, peer string) (fileCheck, error) {
	c := fileCheck{known: true}
	room, self, now := v.room, f.m.ID, v.now
	selfPerm, ok := st.Permissions[self]
	c.selfMember = ok && slices.Contains(st.Members, self)
	var perm members.Permission
	if peer != "" {
		var ok bool
		perm, ok = st.Permissions[peer]
		c.member = ok && slices.Contains(st.Members, peer)
		if !c.member {
			return c, nil
		}
		m0, err := v.get(msg)
		if err != nil || m0 == nil || m0.f.Kind != core.KindMessage {
			return c, err
		}
		if m0.author != peer {
			ok, err := readableBy(v, perm)(m0)
			if err != nil || !ok {
				return c, err
			}
		}
	}
	mf, err := v.rd.MessageFiles(room, msg, self, now)
	if err != nil {
		return c, err
	}
	c.mf = mf
	c.ref, c.isList, c.listed = mf.Listed(sha)
	c.selfAuth = mf.Author == self
	if mf.Winner != nil && !mf.Gone {
		if l, ok, err := v.rd.FileList(room, mf.Winner.ID); err != nil {
			return c, err
		} else if ok && l.State == store.ListInvalid {
			c.listBad = true
		}
		w, err := v.get(mf.Winner.ID)
		if err != nil {
			return c, err
		}
		if c.listed {
			keep := c.selfMember && w != nil && (w.reason == store.ReasonLive || w.reason == store.ReasonMissing) &&
				!store.TextExpired(w.f.Created, now)
			if keep && w.author != self {
				a, err := textAccess(v, selfPerm, w.author, w.f, w.id)
				if err != nil {
					return c, err
				}
				keep = a == store.TextReadable
			}
			c.listed = keep
			if keep {
				c.textUntil = w.f.Created.Add(store.Retention)
			}
		}
		if peer != "" && c.listed {
			c.mayRead = w.author == peer
			if !c.mayRead {
				if c.mayRead, err = readableBy(v, perm)(w); err != nil {
					return c, err
				}
			}
		}
	}
	if c.how, err = v.rd.HeldFor(room, sha, msg); err != nil {
		return c, err
	}
	if c.size, c.held, err = v.rd.Held(room, sha); err != nil {
		return c, err
	}
	if c.mode, err = v.rd.FileMode(room); err != nil {
		return c, err
	}
	if c.want, c.wanting, err = v.rd.FileWant(room, msg, sha); err != nil {
		return c, err
	}
	if c.wanting {
		c.wantUntil = c.want.At.Add(core.WantLife)
		switch {
		case !c.want.Lapsed.IsZero():
			c.wanting, c.lapsed = false, true
		case !now.Before(c.wantUntil):
			c.wanting = false
		}
	}
	if c.part, c.hasPart, err = v.rd.FilePart(room, msg, sha); err != nil {
		return c, err
	}
	ru, mu, err := v.rd.FileUsage(room)
	if err != nil {
		return c, err
	}
	br, bm := f.m.st.FileBudgets()
	c.fits = c.listed && ru+c.ref.Size <= br && mu+c.ref.Size <= bm
	return c, nil
}

func validRecordID(s string) bool { return len(s) == core.IDHexLen && core.IsLowerHex(s) }

func (c fileCheck) servable() bool {
	return c.known && c.member && c.listed && c.mayRead && c.held && (c.how == store.HowSent || c.how == store.HowReceived)
}

func (c fileCheck) heldForMsg() bool { return c.how == store.HowSent || c.how == store.HowReceived }

func (f *Files) ruleOf(msg, sha, peer string, ok func(fileCheck) bool, until func(fileCheck) time.Time) rule {
	return func(v *roomView, st members.State) (bool, time.Time, error) {
		c, err := f.decide(v, st, msg, sha, peer)
		if err != nil || !ok(c) {
			return false, time.Time{}, err
		}
		if until != nil {
			return true, until(c), nil
		}
		return true, c.textUntil, nil
	}
}

func (f *Files) serveRule(msg, sha, peer string) rule {
	return f.ruleOf(msg, sha, peer, fileCheck.servable, nil)
}

func (f *Files) uploadRule(msg, sha, peer, version string) rule {
	return f.ruleOf(msg, sha, peer, func(c fileCheck) bool {
		return c.servable() && c.selfAuth && c.mf.Winner.ID == version
	}, nil)
}

func (f *Files) putRule(msg, sha, peer string) rule {
	return f.ruleOf(msg, sha, peer, putAllowed(peer), func(c fileCheck) time.Time {
		if c.wantUntil.Before(c.textUntil) {
			return c.wantUntil
		}
		return c.textUntil
	})
}

func putAllowed(peer string) func(fileCheck) bool {
	return func(c fileCheck) bool {
		return c.member && c.mf != nil && !c.mf.Gone && c.mf.Author == peer && c.listed && c.wanting &&
			c.want.Author == peer && c.want.Version == c.mf.Winner.ID && !c.heldForMsg()
	}
}

func (f *Files) keepRule(msg, sha string) rule {
	return f.ruleOf(msg, sha, "", func(c fileCheck) bool { return c.listed && !c.heldForMsg() }, nil)
}

func (f *Files) copyRule(msg, sha, agent, version string) rule {
	return func(v *roomView, st members.State) (bool, time.Time, error) {
		c, err := f.decide(v, st, msg, sha, "")
		if err != nil || !c.listed || c.isList || c.mf.Winner.ID != version || c.how == "" || !c.held {
			return false, time.Time{}, err
		}
		if ok, err := shownTo(v.rd, agent, v.room, c); err != nil || !ok {
			return false, time.Time{}, err
		}
		return true, c.textUntil, nil
	}
}
