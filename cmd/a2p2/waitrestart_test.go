package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type inboxStep struct {
	n int
	q localapi.InboxReq
	s *node.Surface
	h http.Handler
	w http.ResponseWriter
	r *http.Request
}

func inboxSteps(t *testing.T, step func(inboxStep) bool) *daemonForCLI {
	t.Helper()
	ready := make(chan struct{})
	var calls atomic.Int32
	var d *daemonForCLI
	d = newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"inbox" || r.URL.Path == localapi.Prefix+"inbox_wait" {
				<-ready
				body, err := io.ReadAll(r.Body)
				var q localapi.InboxReq
				if err != nil || json.Unmarshal(body, &q) != nil {
					t.Errorf("inbox request %q: %v", body, err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				if step(inboxStep{int(calls.Add(1)), q, d.s, h, w, r}) {
					return
				}
			}
			h.ServeHTTP(w, r)
		})
	})
	close(ready)
	return d
}

func (x inboxStep) wakeBob(t *testing.T) {
	t.Helper()
	alice, err := x.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err == nil {
		_, err = x.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "local", Text: "wake up", To: []string{x.q.Agent}})
	}
	if err != nil {
		t.Error(err)
	}
}

func TestLongInboxWaitRetriesTheDaemonsShutdown503(t *testing.T) {
	t.Parallel()
	d := inboxSteps(t, func(x inboxStep) bool {
		if x.n == 1 {
			ctx, stop := context.WithCancel(x.r.Context())
			stop()
			rec := httptest.NewRecorder()
			x.h.ServeHTTP(rec, x.r.WithContext(ctx))
			var refusal localapi.Refusal
			if rec.Code != http.StatusServiceUnavailable || json.Unmarshal(rec.Body.Bytes(), &refusal) != nil ||
				refusal.Code != node.ErrorUnavailable || !refusal.Retryable {
				t.Errorf("shutdown returned %d %s", rec.Code, rec.Body)
			}
			x.w.WriteHeader(rec.Code)
			x.w.Write(rec.Body.Bytes())
			return true
		}
		x.wakeBob(t)
		return false
	})
	d.pace = shortTurns(time.Second, time.Millisecond, time.Second)
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "3600")
	if err != nil || !strings.Contains(out, "wake up") {
		t.Fatalf("after shutdown: %q %v", out, err)
	}
}
