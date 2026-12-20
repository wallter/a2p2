package node

import (
	"context"
	"errors"
	"io"
	"slices"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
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

func (f *Files) answerWants(room, peer string, ws []PullWant) {
	if len(ws) == 0 {
		return
	}
	f.background(func() {
		ctx, cancel := context.WithTimeout(f.base, 10*time.Minute)
		defer cancel()
		for _, w := range ws {
			_ = f.upload(ctx, room, peer, w)
		}
	})
}

func (f *Files) background(fn func()) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.backgroundLocked(fn)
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

func (f *Files) upload(ctx context.Context, room, peer string, w PullWant) error {
	c, err := f.check(ctx, room, w.M, w.H, peer)
	if err != nil {
		return err
	}
	if !c.servable() || !c.selfAuth || c.mf.Winner.ID != w.V {
		return nil
	}
	release, err := f.tr.take(peer, dirOut)
	if err != nil {
		return err
	}
	defer release()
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

func (f *Files) holders(ctx context.Context, room, msg, sha, author string) ([]string, error) {
	now := f.m.now()
	dialable := func(p string) bool { return p != f.m.ID && f.t != nil && f.t.CanDial(p) }
	var out []string
	err := f.within(ctx, room, now, func(v *roomView, st members.State, _ int64) error {
		obs, err := v.rd.FileObs(room, msg, sha)
		if err != nil {
			return err
		}
		add := func(p string) error {
			if slices.Contains(out, p) || !slices.Contains(st.Members, p) || !dialable(p) {
				return nil
			}
			c, err := f.decide(v, st, msg, sha, p)
			if err != nil {
				return err
			}
			if !askable(c, p, author) {
				return nil
			}
			out = append(out, p)
			return nil
		}
		if err := add(author); err != nil {
			return err
		}
		sort.SliceStable(obs, func(i, j int) bool { return obs[i].At.After(obs[j].At) })
		for _, o := range obs {
			if o.Answer == store.AnswerHas || o.Answer == store.AnswerNotYet {
				if err := add(o.Peer); err != nil {
					return err
				}
			}
		}
		for _, p := range st.Members {
			if err := add(p); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func askable(c fileCheck, peer, author string) bool {
	return c.member && (peer == author || c.mayRead)
}

func (f *Files) fetchRule(msg, sha, peer string) rule {
	return f.ruleOf(msg, sha, peer, func(c fileCheck) bool {
		return c.listed && !c.heldForMsg() && c.mf != nil && askable(c, peer, c.mf.Author)
	}, nil)
}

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
		rep, err := f.t.GetFile(l.ctx, peer, FileGet{Room: room, Msg: msg, SHA384: sha, Offset: offset})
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
			if rep.State == FileGaveUp {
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
			case errors.Is(err, ErrSlow):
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

const (
	FetchHere        = "here"
	FetchPartial     = "partial"
	FetchComing      = "coming"
	FetchFetching    = "fetching"
	FetchUnavailable = "unavailable"
	FetchGone        = "gone"
	FetchTooLarge    = "too_large"
)

type FetchHolder struct {
	IDShared *bool  `json:"id_shared,omitempty"`
	Node     string `json:"node"`
	At       string `json:"at"`
	Answer   string `json:"answer"`
}

type FetchResult struct {
	FromShared *bool         `json:"from_shared,omitempty"`
	State      string        `json:"state"`
	Room       string        `json:"room,omitempty"`
	Message    string        `json:"message,omitempty"`
	Name       string        `json:"name,omitempty"`
	Path       string        `json:"path,omitempty"`
	Size       int64         `json:"size"`
	Have       int64         `json:"have,omitempty"`
	From       string        `json:"from,omitempty"`
	Reason     string        `json:"reason,omitempty"`
	Holders    []FetchHolder `json:"holders,omitempty"`
}

type FetchOpts struct {
	Agent, Room, SHA384, Message string
	Wait                         time.Duration
}

func notShownFile(agent string) error {
	if agent == "" {
		agent = "this agent"
	}
	return &UserError{Code: ErrorNotShown, Msg: "no message shown to " + agent + " lists that file: read it first; a withdrawn or expired message lists none"}
}

type fetchWait struct {
	deadline time.Time
	pending  FetchResult
	wake     <-chan struct{}
}

func (f *Files) Fetch(ctx context.Context, o FetchOpts) (FetchResult, error) {
	return f.fetch(ctx, o, nil)
}

func (f *Files) fetch(ctx context.Context, o FetchOpts, wait *fetchWait) (FetchResult, error) {
	if !core.ValidSHA384(o.SHA384) || o.Message != "" && !validRecordID(o.Message) || o.Room != "" && !core.ValidRoom(o.Room) {
		return FetchResult{}, &UserError{Code: ErrorInvalid, Msg: "fetch needs a sha384 of 96 lowercase hex, and a valid message and room if given"}
	}
	rooms := []string{o.Room}
	if o.Room == "" {
		f.r.mu.Lock()
		rooms = rooms[:0]
		for id := range f.r.rooms {
			rooms = append(rooms, id)
		}
		f.r.mu.Unlock()
		sort.Strings(rooms)
	}
	var gone *FetchResult
	for _, room := range rooms {
		var msgs []string
		if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
			msgs, err = rd.MessagesListing(room, o.SHA384)
			return err
		}); err != nil {
			return FetchResult{}, err
		}
		for _, msg := range msgs {
			if o.Message != "" && msg != o.Message {
				continue
			}
			c, err := f.check(ctx, room, msg, o.SHA384, "")
			if err != nil {
				return FetchResult{}, err
			}
			if c.mf == nil || c.mf.Winner == nil && !c.mf.Gone {
				continue
			}
			if !c.listed || c.isList {
				if g := goneResult(c, room, msg); gone == nil && g != nil && f.shownAny(ctx, o.Agent, room, c) {
					gone = g
				}
				continue
			}
			if ok, err := f.shown(ctx, o.Agent, room, c); err != nil {
				return FetchResult{}, err
			} else if !ok {
				continue
			}
			return f.fetchOne(ctx, o, room, msg, c, wait)
		}
	}
	if gone == nil && o.Message != "" {

		for _, room := range rooms {
			c, err := f.check(ctx, room, o.Message, o.SHA384, "")
			if err != nil {
				return FetchResult{}, err
			}
			if c.mf != nil && (c.mf.Gone || c.mf.Winner == nil || !c.mf.Winner.Keep) && f.shownAny(ctx, o.Agent, room, c) {
				gone = goneResult(c, room, o.Message)
				break
			}
		}
	}
	if gone != nil {
		return *gone, nil
	}
	return FetchResult{}, notShownFile(o.Agent)
}

func goneResult(c fileCheck, room, msg string) *FetchResult {
	if c.mf == nil {
		return nil
	}
	r := &FetchResult{State: FetchGone, Room: room, Message: msg, Reason: "replaced"}
	switch {
	case c.mf.Gone:
		r.Reason = "withdrawn"
	case c.mf.Winner == nil || !c.mf.Winner.Keep:
		r.Reason = "expired"
	}
	return r
}

func (f *Files) shown(ctx context.Context, agent, room string, c fileCheck) (bool, error) {
	var ok bool
	err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
		ok, err = shownTo(rd, agent, room, c)
		return err
	})
	return ok, err
}

func shownTo(rd *store.Reader, agent, room string, c fileCheck) (bool, error) {
	if c.selfAuth {

		h, ok, err := rd.Record(room, c.mf.Winner.ID)
		if err != nil {
			return false, err
		}
		if ok && h.Record.Fields().Agent == agent {
			return true, nil
		}
	}
	return rd.ShownVersion(agent, room, c.mf.Msg, c.mf.Winner.ID)
}

func (f *Files) shownAny(ctx context.Context, agent, room string, c fileCheck) bool {
	var ok bool
	_ = f.m.st.View(ctx, func(rd *store.Reader) (err error) {
		if c.selfAuth {
			if h, held, err := rd.Record(room, c.mf.Msg); err != nil || held && h.Record.Fields().Agent == agent {
				ok = err == nil
				return err
			}
		}

		if _, ok, err = rd.Read(agent, room, c.mf.Msg); err != nil || ok {
			return err
		}
		ok, err = rd.ShownText(agent, room, c.mf.Msg)
		return err
	})
	return ok
}

func (f *Files) fetchOne(ctx context.Context, o FetchOpts, room, msg string, c fileCheck, wait *fetchWait) (FetchResult, error) {
	res := FetchResult{Room: room, Message: msg, Name: c.ref.Name, Size: c.ref.Size}
	if c.how == "" && c.held {
		if err := f.m.st.UseHeld(ctx, room, o.SHA384, msg); err != nil {
			return res, err
		}
		c.how = store.HowLocal
	}
	from := ""
	if c.how == "" {
		if !c.fits && !c.hasPart && !c.wanting {
			res.State = FetchTooLarge
			return res, nil
		}

		deadline := time.Now().Add(min(max(o.Wait, time.Second), core.MaxFetchWaitMS*time.Millisecond))
		if wait != nil && wait.pending.State != "" {
			deadline = wait.deadline
			if !time.Now().Before(deadline) {
				return wait.pending, nil
			}
		}
		p, err := f.pull(room, msg, o.SHA384, c.mf.Author)
		if err != nil {
			return res, err
		}
		ended := p.wait(ctx, time.Until(deadline))
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if ended {
			if p.err != nil {
				return res, p.err
			}
			from = p.from
		}

		if ended && wait != nil {
			wait.wake = f.m.wakes.wait(room)
		}
		_ = f.m.hookAt("files:downloaded")
		if c, err = f.check(ctx, room, msg, o.SHA384, ""); err != nil {
			return res, err
		}
		if !c.listed || c.mf == nil || c.mf.Winner == nil {
			if g := goneResult(c, room, msg); g != nil {
				return *g, nil
			}
			return res, notShownFile(o.Agent)
		}
		if c.how == "" && !ended {
			res.State, res.Have = FetchFetching, c.part.Have
			return res, nil
		}
		if c.how == "" {
			return f.notHere(ctx, res, room, msg, o.SHA384, o.Agent, c)
		}
	}

	r := f.copyRule(msg, o.SHA384, o.Agent, c.mf.Winner.ID)
	refused := func() (FetchResult, error) {
		if c, cerr := f.check(ctx, room, msg, o.SHA384, ""); cerr == nil {
			if g := goneResult(c, room, msg); g != nil {
				return *g, nil
			}
		}
		return res, notShownFile(o.Agent)
	}
	l, err := f.grant(ctx, room, r)
	if errors.Is(err, errRevoked) {
		return refused()
	}
	if err != nil {
		return res, err
	}
	defer l.end()
	cp, err := f.m.st.PublishCopy(ctx, store.CopyReq{Room: room, Msg: msg, SHA384: o.SHA384, Agent: o.Agent, Name: c.ref.Name,
		Size: c.ref.Size}, f.gate(room, r), l.valid)
	switch {
	case errors.Is(err, store.ErrCopyRefused):
		return refused()
	case errors.Is(err, store.ErrNoSpace):
		res.State = FetchTooLarge
		return res, nil
	case err != nil:
		return res, err
	}
	res.State, res.Path, res.From = FetchHere, f.m.st.CopyPath(cp.Path), from
	return res, nil
}

func (f *Files) notHere(ctx context.Context, res FetchResult, room, msg, sha, agent string, c fileCheck) (FetchResult, error) {
	if c.mf == nil || c.mf.Winner == nil {
		return res, notShownFile(agent)
	}

	var obs []store.FileObs
	_ = f.m.st.View(ctx, func(rd *store.Reader) error {
		all, err := rd.FileObs(room, msg, sha)
		if err != nil {
			return err
		}
		ms, err := rd.RoomMembers(room)
		if err != nil {
			return err
		}
		member := map[string]bool{}
		for _, m := range ms {
			member[m.Node] = m.Member
		}
		for _, ob := range all {
			if member[ob.Peer] {
				obs = append(obs, ob)
			}
		}
		return nil
	})
	for _, ob := range obs {
		res.Holders = append(res.Holders, FetchHolder{Node: ob.Peer, At: ob.At.UTC().Format(time.RFC3339), Answer: ob.Answer})
	}
	notYet := false
	for _, ob := range obs {
		notYet = notYet || ob.Answer == store.AnswerNotYet
	}
	switch {
	case c.lapsed:
		res.State, res.Reason = FetchUnavailable, "not_carried"
	case c.hasPart:
		res.State, res.Have = FetchPartial, c.part.Have
	case c.wanting || notYet && f.t != nil:
		res.State = FetchComing
	case !c.selfAuth && (f.t == nil || !f.t.CanDial(c.mf.Author)):
		_, err := f.issueWant(ctx, store.FileWant{Room: room, Msg: msg, Version: c.mf.Winner.ID, SHA384: sha,
			Author: c.mf.Author, Size: c.ref.Size, At: f.m.now()})
		switch {
		case errors.Is(err, store.ErrNoSpace):
			res.State = FetchTooLarge
		case err != nil:
			return res, err
		default:
			res.State = FetchComing
		}
	default:
		res.State = FetchUnavailable
	}
	return res, nil
}
