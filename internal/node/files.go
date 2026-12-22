package node

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type FileGet struct {
	Room, Msg, SHA384 string
	Offset            int64
}

type FileReply struct {
	Status int

	Total, Offset, Length int64
	Body                  io.ReadCloser
	State                 string
	RetryAfter            time.Duration
}

type FilePut struct {
	Room, Msg, SHA384     string
	Offset, Length, Total int64
}

type FileTransport interface {
	GetFile(ctx context.Context, peer string, q FileGet) (*FileReply, error)
	PutFile(ctx context.Context, peer string, q FilePut, body io.Reader) (status int, have int64, err error)
	CanDial(peer string) bool
}

const (
	FileNotYet = "not_yet"
	FileGaveUp = "gave_up"
)

type Files struct {
	m  *Machine
	r  *Rooms
	t  FileTransport
	tr *transfers

	wg sync.WaitGroup
	mu sync.Mutex

	writing map[[3]string]bool

	upq        map[string]*upQueue
	upKnown    map[[5]string]*upItem
	upNow      func() time.Time
	upPending  int
	wanted     map[[5]string]wantCount
	uploadLife time.Duration

	base context.Context
	stop context.CancelFunc

	pulls map[[3]string]*pulling

	chunk int64

	busyRetry time.Duration
	life      time.Duration

	later map[string]time.Time

	limits func() RateLimits

	soon chan string

	soonDue map[string]bool

	tried map[string]bool

	staging chan struct{}
}

const StagingAtOnce = 4

type FilesOpts struct {
	Chunk  int64
	Limits func() RateLimits
}

func NewFiles(r *Rooms, t FileTransport, o FilesOpts) *Files {
	f := &Files{m: r.m, r: r, t: t, tr: newTransfers(core.FileTransfers), writing: map[[3]string]bool{}, upq: map[string]*upQueue{}, upKnown: map[[5]string]*upItem{}, wanted: map[[5]string]wantCount{}, upNow: time.Now, uploadLife: core.UploadLife, pulls: map[[3]string]*pulling{}, soonDue: map[string]bool{}, busyRetry: core.BusyRetry, life: core.DownloadLife, later: map[string]time.Time{},
		chunk: o.Chunk, limits: o.Limits, soon: make(chan string, 64), tried: map[string]bool{},
		staging: make(chan struct{}, StagingAtOnce)}
	f.base, f.stop = context.WithCancel(context.Background())
	if f.chunk <= 0 || f.chunk > core.FileChunk {
		f.chunk = core.FileChunk
	}
	if f.limits == nil {
		f.limits = TransferLimits
	}
	r.files = f
	r.m.filesChanged = f.sweepRoom
	return f
}

func (f *Files) Start(ctx context.Context) error {
	if err := f.m.st.ReconcileFiles(ctx); err != nil {
		return err
	}
	return f.SweepAll(ctx)
}

func (f *Files) SweepAll(ctx context.Context) error {
	rooms, err := f.m.st.FileRooms(ctx)
	if err != nil {
		return err
	}
	for _, room := range rooms {
		if _, err := f.sweep(ctx, room); err != nil {
			return err
		}
	}
	return nil
}

func (f *Files) sweepRoom(ctx context.Context, room string) {
	_, _ = f.sweep(ctx, room)
}

func (f *Files) sweep(ctx context.Context, room string) (int, error) {
	var n int
	var err error
	if f.r.isQuarantined(room) {
		n, err = f.m.st.SweepRetained(ctx, room, f.m.ID, f.m.now())
	} else {
		n, err = f.m.st.SweepFiles(ctx, room, f.m.ID, f.m.now())
	}
	if n > 0 {
		f.m.wakes.touch(room)
	}
	return n, err
}

func (x *Exchange) UseFiles(f *Files) { x.files = f }

func (f *Files) writer(room, msg, sha string) (func(), bool) {
	k := [3]string{room, msg, sha}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writing[k] {
		return nil, false
	}
	f.writing[k] = true
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			delete(f.writing, k)
			f.mu.Unlock()
		})
	}, true
}

type FileServe struct {
	Status                int
	Total, Offset, Length int64
	Body                  io.ReadCloser
	State                 string
	RetryAfter            time.Duration

	Done   <-chan struct{}
	Limits RateLimits
}

const (
	CodeNotHeld  = "not_held"
	CodeBadRange = "bad_range"
)

var ErrNotHeldFile = &PullError{Status: 404, Code: CodeNotHeld}

