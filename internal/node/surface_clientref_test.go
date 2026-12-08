package node

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// messages is how many entries the local room holds, as agent's history shows them.
func (e *surfEnv) messages(agent string) int {
	e.t.Helper()
	es, err := e.s.History(context.Background(), agent, LocalLabel, "", 200)
	if err != nil {
		e.t.Fatal(err)
	}
	return len(es)
}

// TestSendClientRefRetryPostsOnce: a send repeated with the same
// client_ref and request, as after an answer lost on the way back, returns
// the first message with Already and writes no second one; the same holds
// for a reply, a replace and a withdraw, each under its own key (D90).
// Requirements: D3
func TestSendClientRefRetryPostsOnce(t *testing.T) {
	e := newSurf(t)
	a := e.agent("bot")
	in := SendInput{Agent: a, Text: "hello", ClientRef: "slack:T1:C1:1.0:answer"}
	first := e.send(in)
	if first.Already {
		t.Fatal("the first send says already")
	}
	again := e.send(in)
	if !again.Already || again.ID != first.ID || again.Room != first.Room || !again.Created.Equal(first.Created) {
		t.Fatalf("repeat: %+v, first %+v", again, first)
	}
	if n := e.messages(a); n != 1 {
		t.Fatalf("%d messages after a repeated send", n)
	}
	// A short id is the same request as the full one.
	reply := SendInput{Agent: a, Text: "re", ReplyTo: ShortID(first.ID), ClientRef: "r1"}
	r1 := e.send(reply)
	reply.ReplyTo = first.ID
	if r2 := e.send(reply); !r2.Already || r2.ID != r1.ID {
		t.Fatalf("repeated reply: %+v", r2)
	}
	rep := SendInput{Agent: a, Text: "hello, edited", Replaces: first.ID, ClientRef: "e1"}
	p1 := e.send(rep)
	if p2 := e.send(rep); !p2.Already || p2.ID != p1.ID {
		t.Fatalf("repeated replace: %+v", p2)
	}
	wd := SendInput{Agent: a, Replaces: r1.ID, ClientRef: "w1"}
	w1 := e.send(wd)
	wd.Text = " " // blank text withdraws too: the same request
	if w2 := e.send(wd); !w2.Already || w2.ID != w1.ID {
		t.Fatalf("repeated withdraw: %+v", w2)
	}
	// A thread reply repeated after another agent posted in the thread
	// is the same request: the key names the thread, not its posters.
	b, c := e.agent("b"), e.agent("c")
	q := e.send(SendInput{Agent: b, Text: "question"})
	e.send(SendInput{Agent: c, Text: "me too", ReplyTo: q.ID})
	th := SendInput{Agent: a, Text: "answer", ReplyTo: q.ID, Thread: true, ClientRef: "t1"}
	t1 := e.send(th)
	e.send(SendInput{Agent: e.agent("d"), Text: "and me", ReplyTo: t1.ID}) // a new poster
	if t2 := e.send(th); !t2.Already || t2.ID != t1.ID {
		t.Fatalf("repeated thread reply: %+v", t2)
	}
	// Addressees written another way, repeated, are the same request.
	h1 := e.send(SendInput{Agent: a, Text: "for you", To: []string{"human", e.s.HumanID()}, ClientRef: "h1"})
	if h2 := e.send(SendInput{Agent: a, Text: "for you", To: []string{e.s.HumanID()}, ClientRef: "h1"}); !h2.Already || h2.ID != h1.ID {
		t.Fatalf("the same addressee written twice: %+v", h2)
	}
	// Without a key, the same text is a new message each time.
	plain := e.send(SendInput{Agent: a, Text: "hello"})
	if plain.Already || plain.ID == first.ID {
		t.Fatalf("a send without a key: %+v", plain)
	}
}

