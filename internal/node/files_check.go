package node

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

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
	noSpace   *store.NoSpaceError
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
	if c.listed && !c.fits {
		c.noSpace = &store.NoSpaceError{RoomUsed: ru, RoomBudget: br, MachineUsed: mu, MachineBudget: bm, Need: c.ref.Size}
	}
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
