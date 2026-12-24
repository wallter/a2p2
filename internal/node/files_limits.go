package node

import (
	"errors"
	"io"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const (
	dirIn  = "in"
	dirOut = "out"
)

type transfers struct {
	mu    sync.Mutex
	max   int
	peers map[[2]string]bool
	count int
	free  chan struct{}
}

func newTransfers(max int) *transfers {
	return &transfers{max: max, peers: map[[2]string]bool{}, free: make(chan struct{})}
}

var (
	errPeerBusy = errors.New("files: a transfer with this peer in this direction is in progress")
	errAllBusy  = errors.New("files: the machine's file transfers are all in use")

	errHolderBusy = errors.New("files: the machine asked is busy")
)

type holderBusy struct {
	after   time.Duration
	skipped bool
}

func (holderBusy) Error() string        { return errHolderBusy.Error() }
func (holderBusy) Is(target error) bool { return target == errHolderBusy }

type localError struct{ error }

func (e localError) Unwrap() error { return e.error }

func isLocal(err error) bool { return errors.As(err, new(localError)) }

func ofStore(err error) error {
	for _, answer := range []error{nil, store.ErrNotFound, store.ErrNoSpace, store.ErrBadBytes, store.ErrStale} {
		if errors.Is(err, answer) {
			return err
		}
	}
	return localError{err}
}

type localWriter struct{ w io.Writer }

func (l localWriter) Write(b []byte) (int, error) {
	n, err := l.w.Write(b)
	return n, ofStore(err)
}

func (t *transfers) freed() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.free
}

func (t *transfers) take(peer, dir string) (func(), error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := [2]string{peer, dir}
	switch {
	case t.peers[k]:
		return nil, errPeerBusy
	case t.count >= t.max:
		return nil, errAllBusy
	}
	t.peers[k] = true
	t.count++
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			delete(t.peers, k)
			t.count--
			close(t.free)
			t.free = make(chan struct{})
		})
	}, nil
}
