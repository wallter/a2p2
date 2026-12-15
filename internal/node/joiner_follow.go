package node

// Resume and follow: the joins without an outcome yet, polled until the
// admin machine answers or gives up.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Resume follows every recorded join that has no outcome yet, for up to
// wait each (a restart calls it), and returns how each stands.
func (j *Joiner) Resume(ctx context.Context, wait time.Duration) ([]JoinOutcome, error) {
	return j.resume(ctx, wait, nil)
}

func (j *Joiner) resume(ctx context.Context, wait time.Duration, book *AddrBook) ([]JoinOutcome, error) {
	js, err := j.r.m.st.Joins(ctx, store.JoinAccepted)
	if err != nil {
		return nil, err
	}
	j.prune(ctx, js)
	var out []JoinOutcome
	for _, jn := range js {
		release, ok, _ := j.hold(ctx, jn.Invite, true)
		if !ok {
			continue // an accept is following it now
		}
		o, err := j.follow(ctx, jn, wait, book)
		release()
		if err != nil {
			return out, err
		}
		if o.State == JoinStateSigned {
			// The scheduler may have dropped the admin before admission.
			book.learnJoin(jn)
		}
		out = append(out, o)
	}
	return out, nil
}

// prune drops the paging of joins that ended without follow seeing it
// (the room was left), keeping those of js and those a caller follows.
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
	case CodeExpired:
		return JoinOutcome{State: JoinStateExpired, Room: room, Reason: code}
	case CodeRemoved:
		return JoinOutcome{State: JoinStateRemoved, Room: room, Reason: code}
	}
	return JoinOutcome{State: JoinStateRefused, Room: room, Reason: code}
}

// end records outcome o of jn. A join ended meanwhile (the room was left
// here) reports that instead.
func (j *Joiner) end(ctx context.Context, jn store.Join, o JoinOutcome) (JoinOutcome, error) {
	st := map[string]string{JoinStateSigned: store.JoinSigned, JoinStateExpired: store.JoinExpired,
		JoinStateRemoved: store.JoinRemoved, JoinStateRefused: store.JoinRefused}[o.State]
	err := j.r.m.st.EndJoin(ctx, jn.Invite, st, o.Reason, j.r.m.now())
	if errors.Is(err, store.ErrNotFound) {
		return JoinOutcome{State: JoinStateRefused, Room: jn.Room, Reason: ReasonJoinLeft}, nil
	}
	if err != nil {
		return JoinOutcome{}, err
	}
	return o, nil
}

// follow polls the admin machine for jn until an outcome, or until wait
// has passed (then the join stays accepted). It polls every retry_ms,
// doubling to JoinRetryMax. The caller holds jn's slot. The paging of the
// join, its cursor and bounds, carries over to the next run while the
// join stays accepted, and is dropped once it ends.
func (j *Joiner) follow(ctx context.Context, jn store.Join, wait time.Duration, book *AddrBook) (JoinOutcome, error) {
	j.mu.Lock()
	pg := j.runs[jn.Invite]
	if pg == nil {
		pg = &paging{}
		j.runs[jn.Invite] = pg
	}
	j.mu.Unlock()
	o, err := j.run(ctx, jn, pg, wait, book)
	pg.stop(j.r.m.now())
	// A join answered previewed stays recorded as accepted, so its paging
	// stays too: an answer cannot start the bounds again by saying so.
	if err == nil && o.State != JoinStateAccepted && o.State != JoinStatePreviewed {
		j.mu.Lock()
		delete(j.runs, jn.Invite)
		j.mu.Unlock()
	}
	return o, err
}

// run is one run of follow, with the join's paging pg.
func (j *Joiner) run(ctx context.Context, jn store.Join, pg *paging, wait time.Duration, book *AddrBook) (JoinOutcome, error) {
	// A failed run leaves only a room its own pin made: between runs the
	// room may have become this machine's another way (another join).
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
	left := JoinOutcome{State: JoinStateRefused, Room: jn.Room, Reason: ReasonJoinLeft}
	fail := func(reason string) (JoinOutcome, error) {
		o, err := j.end(ctx, jn, JoinOutcome{State: JoinStateRefused, Room: jn.Room, Reason: reason})
		// What an earlier run pinned goes too if the log gave more than a
		// permission covers (D98): that must not stay because of a restart.
		mine := pg.pinned || reason == ReasonGaveMore && jn.PinnedGen != 0
		if err != nil || !mine || o.Reason != reason { // ended meanwhile: the room is no longer this join's
			return o, err
		}
		// Nothing stays installed by a join that failed.
		if err := j.r.leaveAt(ctx, jn.Room, pg.gen); err != nil && !errors.Is(err, ErrNoRoom) {
			return JoinOutcome{}, err
		}
		return o, nil
	}
	// gone is the outcome once the generation this join applies under is
	// not here. Left or replaced, it never comes back, so the join ends;
	// still the store's, only this run's memory lacks it (the pin was cut
	// short), and the next start goes on.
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
		rp, a, err := j.call(ctx, jn.Addrs, check, JoinRequest{Op: JoinPoll, Invite: jn.Invite, After: pg.after})
		var pause time.Duration
		switch {
		case errors.Is(err, ErrWrongKey):
			return JoinOutcome{}, err
		case ctx.Err() != nil:
			return JoinOutcome{}, ctx.Err()
		case err != nil:
			pause = delay // unreachable or a bad answer: try again later
		case rp.Status == http.StatusForbidden:
			return j.end(ctx, jn, refusedOutcome(jn.Room, a.Error))
		case rp.Status == http.StatusTooManyRequests, rp.Status == http.StatusServiceUnavailable:
			pause = max(rp.RetryAfter, time.Second)
		case rp.Status == http.StatusOK && a.State == JoinStatePreviewed:
			// The accept never arrived (lost before it was sent, or its
			// request was lost): the person must accept again.
			p, err := answerPreview(rp, a, jn.Admin)
			if err != nil || !sameTerms(jn, p) {
				return j.end(ctx, jn, JoinOutcome{State: JoinStateRefused, Room: jn.Room, Reason: ErrTermsChanged.Msg})
			}
			return JoinOutcome{State: JoinStatePreviewed, Room: jn.Room, Reason: ReasonNotAccepted}, nil
		case rp.Status == http.StatusAccepted:
			if a.RetryMS > 0 && time.Duration(a.RetryMS)*time.Millisecond > delay {
				delay = min(time.Duration(a.RetryMS)*time.Millisecond, JoinRetryMax)
			}
			pause = delay
		case rp.Status == http.StatusOK && a.State == JoinStateSigned:
			// A page marked more is read at once, past wait: the answer
			// has bounds of its own over all runs (ReasonJoinTooLong).
			if pg.from.IsZero() {
				pg.from = sent // the clock runs from this run's first page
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
			if err := hookAt("join:verify"); err != nil { // tests: the daemon stops with the log applied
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
			// A poll that came back after the room was left: ended, not pending.
			if done, err := ended(); err != nil || done {
				return left, err
			}
			return JoinOutcome{State: JoinStateAccepted, Room: jn.Room}, nil
		}
		if err := j.o.Sleep(ctx, pause); err != nil {
			return JoinOutcome{}, err
		}
		if pause == delay {
			delay = min(2*delay, JoinRetryMax)
		}
	}
}
