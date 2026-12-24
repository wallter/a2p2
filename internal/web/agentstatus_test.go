package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func TestStateReportsListeningAgentsInStatus(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice, err := e.s.Register(e.ctx, "test", "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Register(e.ctx, "test", "quiet", ""); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = e.s.WaitMail(waitCtx, alice.ID, "", node.WaitOpts{Signal: true, InboxOpts: node.InboxOpts{Wait: 10 * time.Second, Listen: node.ListenOpts{Kind: node.ListenWatch}}})
	}()
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		c, b := e.do(t, "GET", "/api/state", nil, nil)
		var st struct {
			Status struct {
				Agents []struct {
					Label     string `json:"label"`
					Listening bool   `json:"listening"`
				} `json:"agents"`
				Listeners map[string]node.Listener `json:"listeners"`
			} `json:"status"`
		}
		if c != 200 || json.Unmarshal(b, &st) != nil {
			t.Fatalf("/api/state: %d %s", c, b)
		}
		var aliceListening, quietListening bool
		for _, a := range st.Status.Agents {
			switch a.Label {
			case "alice":
				aliceListening = a.Listening
			case "quiet":
				quietListening = a.Listening
			}
		}
		if aliceListening && !quietListening {
			if l := st.Status.Listeners[alice.ID]; l.State != node.ListenerOpen || l.Kind != node.ListenWatch {
				t.Fatalf("the watcher: %+v", st.Status.Listeners)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("alice listening=%v quiet listening=%v", aliceListening, quietListening)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStateLeavesOutAgentsThatAreNotActiveAndCountsThem(t *testing.T) {
	t.Parallel()
	var behind atomic.Int64
	e, _ := fileSurface(t, node.MachineOpts{Now: func() time.Time { return time.Now().Add(-time.Duration(behind.Load())) }})
	e.web = &server{s: e.s, ss: e.ss}
	e.srv = httptest.NewServer(e.web.handler())
	t.Cleanup(e.srv.Close)
	behind.Store(int64(2 * node.IdleAfter))
	e.agent(t, "gone")
	behind.Store(0)

	c, b := e.do(t, "GET", "/api/state", nil, nil)
	var st struct {
		Omitted int `json:"agents_omitted"`
		Status  struct {
			Agents []struct {
				Label string `json:"label"`
			} `json:"agents"`
			Levels []struct {
				Agent string `json:"agent"`
			} `json:"levels"`
		} `json:"status"`
	}
	if c != 200 || json.Unmarshal(b, &st) != nil {
		t.Fatalf("/api/state: %d %s", c, b)
	}
	for _, a := range st.Status.Agents {
		if a.Label == "gone" {
			t.Errorf("lists an agent long gone: %s", b)
		}
	}
	for _, l := range st.Status.Levels {
		if strings.HasPrefix(l.Agent, "gone@") {
			t.Errorf("keeps its level: %+v", l)
		}
	}
	if st.Omitted != 1 {
		t.Fatalf("agents_omitted %d, want 1", st.Omitted)
	}
}
