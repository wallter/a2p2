package web

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestOlderHistoryPreservesLoadedMessagesAcrossPolls(t *testing.T) {
	t.Parallel()
	needNode(t)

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

	e := setup(t)
	room, err := e.s.CreateRoom(e.ctx, "hist")
	if err != nil {
		t.Fatal(err)
	}
	alice, err := e.s.Register(e.ctx, "test", "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	sent := 0
	for _, total := range []int{100, 101, 550, 600, 1000} {
		for sent < total {
			sent++
			if _, err := e.s.Send(e.ctx, node.SendInput{
				Agent: alice.ID,
				Room:  room.ID,
				Text:  fmt.Sprintf("msg-%d", sent),
			}); err != nil {
				t.Fatalf("send %d: %v", sent, err)
			}
		}
		t.Run(fmt.Sprintf("n=%d", total), func(t *testing.T) {
			cmd := pageCmd(t, "visit", e.srv.URL, "c="+e.ss.Code(), room.ID)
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

func TestHistorySearchFindsOldMessagesOfEveryRoom(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	room, err := e.s.CreateRoom(e.ctx, "ops")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []node.SendInput{{Text: "the Pelican lock"}, {Room: room.ID, Text: "a pelican again"}, {Room: room.ID, Text: "something else"}} {
		in.Agent = alice
		if _, err := e.s.Send(e.ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	writes := e.st.Changes()
	for query, want := range map[string]string{
		"match=PELICAN":              "the Pelican lock|a pelican again",
		"match=pelican&limit=1":      "a pelican again",
		"match=pelican&room=local":   "the Pelican lock",
		"match=" + "nothing+like+it": "",
	} {
		c, b := e.do(t, "GET", "/api/search?"+query, nil, nil)
		var h struct{ Entries []localapi.Entry }
		if c != 200 || json.Unmarshal(b, &h) != nil {
			t.Fatalf("%s: %d %s", query, c, b)
		}
		var texts []string
		for _, m := range h.Entries {
			texts = append(texts, m.Text)
		}
		if got := strings.Join(texts, "|"); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	if e.st.Changes() != writes {
		t.Error("a search wrote to the store")
	}
}
