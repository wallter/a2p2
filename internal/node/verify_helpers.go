// The signatures of one page or offer checked side by side.

package node

import (
	"runtime"
	"sync"
)

// verifyHelpers lends goroutines to those who check signatures. Nobody waits
// for one: who gets none checks the signature itself. The zero value lends none.
type verifyHelpers struct {
	most, each int // in all, and for the data of one peer

	mu   sync.Mutex
	busy int
	by   map[string]int
}

// newVerifyHelpers leaves a processor free, and half of them if one peer sends.
func newVerifyHelpers() *verifyHelpers {
	n := runtime.GOMAXPROCS(0) - 1
	return &verifyHelpers{most: n, each: n / 2}
}

func (w *verifyHelpers) take(peer string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy >= w.most || w.by[peer] >= w.each {
		return false
	}
	if w.by == nil {
		w.by = map[string]int{}
	}
	w.busy++
	w.by[peer]++
	return true
}

func (w *verifyHelpers) give(peer string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy--
	if w.by[peer]--; w.by[peer] == 0 {
		delete(w.by, peer)
	}
}

// run does the jobs for data of the peer and returns when all it started are
// done. before runs ahead of each, in their order and never two at once; its
// first error ends the run.
func (w *verifyHelpers) run(peer string, jobs []func(), before func() error) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, job := range jobs {
		if err := before(); err != nil {
			return err
		}
		if !w.take(peer) {
			job()
			continue
		}
		wg.Go(func() {
			defer w.give(peer)
			job()
		})
	}
	return nil
}
