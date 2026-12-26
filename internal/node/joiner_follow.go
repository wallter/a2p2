package node

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func (j *Joiner) Resume(ctx context.Context, wait time.Duration) ([]JoinOutcome, error) {
	return j.resume(ctx, wait, nil)
}

func (j *Joiner) resume(ctx context.Context, wait time.Duration, book *addrbook.Book) ([]JoinOutcome, error) {
	js, err := j.r.m.st.Joins(ctx, store.JoinAccepted)
	if err != nil {
		return nil, err
	}
	j.prune(ctx, js)
	var out []JoinOutcome
	var errs []error
	for _, jn := range js {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		release, ok, _ := j.hold(ctx, jn.Invite, true)
		if !ok {
			continue
		}
		if !j.pagingOf(jn.Invite).due(j.r.m.now()) {
			release()
			continue
		}
		o, err := j.follow(ctx, jn, wait, book)
		release()
		if err != nil {
			errs = append(errs, err)
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if o.State == wire.JoinStateSigned {

			book.LearnJoin(jn)
		}
		out = append(out, o)
	}
	return out, errors.Join(errs...)
}

func (j *Joiner) prune(ctx context.Context, js []store.Join) {
	j.mu.Lock()
	var gone []string
	for h := range j.runs {
		if !slices.ContainsFunc(js, func(jn store.Join) bool { return jn.Invite == h }) {
			gone = append(gone, h)
		}
	}
	j.mu.Unlock()
	for _, h := range gone {
		if release, ok, _ := j.hold(ctx, h, true); ok {
			j.mu.Lock()
			delete(j.runs, h)
			j.mu.Unlock()
			release()
		}
	}
}

func refusedOutcome(room, code string) JoinOutcome {
	switch code {
	case wire.CodeExpired:
		return JoinOutcome{State: wire.JoinStateExpired, Room: room, Reason: code}
	case wire.CodeRemoved:
		return JoinOutcome{State: wire.JoinStateRemoved, Room: room, Reason: code}
	}
	return JoinOutcome{State: wire.JoinStateRefused, Room: room, Reason: code}
}

func (j *Joiner) end(ctx context.Context, jn store.Join, o JoinOutcome) (JoinOutcome, error) {
	st := map[string]string{wire.JoinStateSigned: store.JoinSigned, wire.JoinStateExpired: store.JoinExpired,
		wire.JoinStateRemoved: store.JoinRemoved, wire.JoinStateRefused: store.JoinRefused}[o.State]
	err := j.r.m.st.EndJoin(ctx, jn.Invite, st, o.Reason, j.r.m.now())
	if errors.Is(err, store.ErrNotFound) {
		return JoinOutcome{State: wire.JoinStateRefused, Room: jn.Room, Reason: ReasonJoinLeft}, nil
	}
	if err != nil {
		return JoinOutcome{}, err
	}
	return o, nil
}

func (j *Joiner) follow(ctx context.Context, jn store.Join, wait time.Duration, book *addrbook.Book) (JoinOutcome, error) {
	pg := j.pagingOf(jn.Invite)
	o, err := j.run(ctx, jn, pg, wait, book)
	pg.stop(j.r.m.now())

	if err == nil && o.State != wire.JoinStateAccepted && o.State != wire.JoinStatePreviewed {
		j.mu.Lock()
		delete(j.runs, jn.Invite)
		j.mu.Unlock()
	}
	return o, err
}

func (j *Joiner) run(ctx context.Context, jn store.Join, pg *paging, wait time.Duration, book *addrbook.Book) (JoinOutcome, error) {

	pg.pinned = false
	deadline := j.r.m.now().Add(wait)
	delay := JoinRetry
	check := func(server string) error {
		if server != jn.Admin {
			return ErrWrongKey
		}
		return nil
	}
	ended := func() (bool, error) {
		cur, err := j.r.m.st.GetJoin(ctx, jn.Invite)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
		if err == nil {
			jn.PinnedGen = cur.PinnedGen
		}
		return err != nil || cur.State != store.JoinAccepted, nil
	}
	left := JoinOutcome{State: wire.JoinStateRefused, Room: jn.Room, Reason: ReasonJoinLeft}
	fail := func(reason string) (JoinOutcome, error) {
		o, err := j.end(ctx, jn, JoinOutcome{State: wire.JoinStateRefused, Room: jn.Room, Reason: reason})

		mine := pg.pinned || reason == ReasonGaveMore && jn.PinnedGen != 0
		if err != nil || !mine || o.Reason != reason {
			return o, err
		}

		if err := j.r.leaveAt(ctx, jn.Room, pg.gen); err != nil && !errors.Is(err, ErrNoRoom) {
			return JoinOutcome{}, err
		}
		return o, nil
	}

	gone := func() (JoinOutcome, error) {
		gen, held, err := j.r.m.st.RoomGen(ctx, jn.Room)
		if err != nil || held && gen == pg.gen {
			return left, err
		}
		return j.end(ctx, jn, left)
	}
	for {
		if done, err := ended(); err != nil || done {
			return left, err
		}
		sent := j.r.m.now()
		rp, a, err := j.call(ctx, jn.Addrs, check, wire.JoinRequest{Op: wire.JoinPoll, Invite: jn.Invite, After: pg.after})
		if ctx.Err() == nil {
			pg.tried(j.r.m.now(), err == nil && slices.Contains(joinPollStatuses, rp.Status))
		}
		var pause time.Duration
		answered := false
		switch {
		case errors.Is(err, ErrWrongKey):
			return JoinOutcome{}, err
		case ctx.Err() != nil:
			return JoinOutcome{}, ctx.Err()
		case err != nil:
			pause = delay
		case rp.Status == wire.JoinStatusForbidden:
			return j.end(ctx, jn, refusedOutcome(jn.Room, a.Error))
		case rp.Status == wire.JoinStatusTooManyRequests, rp.Status == wire.JoinStatusServiceUnavailable:
			pause = max(rp.RetryAfter, time.Second)
		case rp.Status == wire.JoinStatusOK && a.State == wire.JoinStatePreviewed:

			p, err := answerPreview(rp, a, jn.Admin)
			if err != nil || !sameTerms(jn, p) {
				return j.end(ctx, jn, JoinOutcome{State: wire.JoinStateRefused, Room: jn.Room, Reason: ErrTermsChanged.Msg})
			}
			pg.unsent.Store(true)
			return JoinOutcome{State: wire.JoinStatePreviewed, Room: jn.Room, Reason: ReasonNotAccepted}, nil
		case rp.Status == wire.JoinStatusAccepted:
			// The admin machine answers and a person is deciding: ask at its pace, as
			// the daemon does, so that the approval is noticed within seconds.
			delay = JoinRetry
			pause = min(max(time.Duration(a.RetryMS)*time.Millisecond, JoinRetry), JoinRetryMax)
			answered = true
			pg.unsent.Store(false)
		case rp.Status == wire.JoinStatusOK && a.State == wire.JoinStateSigned:

			if pg.from.IsZero() {
				pg.from = sent
			}
			if pg.pages == 0 {
				pg.moved = pg.read(j.r.m.now())
			}
			pg.pages++
			pg.bytes += len(rp.Body)
			if pg.pages > maxJoinPages || pg.bytes > maxJoinBytes {
				return fail(ReasonJoinTooLong)
			}
			reason, err := j.apply(ctx, jn, pg, a, book)
			switch {
			case err != nil:
				return JoinOutcome{}, err
			case reason == ReasonJoinLeft:
				return gone()
			case reason != "":
				return fail(reason)
			case a.More:
				if d := pg.read(j.r.m.now()); d > joinPagingMax || d-pg.moved > joinStallMax {
					return fail(ReasonJoinTooLong)
				}
				continue
			}
			if err := j.r.m.hookAt("join:verify"); err != nil {
				return JoinOutcome{}, err
			}
			o, reason := j.verify(jn, pg, a.Heads)
			switch {
			case reason == ReasonJoinLeft:
				return gone()
			case reason != "":
				return fail(reason)
			}
			if reason := joinedAs(jn, o.Role, o.History); reason != "" {
				return fail(reason)
			}
			return j.end(ctx, jn, o)
		default:
			pause = delay
		}
		if j.r.m.now().Add(pause).After(deadline) {

			if done, err := ended(); err != nil || done {
				return left, err
			}
			return JoinOutcome{State: wire.JoinStateAccepted, Room: jn.Room}, nil
		}
		if err := j.o.Sleep(ctx, pause); err != nil {
			return JoinOutcome{}, err
		}
		if pause == delay && !answered {
			delay = min(2*delay, JoinRetryMax)
		}
	}
}
