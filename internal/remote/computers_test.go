package remote

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// farAway is a Link to computers that do what the test says.
type farAway struct {
	mu      sync.Mutex
	answer  map[string]func(Request) (Reply, error)
	takes   time.Duration
	calls   int
	now     int
	most    int
	lastKey string
}

func (f *farAway) Call(ctx context.Context, id string, q Request) (Reply, error) {
	f.mu.Lock()
	f.calls, f.now, f.lastKey = f.calls+1, f.now+1, q.Key
	f.most = max(f.most, f.now)
	do, takes := f.answer[id], f.takes
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.now--; f.mu.Unlock() }()
	if do == nil { // it is off
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
		}
		return Reply{}, ErrUnreachable
	}
	time.Sleep(takes)
	return do(q)
}

func (f *farAway) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.calls
	f.calls = 0
	return n
}

func says(may string) func(Request) (Reply, error) {
	return func(Request) (Reply, error) { return Reply{Result: []byte(`{"may":[` + may + `]}`)}, nil }
}
func refuses(Request) (Reply, error) { return Reply{Code: CodeNotAllowed, Error: "no"}, nil }
func tooOld(Request) (Reply, error)  { return Reply{}, ErrTooOld }

func fullID(c string) string { return strings.Repeat(c, 64) }

func states(cs []Computer) string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.Name+" "+c.State)
	}
	return strings.Join(out, ", ")
}

func TestTheOtherComputersAreAskedOnlyWhenSomebodyLooks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		link := &farAway{answer: map[string]func(Request) (Reply, error){
			fullID("a"): refuses, fullID("b"): says(`"see","write"`), fullID("c"): tooOld,
		}}
		known := []Known{{fullID("a"), "anna"}, {fullID("b"), "berta"}, {fullID("c"), "cora"}, {fullID("d"), "dora"}}
		c := NewComputers(t.Context(), fullID("f"), link, func() []Known { return known })
		time.Sleep(time.Hour)
		if n := link.asked(); n != 0 {
			t.Fatalf("%d questions while nobody looked", n)
		}
		start := time.Now()
		if got := states(c.List(t.Context(), false)); got != "berta ready, dora asking, cora too_old, anna not_allowed" {
			t.Fatalf("first look: %s", got)
		}
		if d := time.Since(start); d > lookWait {
			t.Fatalf("one computer that is off held the look up for %v", d)
		}
		time.Sleep(3 * time.Second)
		cs := c.List(t.Context(), false)
		if got := states(cs); got != "berta ready, dora not_reachable, cora too_old, anna not_allowed" {
			t.Fatalf("second look: %s", got)
		}
		if w := cs[3].Why; !strings.Contains(w, "a2p2 allow remote --computer "+fullID("f")) {
			t.Errorf("not allowed: %s", w)
		}
		if w := cs[1].Why; !strings.Contains(w, "switched off") || !strings.Contains(w, "only connects out") {
			t.Errorf("not reachable: %s", w)
		}
		if n := link.asked(); n != 4 {
			t.Fatalf("%d questions, want one for each", n)
		}
		// A look every second for 9 minutes: the refusals are remembered.
		since := cs[1].Since
		for range 9 * 60 {
			cs = c.List(t.Context(), false)
			time.Sleep(time.Second)
		}
		if !cs[1].Since.Equal(since) {
			t.Error("since moved although nothing changed")
		}
		link.mu.Lock()
		link.answer[fullID("a")] = says(`"see"`)
		link.mu.Unlock()
		if n := link.asked(); n > 2*10 {
			t.Fatalf("%d questions in 9 minutes of looking", n)
		}
		if got := states(c.List(t.Context(), true)); !strings.HasPrefix(got, "anna ready, berta ready") {
			t.Fatalf("asked again by the person: %s", got)
		}
		known = known[:1]
		if got := states(c.List(t.Context(), false)); got != "anna ready" {
			t.Fatalf("after the shared rooms ended: %s", got)
		}
		time.Sleep(time.Minute)
	})
}

func TestFiftyComputersMostlyOffAreAskedAFewAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		link := &farAway{answer: map[string]func(Request) (Reply, error){}}
		var known []Known
		for i := range 50 {
			id := fmt.Sprintf("%064d", i)
			known = append(known, Known{id, fmt.Sprintf("m%02d", i)})
			if i%10 == 9 {
				link.answer[id] = says(`"see"`)
			}
		}
		c := NewComputers(t.Context(), "", link, func() []Known { return known })
		for range 12 {
			c.List(t.Context(), false)
			time.Sleep(time.Second)
		}
		time.Sleep(10 * time.Second)
		if link.most > askAtOnce || link.calls != 50 {
			t.Fatalf("%d calls, %d at once", link.calls, link.most)
		}
		if got := states(c.List(t.Context(), false)); !strings.HasPrefix(got, "m09 ready, m19 ready, m29 ready, m39 ready, m49 ready, m00 not_reachable") {
			t.Fatal(got)
		}
		time.Sleep(time.Minute)
	})
}

