package web

import (
	"context"
	"encoding/json"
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
		_, _ = e.s.Inbox(waitCtx, alice.ID, "", node.InboxOpts{Wait: 10 * time.Second})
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
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("alice listening=%v quiet listening=%v", aliceListening, quietListening)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
