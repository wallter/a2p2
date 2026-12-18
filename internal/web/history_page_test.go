package web

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestOlderHistoryPreservesLoadedMessagesAcrossPolls(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}

	type step struct {
		Tag         string `json:"tag"`
		Oldest      string `json:"oldest"`
		Count       int    `json:"count"`
		OlderHidden bool   `json:"olderHidden"`
	}
	parseNum := func(t *testing.T, s string) int {
		t.Helper()
		n, err := strconv.Atoi(strings.TrimPrefix(s, "msg-"))
		if err != nil {
			t.Fatalf("unexpected oldest message text %q: %v", s, err)
		}
		return n
	}

	for _, total := range []int{100, 101, 550, 600, 1000} {
		t.Run(fmt.Sprintf("n=%d", total), func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			room, err := e.s.CreateRoom(e.ctx, "hist")
			if err != nil {
				t.Fatal(err)
			}
			alice, err := e.s.Register(e.ctx, "test", "alice", "")
			if err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= total; i++ {
				if _, err := e.s.Send(e.ctx, node.SendInput{
					Agent: alice.ID,
					Room:  room.ID,
					Text:  fmt.Sprintf("msg-%d", i),
				}); err != nil {
					t.Fatalf("send %d: %v", i, err)
				}
			}

			cmd := exec.Command(nodeBin, "testdata/page_harness.js", "static/index.html", "static/app.js", e.srv.URL, "c="+e.ss.Code(), room.ID)
			cmd.Env = append(os.Environ(), `NEEDS_SPEC={"history":true,"clicks":12}`)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("page_harness failed: %v\n%s", err, out)
			}
			var res struct {
				Errors       []string `json:"errors"`
				HistorySteps []step   `json:"historySteps"`
			}
			if err := json.Unmarshal(out, &res); err != nil {
				t.Fatalf("decode harness output: %v\n%s", err, out)
			}
			if len(res.Errors) > 0 {
				t.Fatalf("harness errors: %v", res.Errors)
			}
			if len(res.HistorySteps) < 2 {
				t.Fatalf("expected history steps, got %+v", res.HistorySteps)
			}

			prevOldest := parseNum(t, res.HistorySteps[0].Oldest)
			prevHidden := res.HistorySteps[0].OlderHidden
			for _, st := range res.HistorySteps[1:] {
				cur := parseNum(t, st.Oldest)
				if cur > prevOldest {
					t.Fatalf("step %s jumped oldest message forward from msg-%d to msg-%d (steps=%+v)", st.Tag, prevOldest, cur, res.HistorySteps)
				}
				if st.OlderHidden && cur != 1 {
					t.Fatalf("step %s hid Older while oldest is msg-%d (want msg-1)", st.Tag, cur)
				}
				if prevHidden && !st.OlderHidden {
					t.Fatalf("step %s re-showed Older after it was hidden (steps=%+v)", st.Tag, res.HistorySteps)
				}
				prevOldest = cur
				prevHidden = st.OlderHidden
			}
			last := res.HistorySteps[len(res.HistorySteps)-1]
			if parseNum(t, last.Oldest) != 1 || last.Count != total || !last.OlderHidden {
				t.Fatalf("final state = %+v, want oldest=msg-1 count=%d olderHidden=true", last, total)
			}
		})
	}
}