func (f *Files) ServeGet(ctx context.Context, peer string, q FileGet) (*FileServe, error) {
	release, err := f.tr.take(peer, dirOut)
	if err != nil {
		return nil, busy(err)
	}
	keep := false
	defer func() {
		if !keep {
			release()
		}
	}()
	c, err := f.check(ctx, q.Room, q.Msg, q.SHA384, peer)
	if err != nil {
		return nil, unavailable(err)
	}
	switch {
	case !c.known || !c.member:
		return nil, notMember()
	case !c.listed || !c.mayRead:
		return nil, ErrNotHeldFile
	case !c.servable():
		return f.carry(ctx, peer, q, c)
	case q.Offset < 0 || q.Offset >= c.size:
		return nil, &PullError{Status: 416, Code: CodeBadRange}
	}
	l, err := f.grant(ctx, q.Room, f.serveRule(q.Msg, q.SHA384, peer))
	if err != nil {
		return nil, ErrNotHeldFile
	}
	b, err := f.m.st.OpenBlob(q.Room, q.SHA384)
	if err != nil {
		l.end()
		return nil, unavailable(err)
	}
	if _, err := b.Seek(q.Offset, io.SeekStart); err != nil {
		b.Close()
		l.end()
		return nil, unavailable(err)
	}
	n := min(c.size-q.Offset, f.chunk)
	status := 206
	if q.Offset == 0 && n == c.size {
		status = 200
	}
	keep = true
	body := &servedBody{file: b, left: n, lease: l, release: release}
	return &FileServe{Status: status, Total: c.size, Offset: q.Offset, Length: n, Body: body, Done: l.ctx.Done(), Limits: f.limits()}, nil
}

func busy(err error) error {
	if errors.Is(err, errPeerBusy) {
		return &PullError{Status: 429, Code: CodeRateLimited, Detail: "file transfer in progress", RetryAfter: time.Second}
	}
	return &PullError{Status: 503, Code: CodeUnavailable, Detail: "file transfers busy", RetryAfter: time.Second}
}

type servedBody struct {
	file    *os.File
	left    int64
	lease   *lease
	release func()
}