func TestEachUseSaysWhetherAComputerCanStillBeControlled(t *testing.T) {
	id := fullID("a")
	var do func(Request) (Reply, error)
	link := &farAway{answer: map[string]func(Request) (Reply, error){id: func(q Request) (Reply, error) { return do(q) }}}
	c := NewComputers(t.Context(), fullID("f"), link, func() []Known { return []Known{{id, "an\u202ena"}, {fullID("b"), "bob"}, {fullID("c"), "BOB"}} })
	state := func() string {
		k := c.computer(Known{ID: id})
		return fmt.Sprint(k.State, k.May)
	}
	ask := func(op string) string {
		_, err := c.Ask(t.Context(), id, Request{Op: op, Key: "k"})
		var no *Refused
		if err == nil {
			return "done"
		}
		if !errors.As(err, &no) || strings.Contains(no.Msg, "\u202e") {
			t.Fatalf("%s: %v", op, err)
		}
		return no.Code
	}
	for _, s := range []struct {
		do              func(Request) (Reply, error)
		op, code, state string
	}{
		{says(`"see","write"`), "status", "done", "ready[see write]"},
		{refuses, "send", CodeNotAllowed, "ready[see]"},
		{func(Request) (Reply, error) { return Reply{}, ErrBusy }, "history", CodeBusy, "ready[see]"},
		{func(Request) (Reply, error) { return Reply{}, fmt.Errorf("%w: %w", ErrSlow, ErrUnreachable) }, "history", CodeBusy, "ready[see]"},
		{func(Request) (Reply, error) { return Reply{Code: CodeBadRequest, Error: "x"}, nil }, "send", CodeBadRequest, "ready[see]"},
		{func(Request) (Reply, error) { return Reply{Code: CodeFailed, Error: "x"}, nil }, "status", CodeFailed, "ready[see]"},
		{says(``), "status", "done", "ready[see]"},
		{func(Request) (Reply, error) { return Reply{Result: []byte(`"x"`)}, nil }, "status", "done", "ready[see]"},
		{func(Request) (Reply, error) { return Reply{Code: "\x1b[2J", Error: "x"}, nil }, "history", CodeFailed, "ready[see]"},
		{refuses, "history", CodeNotAllowed, "not_allowed[]"},
		{func(Request) (Reply, error) { return Reply{Code: CodeFailed, Error: "x"}, nil }, "status", CodeFailed, "not_allowed[]"},
		{tooOld, "status", StateTooOld, "too_old[]"},
		{func(Request) (Reply, error) { return Reply{}, ErrUnreachable }, "send", StateUnreachable, "not_reachable[]"},
	} {
		do = s.do
		if got := ask(s.op); got != s.code || state() != s.state {
			t.Errorf("%s: %s, then %s; want %s, %s", s.op, got, state(), s.code, s.state)
		}
	}
	var none *Computers
	if _, err := none.Ask(t.Context(), id, Request{Op: "status"}); err == nil || none.List(t.Context(), false) != nil {
		t.Error("no computers: something was found")
	}
}

// A refused write says nothing of the right to read.
func TestARefusedWriteIsNoSignThatReadingIsAllowed(t *testing.T) {
	id := fullID("a")
	link := &farAway{answer: map[string]func(Request) (Reply, error){id: refuses}}
	for _, op := range []string{"send", "answer"} {
		c := NewComputers(t.Context(), fullID("f"), link, func() []Known { return []Known{{id, "anna"}} })
		for _, before := range []string{StateAsking, StateNotAllowed} {
			if before != StateAsking {
				c.learn(id, before, nil)
			}
			_, err := c.Ask(t.Context(), id, Request{Op: op, Key: "k"})
			if err == nil || strings.Contains(err.Error(), "read") || !strings.HasPrefix(err.Error(), "anna does not let this computer ") ||
				!strings.Contains(err.Error(), "a2p2 allow remote ") || !strings.HasSuffix(err.Error(), "--computer "+fullID("f")) {
				t.Errorf("%s: %v", op, err)
			}
			if k := c.computer(Known{ID: id}); k.State != before || k.May != nil {
				t.Errorf("%s refused: %s became %s %v", op, before, k.State, k.May)
			}
		}
	}
}

