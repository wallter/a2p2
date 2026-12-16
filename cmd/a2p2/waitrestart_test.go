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

// inboxSteps runs step before each inbox call, after registration.
// A step that answers the request itself returns true.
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

// Requirements: A1
func TestLongInboxWaitRetriesTheDaemonsShutdown503(t *testing.T) {
	shortTurns(t, time.Second, time.Millisecond, time.Second)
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
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "3600")
	if err != nil || !strings.Contains(out, "wake up") {
		t.Fatalf("after shutdown: %q %v", out, err)
	}
}

// Requirements: U2, A1
func TestLongInboxWaitReportsTheLevelOnce(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			shortTurns(t, time.Millisecond, time.Millisecond, time.Second)
			d := inboxSteps(t, func(x inboxStep) bool {
				if x.n == 1 && (x.q.Level != "addressed" || x.q.WaitMS != 0) || x.n > 1 && x.q.Level != "" {
					t.Errorf("call %d: %+v", x.n, x.q)
				}
				if x.n == 3 {
					x.wakeBob(t)
				}
				return false
			})
			args := []string{"--as", "bob", "--room", "local", "--level", "addressed", "--peek", "--wait", "3600"}
			if format == "json" {
				args = append(args, "--json")
			}
			out, _, err := d.run(t, false, "", "inbox", args...)
			if err != nil || !strings.Contains(out, "wake up") {
				t.Fatalf("%q %v", out, err)
			}
			if format == "json" {
				var res localapi.InboxResp
				if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Levels) != 1 ||
					res.Levels[0].Level != "addressed" || res.Levels[0].RoomLabel != "local" {
					t.Fatalf("levels in %s: %v", out, err)
				}
			} else if strings.Count(out, "level addressed in local") != 1 {
				t.Fatalf("level in %q", out)
			}
		})
	}
}

// A newer daemon can add fields without changing the API version (D111).
// Requirements: U2, A1
func TestLongInboxWaitPreservesNewDaemonFields(t *testing.T) {
	const levels = `[{"room":"r","level":"addressed","future":true}]`
	const entries = `[{"text":"<build> & test","future":{"seq":9007199254740993}}]`
	d := inboxSteps(t, func(x inboxStep) bool {
		switch x.n {
		case 1:
			io.WriteString(x.w, `{"levels":`+levels+`,"stale":true,"entries":[]}`)
		case 2:
			io.WriteString(x.w, `{"entries":`+entries+`,"future":null,"levels":[]}`)
		default:
			t.Errorf("unexpected call %d", x.n)
			x.w.WriteHeader(http.StatusBadRequest)
		}
		return true
	})
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--level", "addressed", "--wait", "3600", "--peek", "--json")
	var page map[string]json.RawMessage
	if decode := json.Unmarshal([]byte(out), &page); err != nil || decode != nil ||
		string(page["levels"]) != levels || string(page["entries"]) != entries ||
		string(page["future"]) != "null" || len(page) != 3 {
		t.Fatalf("merged page %q: err=%v decode=%v", out, err, decode)
	}
}

func TestEmptyLevelChangeKeepsAnExplicitEmptyList(t *testing.T) {
	change := inboxLevelChange{Levels: json.RawMessage("[]")}
	raw, err := change.merge([]byte(`{"entries":[]}`))
	if err != nil || !bytes.Contains(raw, []byte(`"levels":[]`)) {
		t.Fatalf("empty levels: %q %v", raw, err)
	}
	if _, err := change.merge([]byte("null")); err == nil {
		t.Fatal("accepted null as an inbox page")
	}
}

// Requirements: U2
func TestLongInboxWaitNeverReplaysALostLevelChange(t *testing.T) {
	shortTurns(t, time.Millisecond, time.Millisecond, time.Second)
	d := inboxSteps(t, func(x inboxStep) bool {
		if x.n != 1 {
			t.Errorf("repeated after a lost answer: %+v", x.q)
			x.w.WriteHeader(http.StatusBadRequest)
			return true
		}
		rec := httptest.NewRecorder()
		x.h.ServeHTTP(rec, x.r)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"level":"none"`) {
			t.Errorf("did not set none: %s", rec.Body)
		}
		if _, err := x.s.Levels(x.r.Context(), x.q.Agent, x.q.Room, "all"); err != nil {
			t.Error(err)
		}
		panic(http.ErrAbortHandler)
	})
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "local", "--level", "none", "--wait", "3600"); err == nil {
		t.Fatal("the change was not confirmed")
	}
}