func (b *servedBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, io.EOF
	}

	if !b.lease.valid() {
		return 0, errRevoked
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	if len(p) > 64<<10 {
		p = p[:64<<10]
	}
	n, err := b.file.Read(p)
	b.left -= int64(n)
	if err == io.EOF && b.left > 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (b *servedBody) Close() error {
	b.lease.end()
	b.release()
	return b.file.Close()
}

func (f *Files) carry(ctx context.Context, peer string, q FileGet, c fileCheck) (*FileServe, error) {
	if c.mode == store.FilesOff || c.isList || c.ref.Size < 1 || c.ref.Size > core.MaxFileSize || c.selfAuth ||
		peer == c.mf.Author {
		return nil, ErrNotHeldFile
	}
	switch {
	case c.lapsed:
		return &FileServe{Status: 202, State: FileGaveUp, RetryAfter: core.GaveUpLife}, nil
	case c.wanting || c.hasPart:
		return &FileServe{Status: 202, State: FileNotYet, RetryAfter: time.Minute}, nil
	case !c.fits:
		return nil, ErrNotHeldFile
	}
	_, err := f.issueWant(ctx, store.FileWant{Room: q.Room, Msg: q.Msg, Version: c.mf.Winner.ID, SHA384: q.SHA384,
		Author: c.mf.Author, Size: c.ref.Size, At: f.m.now(), Capped: true})
	if errors.Is(err, store.ErrNoSpace) {
		return nil, ErrNotHeldFile
	}
	if err != nil {
		return nil, unavailable(err)
	}
	return &FileServe{Status: 202, State: FileNotYet, RetryAfter: time.Minute}, nil
}

func (f *Files) ServePut(ctx context.Context, peer string, q FilePut, body io.Reader) (int64, error) {
	release, err := f.tr.take(peer, dirIn)
	if err != nil {
		return 0, busy(err)
	}
	defer release()
	c, err := f.check(ctx, q.Room, q.Msg, q.SHA384, peer)
	if err != nil {
		return 0, unavailable(err)
	}
	have := int64(0)
	if c.hasPart {
		have = c.part.Have
	}
	switch {
	case !putAllowed(peer)(c):
		return 0, ErrNotHeldFile
	case c.isList && (q.Total < 1 || q.Total > core.MaxManifestBytes || q.Offset != 0 || q.Length != q.Total):
		return 0, ErrNotHeldFile
	case !c.isList && (q.Total != c.ref.Size || q.Total > c.want.Size):
		return 0, ErrNotHeldFile
	case q.Offset != have && q.Offset != 0 || q.Length < 1 || !c.isList && q.Length > f.chunk || q.Offset+q.Length > q.Total:
		return 0, ErrNotHeldFile
	}
	unlock, ok := f.writer(q.Room, q.Msg, q.SHA384)
	if !ok {
		return 0, ErrNotHeldFile
	}
	defer unlock()
	if q.Offset == 0 && have > 0 {

		if err := f.m.st.DropPart(ctx, q.Room, q.Msg, q.SHA384, f.m.now()); err != nil {
			return 0, unavailable(err)
		}
	}
	r := f.putRule(q.Msg, q.SHA384, peer)
	l, err := f.grant(ctx, q.Room, r)
	if err != nil {
		return 0, ErrNotHeldFile
	}
	defer l.end()
	got, err := f.receive(peer, q.Room, q.Msg, q.SHA384, q.Total, q.Offset, q.Length, c.isList, body, l, r)
	if errors.Is(err, ErrSlow) {
		_ = f.m.st.NoteFileObs(context.WithoutCancel(ctx), q.Room, q.Msg, q.SHA384, peer, store.AnswerSlow, f.m.now())
	}
	if err != nil {
		return got, ErrNotHeldFile
	}
	return got, nil
}

func (f *Files) receive(peer, room, msg, sha string, total, offset, length int64, isList bool,
	body io.Reader, l *lease, publish rule) (have int64, err error) {
	ctx := context.WithoutCancel(l.ctx)
	now := f.m.now()
	defer func() {
		if err != nil {
			_ = f.m.st.DropPart(ctx, room, msg, sha, f.m.now())
			have = 0
		}
	}()
	p, err := f.m.st.ReservePart(ctx, room, msg, sha, total, now)
	if err != nil {
		return 0, ofStore(err)
	}
	if p.Size != total || p.Have != offset {
		return p.Have, errors.New("files: the range does not continue the part")
	}
	w, err := f.m.st.OpenPart(p, offset)
	if err != nil {
		return p.Have, ofStore(err)
	}
	rr := LimitRate(&leasedReader{r: io.LimitReader(body, length), l: l}, f.limits())
	if cl, ok := body.(io.Closer); ok {

		stop := rr.Watch(func() { cl.Close() })
		defer stop()
		after := context.AfterFunc(l.ctx, func() { cl.Close() })
		defer after()
	}
	n, err := io.Copy(localWriter{w}, rr)
	if err == nil && n != length {
		err = io.ErrUnexpectedEOF
	}

	slow := err != nil && rr.Slow()
	if serr := w.Sync(); err == nil {
		err = ofStore(serr)
	}
	if cerr := w.Close(); err == nil {
		err = ofStore(cerr)
	}
	if err != nil {
		switch {
		case l.ctx.Err() != nil:
			err = errRevoked
		case slow:
			err = ErrSlow
		}
		return offset, err
	}
	if err := f.m.st.PartHave(ctx, p, offset+n); err != nil {
		return offset, ofStore(err)
	}
	have = offset + n
	if have < total {
		return have, nil
	}
	p.Have = have
	got, err := f.m.st.PartSHA384(p)
	if err != nil {
		return have, ofStore(err)
	}
	if got != sha {
		_ = f.m.st.NoteFileObs(ctx, room, msg, sha, peer, store.AnswerBadFile, now)
		return 0, store.ErrBadBytes
	}
	var items *core.Manifest
	if isList {
		b, err := f.m.st.PartBytes(p, core.MaxManifestBytes)
		if err != nil {
			return have, ofStore(err)
		}
		m, perr := core.ParseManifest(b)
		if perr != nil {

			_ = f.m.st.MarkListInvalid(ctx, room, msg, sha)
			return 0, perr
		}
		items = &m
	}

	_ = f.m.hookAt("files:commit")
	if err := f.m.st.CommitPart(ctx, p, store.HowReceived, items, now, f.gate(room, publish)); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, ErrFileGone
		}
		return 0, ofStore(err)
	}
	_ = f.m.st.NoteFileObs(ctx, room, msg, sha, peer, store.AnswerHas, now)
	f.sweepRoom(ctx, room)
	f.m.wakes.touch(room)
	return have, nil
}

var errWriting = errors.New("files: another transfer is writing this file")

var ErrFileGone = &UserError{Code: ErrorNotFound, Msg: "no version of the message this machine may keep lists that file"}
