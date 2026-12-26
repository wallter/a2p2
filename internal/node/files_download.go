// The transfer itself: the bytes of one file read from a computer that holds it.

package node

import (
	"context"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func (f *Files) download(ctx context.Context, room, msg, sha string, holders []string) (string, error) {
	var last error = errNoHolder
	for _, p := range holders {
		done, err := f.getFrom(ctx, room, msg, sha, p)
		if done {
			return p, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if isLocal(err) {
			return "", err
		}
		if err != nil && (busyHere(err) || !unasked(last)) {
			last = err
		}
	}
	return "", last
}

var errNoHolder = errors.New("files: no holder served the file")

func (f *Files) getFrom(ctx context.Context, room, msg, sha, peer string) (bool, error) {
	_ = f.m.hookAt("files:take")
	release, err := f.tr.take(peer, dirIn)
	if err != nil {
		return false, err
	}
	defer release()

	if d := f.delayOf(peer); d > 0 {
		return false, holderBusy{d, true}
	}
	unlock, ok := f.writer(room, msg, sha)
	if !ok {
		return false, errWriting
	}
	defer unlock()
	note := func(a string) { _ = f.m.st.NoteFileObs(ctx, room, msg, sha, peer, a, f.m.now()) }
	c, err := f.check(ctx, room, msg, sha, "")
	if err != nil {
		return false, localError{err}
	}
	if !c.listed || c.listBad && c.isList {
		return false, ErrFileGone
	}
	if c.how != "" {
		return true, nil
	}
	if c.hasPart {
		if err := f.m.st.DropPart(ctx, room, msg, sha, f.m.now()); err != nil {
			return false, localError{err}
		}
	}
	keep := f.keepRule(msg, sha)

	l, err := f.grant(ctx, room, f.fetchRule(msg, sha, peer))
	if err != nil {
		if ok, _, _, _ := f.ask(ctx, room, f.m.now(), keep); !ok {
			return false, ErrFileGone
		}
		return false, nil
	}
	defer l.end()
	offset, total, done := int64(0), c.ref.Size, false
	busyFor := 0
	defer func() {
		if !done && offset > 0 {
			_ = f.m.st.DropPart(context.WithoutCancel(ctx), room, msg, sha, f.m.now())
		}
	}()
	for {
		if !l.valid() {
			return false, nil
		}
		rep, err := f.t.GetFile(l.ctx, peer, wire.FileGet{Room: room, Msg: msg, SHA384: sha, Offset: offset})
		if err != nil {
			note(store.AnswerFailed)
			return false, err
		}
		switch rep.Status {
		case 200, 206:
			busyFor = 0
		case 429, 503:
			after := f.delay(peer, rep.RetryAfter)
			if offset == 0 {
				return false, holderBusy{after, false}
			}
			if busyFor++; busyFor >= core.BusyTries || after > core.BusyLong {
				note(store.AnswerFailed)
				return false, nil
			}
			select {
			case <-l.ctx.Done():
				return false, nil
			case <-time.After(max(f.busyRetry, after)):
			}
			continue
		case 202:
			if rep.State == wire.FileGaveUp {
				note(store.AnswerGaveUp)
			} else {
				note(store.AnswerNotYet)
			}
			return false, nil
		case 404:
			note(store.AnswerNo)
			return false, nil
		case 416:
			_ = f.m.st.DropPart(ctx, room, msg, sha, f.m.now())
			note(store.AnswerFailed)
			return false, nil
		default:
			note(store.AnswerFailed)
			return false, nil
		}
		if c.isList && offset == 0 {
			total = rep.Total
		}
		bad := rep.Total != total || total < 1 || c.isList && total > core.MaxManifestBytes ||
			rep.Offset != offset || rep.Length < 1 || rep.Length > core.FileChunk || offset+rep.Length > total
		if bad {
			rep.Body.Close()
			note(store.AnswerFailed)
			return false, nil
		}
		have, err := f.receive(peer, room, msg, sha, total, offset, rep.Length, c.isList, rep.Body, l, keep)
		rep.Body.Close()
		switch {
		case errors.Is(err, store.ErrBadBytes):
			offset = 0
			return false, err
		case err != nil:
			offset = 0
			switch {
			case errors.Is(err, wire.ErrSlow):
				note(store.AnswerSlow)
			case !isLocal(err):
				note(store.AnswerFailed)
			}
			return false, err
		case have >= total:
			done = true
			return true, nil
		case have <= offset:
			note(store.AnswerFailed)
			return false, nil
		}
		offset = have
	}
}

func (f *Files) downloadInTurn(ctx context.Context, room, msg, sha string, holders []string) (string, error) {
	refused := map[string]int{}
	next := map[string]time.Time{}
	for {
		var busy []string
		localBusy := false
		var earliest time.Time
		last := errNoHolder
		for _, p := range holders {
			if nextAt := next[p]; time.Now().Before(nextAt) {
				busy = append(busy, p)
				if earliest.IsZero() || nextAt.Before(earliest) {
					earliest = nextAt
				}
				continue
			}
			from, err := f.download(ctx, room, msg, sha, []string{p})
			if err == nil {
				return from, nil
			}
			last = err
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if isLocal(err) {
				return "", err
			}
			if hb := (holderBusy{}); errors.As(err, &hb) {
				if !hb.skipped {
					refused[p]++
				}
				nextAt := time.Now().Add(max(f.busyRetry, min(hb.after, core.HolderDelayMax)))
				next[p] = nextAt
				if earliest.IsZero() || nextAt.Before(earliest) {
					earliest = nextAt
				}
			}
			if busyHere(err) {
				localBusy = true
				busy = append(busy, p)
			} else if errors.Is(err, errHolderBusy) && refused[p] < core.BusyTries {
				busy = append(busy, p)
			}
		}
		if len(busy) == 0 {
			return "", last
		}
		if ok, _, _, err := f.ask(ctx, room, f.m.now(), f.keepRule(msg, sha)); err != nil {
			return "", localError{err}
		} else if !ok {
			return "", ErrFileGone
		}
		holders = busy
		var freedCh <-chan struct{}
		wait := f.busyRetry
		if localBusy {
			freedCh = f.tr.freed()
		} else if !earliest.IsZero() {
			if d := time.Until(earliest); d > 0 {
				wait = min(d, max(f.busyRetry, core.HolderDelayMax))
			} else {
				wait = time.Millisecond
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-freedCh:
			timer.Stop()
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		}
	}
}
