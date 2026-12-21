package daemon

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

type handlers struct{ ui, api http.Handler }

var stopping = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "the a2p2 daemon is starting or stopping; try again", http.StatusServiceUnavailable)
})

type gate struct {
	ctx    context.Context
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
			rc := http.NewResponseController(w)
			done := make(chan struct{})
			stop := context.AfterFunc(g.ctx, func() {
				defer close(done)
				cancel()
				_ = rc.SetWriteDeadline(time.Now().Add(time.Second))
			})
			defer func() {
				if !stop() {
					<-done
					_ = rc.Flush()
					_ = rc.SetWriteDeadline(time.Time{})
				}
			}()
			r = r.WithContext(ctx)
		}
		h.ServeHTTP(w, r)
	})
}

var errStopping = errors.New("the a2p2 daemon is stopping")