// TestSendClientRefWithOtherTextIsRefused: the same key with a different
// request (other text, other parent, a withdraw for a replace) is refused
// as invalid_request and writes nothing; the same key from another agent
// is that agent's own (D90).
// Requirements: D3
func TestSendClientRefWithOtherTextIsRefused(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("bot"), e.agent("other")
	first := e.send(SendInput{Agent: a, Text: "hello", ClientRef: "k"})
	for _, in := range []SendInput{
		{Agent: a, Text: "hello!", ClientRef: "k"},
		{Agent: a, Text: "hello", ReplyTo: first.ID, ClientRef: "k"},
		{Agent: a, Text: "hello", AskHandled: true, ClientRef: "k"},
		{Agent: a, Replaces: first.ID, ClientRef: "k"},
	} {
		_, err := e.s.Send(context.Background(), in)
		var ue *UserError
		if !errors.As(err, &ue) || ue.CodeOf() != ErrorInvalid || !strings.Contains(ue.Msg, "client_ref is already used") {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	if n := e.messages(a); n != 1 {
		t.Fatalf("%d messages after refused repeats", n)
	}
	// Choices split differently are another request.
	e.send(SendInput{Agent: a, Text: "pick", Choices: []string{"ab", "c"}, ClientRef: "ch"})
	if _, err := e.s.Send(context.Background(), SendInput{Agent: a, Text: "pick", Choices: []string{"a", "bc"}, ClientRef: "ch"}); err == nil {
		t.Fatal("other choices under the key were taken")
	}
	if s := e.send(SendInput{Agent: b, Text: "other text", ClientRef: "k"}); s.Already {
		t.Fatal("another agent's key matched")
	}
	for _, bad := range []string{strings.Repeat("x", MaxClientRef+1), "tab\there", "é"} {
		if _, err := e.s.Send(context.Background(), SendInput{Agent: a, Text: "x", ClientRef: bad}); err == nil {
			t.Fatalf("client_ref %q taken", bad)
		}
	}
}

// TestSendClientRefConcurrentDuplicatePostsOnce: the same keyed send made
// by several callers at once writes one message; every caller gets its id
// and exactly one is not Already (D90).
// Requirements: D3
func TestSendClientRefConcurrentDuplicatePostsOnce(t *testing.T) {
	e := newSurf(t)
	a := e.agent("bot")
	const n = 8
	var wg sync.WaitGroup
	var fresh atomic.Int32
	ids := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := e.s.Send(context.Background(), SendInput{Agent: a, Text: "once", ClientRef: "dup"})
			ids[i], errs[i] = s.ID, err
			if err == nil && !s.Already {
				fresh.Add(1)
			}
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil || ids[i] != ids[0] {
			t.Fatalf("caller %d: %q %v (first %q)", i, ids[i], errs[i], ids[0])
		}
	}
	if fresh.Load() != 1 || e.messages(a) != 1 {
		t.Fatalf("%d fresh answers, %d messages", fresh.Load(), e.messages(a))
	}
}

// TestSendClientRefSurvivesRestartAndExpires: a key is kept across a
// daemon restart, so a retry after one still returns the first message,
// and the pruning pass removes it once it is 30 days old (D90).
// Requirements: D1, D3
func TestSendClientRefSurvivesRestartAndExpires(t *testing.T) {
	at := time.Now()
	e := newSurf(t)
	e.now = func() time.Time { return at }
	e.restart()
	a := e.agent("bot")
	in := SendInput{Agent: a, Text: "hello", ClientRef: "k"}
	first := e.send(in)
	e.restart()
	if again := e.send(in); !again.Already || again.ID != first.ID {
		t.Fatalf("after a restart: %+v", again)
	}
	at = at.Add(29 * 24 * time.Hour)
	if err := e.s.m.Prune(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again := e.send(in); !again.Already {
		t.Fatal("the key was gone before 30 days")
	}
	at = at.Add(2 * 24 * time.Hour)
	if err := e.s.m.Prune(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again := e.send(in); again.Already {
		t.Fatal("the key outlived 30 days")
	}
}

// TestSendClientRefInARoomLeftSinceIsRefused: a repeat after its room was
// left returns no earlier send, as a new send there is refused (D90).
// Requirements: D3
func TestSendClientRefInARoomLeftSinceIsRefused(t *testing.T) {
	e := newSurf(t)
	a := e.agent("bot")
	ctx := context.Background()
	r, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	in := SendInput{Agent: a, Room: r.ID, Text: "hello", ClientRef: "k"}
	e.send(in)
	if err := e.s.Leave(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if s, err := e.s.Send(ctx, in); err == nil {
		t.Fatalf("a repeat in a room left: %+v", s)
	}
}
