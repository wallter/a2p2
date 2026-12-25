package remote

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type fake struct {
	rights map[string][]Right
	calls  []string // op, arguments and key
	lines  []Line
	now    time.Time
	result any
	err    error
	again  bool
}

var errTheirs = errors.New("no such room")

func (f *fake) serve() Serve {
	hs := map[string]Handler{}
	for _, op := range Ops {
		hs[op.Name] = func(_ context.Context, a Ask) (Done, error) {
			f.calls = append(f.calls, op.Name+" "+string(a.Args)+" "+a.Key)
			return Done{Result: f.result, About: "r_1", Again: f.again}, f.err
		}
	}
	return NewServe(Host{Handlers: hs, Now: func() time.Time { return f.now },
		Rights:  func(_ context.Context, from string) ([]Right, error) { return f.rights[from], nil },
		Refusal: func(err error) (string, bool) { return err.Error(), errors.Is(err, errTheirs) },
		Note:    func(_ context.Context, l Line) error { f.lines = append(f.lines, l); return nil }})
}

func newFake() *fake {
	return &fake{now: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), result: "x", rights: map[string][]Right{
		"reader": {See}, "writer": {See, Write}, "approver": {See, Approve}, "later": {"admin"}}}
}

func TestEveryRefusalForWantOfARightIsTheSamePlainOne(t *testing.T) {
	t.Parallel()
	f := newFake()
	serve := f.serve()
	for _, c := range []struct{ from, op string }{
		{"stranger", "status"}, {"stranger", "send"}, {"stranger", "confirm"}, {"", "status"},
		{"reader", "send"}, {"reader", "ack"}, {"reader", "prompts"}, {"writer", "prompts"}, {"writer", "answer"},
		{"approver", "send"}, {"later", "prompts"}, {"later", "status"}, {"later", "send"},
	} {
		if r := serve(t.Context(), c.from, Request{Op: c.op, Key: "k"}); r.Code != CodeNotAllowed || r.Error != "not allowed" || r.Result != nil {
			t.Errorf("%s asks %s: %+v", c.from, c.op, r)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("done all the same: %v", f.calls)
	}
}

func TestOnlyTheListedOperationsAndFieldsAreTaken(t *testing.T) {
	t.Parallel()
	f := newFake()
	serve := f.serve()
	for _, op := range []string{"confirm", "room/files", "allow/remote", "allow/stop", "Status", "status ", ""} {
		if r := serve(t.Context(), "writer", Request{Op: op, Key: "k"}); r.Code != CodeUnknownOp {
			t.Errorf("operation %q: %+v", op, r)
		}
	}
	for op, args := range map[string]string{
		"send": `{"text":"x","agent":"bob"}`, "history": `{"agent":"bob"}`, "thread": `{"id":"1","max_bytes":9}`, "status": `{"open_files":true}`,
		"search": `{"Match":"x"}`, "ack": `[]`, "rooms": `"x"`,
	} {
		if r := serve(t.Context(), "writer", Request{Op: op, Args: json.RawMessage(args), Key: "k"}); r.Code != CodeBadRequest {
			t.Errorf("%s %s: %+v", op, args, r)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("done all the same: %v", f.calls)
	}
	for _, args := range []string{"", "null", "{}"} {
		if r := serve(t.Context(), "reader", Request{Op: "rooms", Args: json.RawMessage(args)}); r.Code != "" {
			t.Errorf("arguments %q: %+v", args, r)
		}
	}
}

func TestEveryOperationHasARightAndNoneIsADecisionOfThePage(t *testing.T) {
	t.Parallel()
	for i, op := range Ops {
		if op.Needs != See && op.Needs != Write && op.Needs != Approve || op.Needs == Write && !op.Acts || op.Needs == See && op.Acts {
			t.Errorf("%s needs %q, acts %v", op.Name, op.Needs, op.Acts)
		}
		for _, no := range []string{"confirm", "file", "dismiss", "allow", "permission", "net", "invite", "join", "seen", "ui", "stop"} {
			if strings.Contains(op.Name, no) {
				t.Errorf("%s stays with the person at this computer", op.Name)
			}
		}
		for _, no := range []string{"agent", "files", "names", "replaces", "choices", "allow_secret", "client_ref"} {
			if slices.Contains(strings.Fields(op.Fields), no) {
				t.Errorf("%s takes %s", op.Name, no)
			}
		}
		if at, ok := Find(op.Name); !ok || at != Ops[i] {
			t.Errorf("%s is listed twice", op.Name)
		}
	}
}

func TestAWriteNeedsAKeyAndEachComputerHasItsOwn(t *testing.T) {
	t.Parallel()
	f := newFake()
	f.rights["second"] = []Right{See, Write}
	serve := f.serve()
	for _, key := range []string{"", strings.Repeat("k", MaxKey+1)} {
		if r := serve(t.Context(), "writer", Request{Op: "send", Key: key}); r.Code != CodeBadRequest {
			t.Errorf("a key of %d bytes: %+v", len(key), r)
		}
	}
	serve(t.Context(), "writer", Request{Op: "send", Key: "k"})
	serve(t.Context(), "second", Request{Op: "send", Key: "k"})
	serve(t.Context(), "writer", Request{Op: "status", Key: "k"})
	if want := []string{"send {} writer k", "send {} second k", "status {} "}; !slices.Equal(f.calls, want) {
		t.Fatalf("%q", f.calls)
	}
}

func TestARequestAndAnAnswerHaveASizeLimit(t *testing.T) {
	t.Parallel()
	f := newFake()
	f.result = strings.Repeat("x", MaxResult)
	serve := f.serve()
	if r := serve(t.Context(), "reader", Request{Op: "sessions"}); r.Code != CodeTooBig || r.Result != nil {
		t.Errorf("a big answer: %s", r.Code)
	}
	big := json.RawMessage(`{"text":"` + strings.Repeat("x", MaxArgs) + `"}`)
	if r := serve(t.Context(), "writer", Request{Op: "send", Args: big, Key: "k"}); r.Code != CodeTooBig || len(f.calls) != 1 {
		t.Errorf("a big request: %s, %d calls", r.Code, len(f.calls))
	}
}

func TestAFaultOfThisComputerIsNotToldInDetail(t *testing.T) {
	t.Parallel()
	f := newFake()
	serve := f.serve()
	f.err = errors.New("open /home/someone/a2p2.db: no")
	if r := serve(t.Context(), "reader", Request{Op: "rooms"}); r.Code != CodeFailed || strings.Contains(r.Error, "/home") {
		t.Errorf("%+v", r)
	}
	f.err = errTheirs
	if r := serve(t.Context(), "reader", Request{Op: "rooms"}); r.Code != CodeBadRequest || r.Error != "no such room" {
		t.Errorf("%+v", r)
	}
}

func TestTheLogHasEachWriteAndAnythingElseOnceADay(t *testing.T) {
	t.Parallel()
	f := newFake()
	serve := f.serve()
	secret := json.RawMessage(`{"text":"do not log me"}`)
	ask := func(from, op string) {
		serve(t.Context(), from, Request{Op: op, Args: map[bool]json.RawMessage{true: secret}[op == "send"], Key: "k"})
	}
	for range 3 {
		ask("writer", "history")
		ask("writer", "send")
		ask("stranger", "send")
		ask("stranger", "x\x1b[2Jy")
	}
	f.again = true
	ask("writer", "send")
	want := []Line{{"writer", "history", "r_1", ResultOK}, {"writer", "send", "r_1", ResultOK}, {"stranger", "send", "", CodeNotAllowed},
		{"stranger", "unknown", "", CodeNotAllowed}, {"writer", "send", "r_1", ResultOK}, {"writer", "send", "r_1", ResultOK},
		{"writer", "send", "r_1", ResultRepeated}}
	if !slices.Equal(f.lines, want) {
		t.Fatalf("%q", f.lines)
	}
	f.now = f.now.Add(24 * time.Hour)
	ask("writer", "history")
	if len(f.lines) != len(want)+1 {
		t.Fatal("nothing is noted the next day")
	}
}

// A computer finds out with status whether it may ask at all, so every computer
// of a shared room would fill the log with it.
func TestAskingWhetherItIsAllowedLeavesNoLine(t *testing.T) {
	t.Parallel()
	f := newFake()
	serve := f.serve()
	for _, op := range []string{"status", "history"} {
		serve(t.Context(), "stranger", Request{Op: op})
	}
	if want := []Line{{"stranger", "history", "", CodeNotAllowed}}; !slices.Equal(f.lines, want) {
		t.Fatalf("log %+v, want %+v", f.lines, want)
	}
}