func TestTwoRightsThatAreRefusedAtOnceAreBothGone(t *testing.T) {
	id := fullID("a")
	c := NewComputers(t.Context(), fullID("f"), nil, func() []Known { return nil })
	for range 5000 {
		c.learn(id, StateReady, []Right{See, Write, Approve})
		var ready atomic.Int32
		var wg sync.WaitGroup
		for _, right := range []Right{Write, Approve} {
			wg.Go(func() {
				for ready.Add(1); ready.Load() < 2; { // both begin at the same moment
					runtime.Gosched()
				}
				c.lose(id, right)
			})
		}
		wg.Wait()
		if k := c.computer(Known{ID: id}); fmt.Sprint(k.State, k.May) != "ready[see]" {
			t.Fatalf("%s %v", k.State, k.May)
		}
	}
}

func TestANameNeverStandsForAnID(t *testing.T) {
	a, b := fullID("a"), fullID("b")
	link := &farAway{answer: map[string]func(Request) (Reply, error){a: says(`"see","write"`), b: says(`"see","write"`)}}
	known := []Known{{a, "anna"}, {b, a}, {fullID("c"), a[:8]}, {fullID("d"), "bob"}, {fullID("e"), "BOB"}}
	c := NewComputers(t.Context(), fullID("f"), link, func() []Known { return known })
	door := NewDoor(Host{
		Rights:   func(context.Context, string) ([]Right, error) { return []Right{See, Write}, nil },
		Handlers: map[string]Handler{}, Note: func(context.Context, Line) error { return nil }, Now: time.Now,
	}, Known{ID: fullID("f")}, c)
	find := func(want map[string]string) {
		t.Helper()
		for name, id := range want {
			if k, _ := c.Find(name); k.ID != id {
				t.Errorf("Find(%.12q) = %.8q, want %.8q", name, k.ID, id)
			}
		}
	}
	find(map[string]string{a: a, a[:8]: a, strings.ToUpper(a[:9]): a, "Anna": a, " anna ": a, a[:7]: "", "bob": "", "nobody": "", "": "", b: b})
	send := Request{Op: "send", Key: "k", Args: []byte(`{"text":"hi"}`)}
	for _, id := range []string{"anna", a[:8], strings.ToUpper(a)} {
		if _, err := c.Ask(t.Context(), id, send); err == nil {
			t.Errorf("Ask took %.12q for an id", id)
		}
	}
	// The computer that a page belongs to shares no room any more.
	known = known[1:]
	find(map[string]string{a: "", a[:8]: "", "anna": ""})
	for what, err := range map[string]error{
		"page": func() error { _, err := c.Ask(t.Context(), a, send); return err }(),
		"door": func() error { _, err := door.Do(t.Context(), "device", a, send); return err }(),
	} {
		var no *Refused
		if !errors.As(err, &no) || no.Code != CodeBadRequest || !strings.Contains(no.Msg, "shares no room") {
			t.Errorf("%s: %v", what, err)
		}
	}
	if n := link.asked(); n != 0 {
		t.Fatalf("%d requests reached another computer", n)
	}
	if _, err := door.Do(t.Context(), "device", b, send); err != nil || link.asked() != 1 {
		t.Fatalf("the computer itself: %v", err)
	}
}

func TestARepeatedWriteOfADeviceAtAnotherComputerIsLoggedAsOne(t *testing.T) {
	a, calls := fullID("a"), 0
	link := &farAway{answer: map[string]func(Request) (Reply, error){a: func(Request) (Reply, error) {
		calls++
		return Reply{Result: fmt.Appendf(nil, `{"id":"m","already":%t}`, calls > 1)}, nil
	}}}
	c := NewComputers(t.Context(), fullID("f"), link, func() []Known { return []Known{{a, "anna"}} })
	var log []string
	door := NewDoor(Host{
		Rights: func(context.Context, string) ([]Right, error) { return []Right{See, Write}, nil },
		Note:   func(_ context.Context, l Line) error { log = append(log, l.Op+" "+l.Result); return nil }, Now: time.Now,
	}, Known{ID: fullID("f")}, c)
	for _, op := range []string{"send", "send", "send", "ack"} {
		if _, err := door.Do(t.Context(), "device", a, Request{Op: op, Key: "k", Args: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(log, ", "); got != "send ok, send repeated, ack repeated" {
		t.Errorf("the log has: %s", got)
	}
}
