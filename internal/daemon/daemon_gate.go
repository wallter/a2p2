package daemon

// The request gate: the handlers of one run, the stopping answer, and
// the gate that counts handlers in flight and waits for them.

import (
	"context"
	"errors"
	"net/http"
	"sync"
)

// handlers serve the page and the local API for one run.
type handlers struct{ ui, api http.Handler }

var stopping = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "the a2p2 daemon is starting or stopping; try again", http.StatusServiceUnavailable)
})

// gate counts request handlers in flight. close waits for them and makes
// every later one fail, so that none touches the store after it closes.
type gate struct {
	ctx    context.Context // the run's: a request in flight ends with it
	hook   func(path string, enter bool)
	mu     sync.RWMutex
	closed bool
}

func (g *gate) enter() bool {
	g.mu.RLock()
	if g.closed {
		g.mu.RUnlock()
		return false
	}
	return true
}

func (g *gate) leave() { g.mu.RUnlock() }

func (g *gate) close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
}

func (g *gate) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.enter() {
			http.Error(w, "the a2p2 daemon is stopping", http.StatusServiceUnavailable)
			return
		}
		defer g.leave()
		if g.hook != nil {
			g.hook(r.URL.Path, true)
			defer g.hook(r.URL.Path, false)
		}
		if g.ctx != nil {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			defer context.AfterFunc(g.ctx, cancel)()
			r = r.WithContext(ctx)
		}
		h.ServeHTTP(w, r)
	})
}

// errStopping answers a peer while the daemon stops.
var errStopping = errors.New("the a2p2 daemon is stopping")
