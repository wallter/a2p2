package node

import (
	"context"
	"errors"
	"io"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type PullWant struct {
	M string `json:"m"`
	V string `json:"v"`
	H string `json:"h"`
}

const wantBytes = 64 + 64 + 96 + 24

func (f *Files) wantsFor(ctx context.Context, room, puller string, room0 int) []PullWant {
	if f.t == nil || f.t.CanDial(puller) {
		return nil
	}
	max := min(core.MaxWants, room0/wantBytes)
	if max < 1 {
		return nil
	}
	clock := func() time.Time { return f.m.now() }
	_ = f.m.hookAt("files:wants")
	ws, err := f.m.st.WantsToSend(ctx, room, puller, clock, max, core.WantRepeat, f.wantFor(room, puller))
	if err != nil {
		return nil
	}
	out := make([]PullWant, 0, len(ws))
	seen := map[[2]string]bool{}
	for _, w := range ws {
		k := [2]string{w.Msg, w.SHA384}
		if !seen[k] {
			seen[k] = true
			out = append(out, PullWant{M: w.Msg, V: w.Version, H: w.SHA384})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (f *Files) wantFor(room, puller string) func(*store.Reader, store.FileWant, time.Time) (bool, error) {
	return func(rd *store.Reader, w store.FileWant, now time.Time) (bool, error) {
		mf, err := rd.MessageFiles(room, w.Msg, f.m.ID, now)
		if err != nil {
			return false, err
		}
		_, _, listed := mf.Listed(w.SHA384)
		live := now.Before(w.At.Add(core.WantLife))
		return live && listed && mf.Winner != nil && mf.Winner.ID == w.Version && mf.Author == puller, nil
	}
}

func (f *Files) wantsDue(ctx context.Context, room, puller string) bool {
	if f.t == nil || f.t.CanDial(puller) {
		return false
	}
	var due bool
	err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
		due, err = rd.WantsDue(room, puller, f.m.now(), core.WantRepeat, f.wantFor(room, puller))
		return err
	})
	return err == nil && due
}

func (f *Files) issueWant(ctx context.Context, w store.FileWant) (bool, error) {
	issued, err := f.m.st.IssueWant(ctx, w)
	if err == nil && issued && (f.t == nil || !f.t.CanDial(w.Author)) {
		f.m.wakes.touch(w.Room)
	}
	return issued, err
}

func (f *Files) Soon(room string) {
	select {
	case f.soon <- room:
	default:
	}
}

func (f *Files) soonAfter(room string, d time.Duration) {
	time.AfterFunc(d, func() { f.Soon(room) })
}

func (f *Files) soonBusy(room string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.soonDue[room] {
		return
	}
	f.soonDue[room] = true
	time.AfterFunc(core.ListRetrySoon, func() {
		f.mu.Lock()
		delete(f.soonDue, room)
		f.mu.Unlock()
		f.Soon(room)
	})
}

func checkWants(ws []PullWant) bool {
	if len(ws) > core.MaxWants {
		return false
	}
	seen := map[[2]string]bool{}
	for _, w := range ws {
		k := [2]string{w.M, w.H}
		if !validRecordID(w.M) || !validRecordID(w.V) || !core.ValidSHA384(w.H) || seen[k] {
			return false
		}
		seen[k] = true
	}
	return true
}

func (f *Files) backgroundLocked(fn func()) bool {
	if f.base.Err() != nil {
		return false
	}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		fn()
	}()
	return true
}

func (f *Files) Close() {
	f.mu.Lock()
	f.stop()
	f.mu.Unlock()
	f.wg.Wait()
}

func (f *Files) Wait() { f.wg.Wait() }

func (f *Files) upload(ctx context.Context, room, peer string, w PullWant, taken func() bool) error {
	c, err := f.check(ctx, room, w.M, w.H, peer)
	if err != nil {
		return err
	}
	if !c.servable() || !c.selfAuth || c.mf.Winner.ID != w.V {
		return nil
	}
	_ = f.m.hookAt("upload:take")
	release, err := f.tr.take(peer, dirOut)
	if err != nil {
		return err
	}
	defer release()
	if !taken() {
		return errStaleWant
	}
	ctx, cancel := context.WithTimeout(f.base, f.uploadLife)
	defer cancel()
	l, err := f.grant(ctx, room, f.uploadRule(w.M, w.H, peer, w.V))
	if err != nil {
		return nil
	}
	defer l.end()
	have := int64(0)
	for have < c.size {
		n := min(c.size-have, f.chunk)
		if c.isList {
			n = c.size
		}
		b, err := f.m.st.OpenBlob(room, w.H)
		if err != nil {
			return err
		}
		if _, err := b.Seek(have, io.SeekStart); err != nil {
			b.Close()
			return err
		}
		status, got, err := f.t.PutFile(l.ctx, peer, FilePut{Room: room, Msg: w.M, SHA384: w.H, Offset: have, Length: n, Total: c.size},
			&leasedReader{r: io.LimitReader(b, n), l: l})
		b.Close()
		if err != nil || status != 200 || got <= have || !l.valid() {
			return err
		}
		have = got
	}
	return nil
}

func (f *Files) Tick(ctx context.Context) {
	f.r.mu.Lock()
	rooms := make([]string, 0, len(f.r.rooms))
	for id := range f.r.rooms {
		rooms = append(rooms, id)
	}
	f.r.mu.Unlock()
	sort.Strings(rooms)
	f.dropDelays()
	for _, room := range rooms {
		f.sweepRoom(ctx, room)
		f.tickRoom(ctx, room)
	}
	f.m.st.RunTrash(ctx)
}

func (f *Files) tickRoom(ctx context.Context, room string) {
	var recs []store.FileRecord
	var wants []store.FileWant
	var mode string
	now := f.m.now()
	if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
		if recs, err = rd.FileRecords(room); err != nil {
			return err
		}
		if wants, err = rd.FileWants(room); err != nil {
			return err
		}
		mode, err = rd.FileMode(room)
		return err
	}); err != nil {
		return
	}
	for _, fr := range recs {
		if !fr.OK {
			f.fetchList(ctx, room, fr, now)
		}
	}
	for _, w := range wants {
		if w.Lapsed.IsZero() && f.t != nil && f.t.CanDial(w.Author) {
			_, _ = f.download(ctx, room, w.Msg, w.SHA384, []string{w.Author})
		}
	}
	if mode == store.FilesKeep {
		f.keep(ctx, room, recs)
	}
}

