package web

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/prompts/promptstest"
	"github.com/wallter/a2p2/internal/remote"
)

func TestThePageAnswersAPromptHereAndAtAnotherComputer(t *testing.T) {
	t.Parallel()
	e := setup(t)
	here, p := promptstest.Board(t)
	e.web.board = here
	p.Ask(promptstest.Bash("p1", "make zq7private"))
	var st struct{ Prompts []prompts.Card }
	if c, b := e.do(t, "GET", "/api/state", nil, nil); c != 200 || json.Unmarshal(b, &st) != nil || len(st.Prompts) != 1 || st.Prompts[0].Text != "make zq7private" {
		t.Fatalf("state: %d %s", c, b)
	}
	yes := map[string]any{"id": st.Prompts[0].ID, "hash": st.Prompts[0].Hash, "verdict": "once"}
	for what, h := range map[string]func(*http.Request){"no Origin": nil, "another Origin": func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }} {
		if c, b := e.do(t, "POST", "/api/answer", yes, h); c < 400 {
			t.Errorf("%s: %d %s", what, c, b)
		}
	}
	if len(p.Answers()) != 0 {
		t.Fatal("answered without the page's Origin")
	}
	var out localapi.PromptAnswered
	for _, want := range []prompts.Outcome{prompts.Done, prompts.Already} {
		if c, b := e.do(t, "POST", "/api/answer", yes, origin); c != 200 || json.Unmarshal(b, &out) != nil || out.Outcome != want {
			t.Fatalf("answer: %d %s, want %s", c, b, want)
		}
	}
	log, err := e.s.Grants().Log(t.Context())
	if err != nil || len(log) != 1 || log[0].Computer != "this computer" || log[0].Result != remote.ResultAllowed || strings.Contains(log[0].About, "zq7private") {
		t.Fatalf("log %+v %v", log, err)
	}

	there, link := withOther(t, e, remote.See, remote.Approve)
	far, q := promptstest.Board(t)
	h := localapi.RemoteHost(there.s, "t", far)
	h.Rights = link.rights
	link.serve = remote.NewServe(h)
	q.Ask(promptstest.Bash("p2", "make there"))
	var list localapi.PromptsResp
	if c, b := e.do(t, "GET", "/api/remote/"+there.id+"/prompts", nil, nil); c != 200 || json.Unmarshal(b, &list) != nil || len(list.Prompts) != 1 {
		t.Fatalf("prompts there: %d %s", c, b)
	}
	no := map[string]any{"id": list.Prompts[0].ID, "hash": list.Prompts[0].Hash, "verdict": "deny"}
	if c, _ := e.do(t, "POST", "/api/remote/"+there.id+"/answer", no, nil); c < 400 {
		t.Error("there without the page's Origin")
	}
	if c, b := e.do(t, "POST", "/api/remote/"+there.id+"/answer", no, origin); c != 200 || !slices.Equal(q.Answers(), []string{"p2 deny"}) || len(p.Answers()) != 1 {
		t.Fatalf("answer there: %d %s, told %v", c, b, q.Answers())
	}
}

// starts is a program that tells when it is watched.
type starts struct{ ran chan struct{} }

func (starts) Harness() string { return "claude" }
func (s starts) Run(ctx context.Context, _ func([]prompts.Prompt)) error {
	close(s.ran)
	<-ctx.Done()
	return nil
}
func (starts) Answer(context.Context, string, prompts.Verdict) (prompts.Outcome, error) {
	return prompts.Gone, nil
}

func TestOnlyASignedInPageCountsAsInUse(t *testing.T) {
	t.Parallel()
	e := setup(t)
	ran := make(chan struct{})
	e.web.board = prompts.NewBoard(func() bool { return false }, starts{ran})
	go e.web.board.Run(t.Context())
	if c := e.stateWith(t, "wrong"); c == 200 {
		t.Fatal("a wrong session")
	}
	select {
	case <-ran:
		t.Fatal("a refused request counts as use")
	default:
	}
	e.do(t, "GET", "/api/state", nil, nil)
	<-ran
}
