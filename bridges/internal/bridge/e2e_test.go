package bridge

// The bridge end to end against a real a2p2 daemon (D95, BRIDGES C3), with
// the fake Slack only and nothing on the network. bridges/e2e-relay.sh
// builds the daemon from this repository, starts it in a throwaway home,
// reserves the relay label slack at a pseudo-terminal as a person would
// (a2p2 relay add slack, answering yes), and runs this test with the
// home and the binary in A2P2_E2E_HOME and A2P2_E2E_BIN. Without them it
// is skipped, so make bridges never needs the daemon.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/wallter/a2p2/bridges/internal/a2p2"
	"github.com/wallter/a2p2/bridges/internal/config"
	"github.com/wallter/a2p2/bridges/internal/fakes"
	"github.com/wallter/a2p2/bridges/internal/state"
)

// TestE2EAButtonAnswerReachesTheRealDaemonMarkedRelayedBySlack: an agent's
// ask_human-style question to the person reaches the fake Slack DM with
// its buttons, and a tap comes back to the asking agent as a reply from
// the relay, marked relayed by slack by the daemon from the reservation.
func TestE2EAButtonAnswerReachesTheRealDaemonMarkedRelayedBySlack(t *testing.T) {
	home, bin := os.Getenv("A2P2_E2E_HOME"), os.Getenv("A2P2_E2E_BIN")
	if home == "" || bin == "" {
		t.Skip("run bridges/e2e-relay.sh: it starts a real daemon with the relay label slack reserved")
	}
	a2 := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "A2P2_HOME="+home)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("a2p2 %s: %v: %s", strings.Join(args, " "), err, out)
		}
		return out
	}

	sl := fakes.NewSlack()
	defer sl.Close()
	st, err := state.Open(filepath.Join(t.TempDir(), "state.jsonl"), nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Slack: config.Slack{AppID: fakes.App, TeamID: fakes.Team, Owner: fakes.Owner},
		EnabledAt: time.Now().Add(-time.Minute)}
	e := New(Options{Config: cfg, Secrets: config.Secrets{BotToken: "xoxb-test", AppToken: "xapp-test"},
		State: st, A2P2: a2p2.New(home), APIURL: sl.APIURL(), Dialer: &websocket.Dialer{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Poll: 50 * time.Millisecond,
		RetryEvery: 50 * time.Millisecond, PostEvery: time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	var runErr error
	done := make(chan struct{}) // closed when Run returns, so any number may wait
	go func() { runErr = e.Run(ctx); close(done) }()
	defer func() { cancel(); <-done; st.Close() }()
	if !sl.WaitConnected(10 * time.Second) {
		select {
		case <-done:
			t.Fatalf("the bridge stopped: %v", runErr)
		default:
			t.Fatal("the bridge did not connect to Socket Mode")
		}
	}

	// An agent asks the person in local, with choices, as ask_human does.
	var sent struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(a2("send", "--as", "builder", "--to", "human", "--choice", "yes", "--choice", "no",
		"--json", "may I deploy?"), &sent); err != nil || sent.ID == "" {
		t.Fatalf("send: %+v %v", sent, err)
	}
	var post fakes.Msg
	eventually(t, "the question in the Slack DM", func() bool {
		for _, p := range sl.Posts() {
			if strings.Contains(string(p.Meta), sent.ID) {
				post = p
				return true
			}
		}
		return false
	})
	if !strings.Contains(string(post.Blocks), "may I deploy?") {
		t.Fatalf("the DM lacks the question: %s", post.Blocks)
	}
	bs := buttons(t, post.Blocks)
	if len(bs) != 2 {
		t.Fatalf("buttons %v", bs)
	}
	if err := sl.Tap("e2e1", fakes.App, fakes.Team, fakes.Owner, post.TS, bs[0]); err != nil {
		t.Fatal(err)
	}

	// The answer comes back to builder as a reply from the relay, marked by
	// the daemon; and the CLI writes the mark after its author.
	var reply struct {
		From      string `json:"from"`
		Parent    string `json:"parent"`
		Text      string `json:"text"`
		RelayedBy string `json:"relayed_by"`
		Here      bool   `json:"from_this_machine"`
	}
	eventually(t, "the relayed answer in builder's thread", func() bool {
		var th struct {
			Entries []json.RawMessage `json:"entries"`
		}
		if err := json.Unmarshal(a2("inbox", "--as", "builder", "--peek", "--thread", sent.ID, "--json"), &th); err != nil {
			t.Fatal(err)
		}
		for _, raw := range th.Entries {
			if json.Unmarshal(raw, &reply) == nil && reply.Parent == sent.ID {
				return true
			}
		}
		return false
	})
	if !strings.HasPrefix(reply.From, "slack@") || reply.RelayedBy != "slack" || !reply.Here || !strings.Contains(reply.Text, "yes") {
		t.Fatalf("the reply: %+v", reply)
	}
	if out := string(a2("inbox", "--as", "builder", "--peek", "--thread", sent.ID)); !strings.Contains(out, "relayed by slack") {
		t.Fatalf("the CLI does not mark the reply relayed by slack:\n%s", out)
	}
}