func (f *Files) fetchList(ctx context.Context, room string, fr store.FileRecord, now time.Time) {
	c, err := f.check(ctx, room, fr.Msg, fr.Manifest, "")
	if err != nil || !c.listed || !c.isList || c.mf.Winner.ID != fr.Record || c.how != "" {
		return
	}
	var l store.FileList
	var have bool
	if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
		l, have, err = rd.FileList(room, fr.Record)
		return err
	}); err != nil {
		return
	}
	if have && (l.State == store.ListInvalid || now.Before(l.Next)) {
		return
	}

	hs, err := f.holders(ctx, room, fr.Msg, fr.Manifest, c.mf.Author)
	if err != nil {
		return
	}
	want := func() bool {
		if c.mf.Author == f.m.ID || f.t != nil && f.t.CanDial(c.mf.Author) {
			return false
		}
		_, _ = f.issueWant(ctx, store.FileWant{Room: room, Msg: fr.Msg, Version: fr.Record, SHA384: fr.Manifest,
			Author: c.mf.Author, List: true, At: now})
		return true
	}
	if _, err := f.download(ctx, room, fr.Msg, fr.Manifest, hs); err == nil {
		return
	} else if busyHere(err) {
		if !c.wanting {
			want()
		}
		f.soonBusy(room)
		return
	} else if isLocal(err) {
		return
	} else if hb := (holderBusy{}); errors.As(err, &hb) && hb.skipped {
		if !c.wanting {
			want()
		}
		return
	}

	f.mu.Lock()
	first := !f.tried[fr.Record]
	f.tried[fr.Record] = true
	f.mu.Unlock()
	if first && len(hs) > 0 {
		f.soonAfter(room, core.ListRetrySoon)
	}
	if want() && !c.wanting {
		return
	}
	if first && !have {
		return
	}
	_ = f.m.st.ListFailed(ctx, room, fr.Record, now)
}

func (f *Files) keep(ctx context.Context, room string, recs []store.FileRecord) {
	for _, fr := range recs {
		if !fr.OK {
			continue
		}
		var items []core.FileRef
		if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
			items, err = rd.FileItems(room, fr.Record)
			return err
		}); err != nil {
			return
		}
		for _, it := range items {
			c, err := f.check(ctx, room, fr.Msg, it.SHA384, "")
			if err != nil || !c.listed || c.mf.Winner.ID != fr.Record || c.how != "" || c.wanting || c.lapsed || c.hasPart ||
				!c.fits || c.selfAuth {
				continue
			}
			_, _ = f.issueWant(ctx, store.FileWant{Room: room, Msg: fr.Msg, Version: fr.Record, SHA384: it.SHA384,
				Author: c.mf.Author, Size: it.Size, At: f.m.now(), Capped: true})
		}
	}
}

func (f *Files) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	f.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f.Tick(ctx)
		case room := <-f.soon:
			f.sweepRoom(ctx, room)
			f.tickRoom(ctx, room)
		}
	}
}
