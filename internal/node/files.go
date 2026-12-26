package node

import (
	"context"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type Files struct {
	m  *Machine
	r  *Rooms
	t  wire.FileTransport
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

	limits func() wire.RateLimits

	soon chan string

	soonDue map[string]bool

	tried map[string]bool

	beside besideDownloads

	staging chan struct{}
}

const StagingAtOnce = 4

type FilesOpts struct {
	Chunk  int64
	Limits func() wire.RateLimits
}

func NewFiles(r *Rooms, t wire.FileTransport, o FilesOpts) *Files {
	f := &Files{m: r.m, r: r, t: t, tr: newTransfers(core.FileTransfers), writing: map[[3]string]bool{}, upq: map[string]*upQueue{}, upKnown: map[[5]string]*upItem{}, wanted: map[[5]string]wantCount{}, upNow: time.Now, uploadLife: core.UploadLife, pulls: map[[3]string]*pulling{}, soonDue: map[string]bool{}, busyRetry: core.BusyRetry, life: core.DownloadLife, later: map[string]time.Time{},
		chunk: o.Chunk, limits: o.Limits, soon: make(chan string, 64), tried: map[string]bool{},
		beside:  besideDownloads{authors: map[string]bool{}, later: map[string]bool{}},
		staging: make(chan struct{}, StagingAtOnce)}
	f.base, f.stop = context.WithCancel(context.Background())
	if f.chunk <= 0 || f.chunk > core.FileChunk {
		f.chunk = core.FileChunk
	}
	if f.limits == nil {
		f.limits = wire.TransferLimits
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
		n, err = f.m.st.SweepRetained(ctx, room, f.m.ID, f.m.clock.steady())
	} else {
		n, err = f.m.st.SweepFiles(ctx, room, f.m.ID, f.m.clock.steady())
	}
	if n > 0 {
		f.m.wakes.touch(room)
	}
	return n, err
}
