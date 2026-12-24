package node

import (
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// session runs the calls that the programs of one harness session make.
type session struct {
	f  folders
	at Session
	in string // its folder
}

func (x session) register(r Registration) Registered {
	x.f.t.Helper()
	r.Harness, r.Cwd = "claude", x.in
	if r.Session == (Session{}) {
		r.Session = x.at
	}
	out, err := x.f.e.s.RegisterIn(x.f.t.Context(), r)
	if err != nil {
		x.f.t.Fatal(err)
	}
	return out
}

func (x session) server() Registered { x.f.t.Helper(); return x.register(Registration{}) }

func (x session) is(want string) {
	x.f.t.Helper()
	as, _, err := x.f.e.s.SessionAgents(x.f.t.Context(), "claude", "", x.in, x.at)
	if err != nil || len(as) != 1 || as[0].Label != want {
		x.f.t.Fatalf("the hook is for %+v %v, want %s", as, err, want)
	}
	if a := x.register(Registration{Shell: true}); a.Label != want {
		x.f.t.Fatalf("the shell acts as %s, want %s", a.Label, want)
	}
	stale := x.at
	stale.Stale = true
	if at, err := x.f.e.s.SessionName(x.f.t.Context(), stale); err != nil || at.Label != want {
		x.f.t.Fatalf("the tools act as %+v %v, want %s", at, err, want)
	}
}

func (f folders) registered(label string) bool {
	f.t.Helper()
	_, ok, err := f.e.s.m.st.AgentByID(f.t.Context(), f.e.s.agentID(label, f.e.s.m.ID))
	if err != nil {
		f.t.Fatal(err)
	}
	return ok
}

func newSession(t *testing.T) session {
	f := newFolders(t)
	return session{f, Session{ID: "claude:s1", Process: "claude:100", Shared: true}, f.repo("proj", false)}
}

func TestASessionThatIsToldItsNameHasOneMailboxOnEverySurface(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	x.server()
	x.is("claude-proj") // listed before it says a word, so that others find it
	if got := x.register(Registration{Label: "lead", Name: NameSet}); !got.Named || got.Before != "" {
		t.Fatalf("%+v", got)
	}
	x.is("lead")
	if x.f.registered("claude-proj") {
		t.Fatal("the automatic name still collects mail")
	}
	// The next session of the folder gets the automatic name, not lead.
	y := x
	y.at = Session{ID: "claude:s2", Process: "claude:200"}
	y.server()
	y.is("claude-proj")
	x.is("lead")
}

func TestTheFirstReadUnderANameNamesTheSessionAndALaterOneDoesNot(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	x.server()
	for _, c := range []struct {
		as    string
		named bool
	}{{"lead", true}, {"helper", false}, {"lead", false}} {
		if got := x.register(Registration{Label: c.as, Name: NameFirst}); got.Label != c.as || got.Named != c.named {
			t.Fatalf("--as %s: %+v", c.as, got)
		}
		x.is("lead")
	}
	x.register(Registration{Label: "boss", Name: NameSet}) // said again, it wins
	x.is("boss")
}

func TestMailForTheNameASessionHadBeforeIsSaidAndKept(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	x.server()
	if _, err := x.f.e.s.Send(t.Context(), SendInput{Agent: x.f.e.s.HumanID(), Text: "look here", To: []string{"claude-proj"}}); err != nil {
		t.Fatal(err)
	}
	if got := x.register(Registration{Label: "lead", Name: NameSet}); got.Before != "claude-proj" || got.BeforeUnread != 1 {
		t.Fatalf("%+v", got)
	}
	if !x.f.registered("claude-proj") {
		t.Fatal("the mail is lost with its mailbox")
	}
	x.is("lead")
}

// Claude Code gives hooks and shells a new ID at /clear; its MCP server keeps
// the ID it was started with (2.1.358, 2026-12-24).
func TestASessionKeepsItsNameWhenTheHarnessGivesItANewID(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	x.server()
	x.register(Registration{Label: "lead", Name: NameSet})
	x.at.ID = "claude:after-clear"
	x.is("lead")
	// A process that got the same number later is another session.
	x.at.ID = "claude:next-day"
	x.server()
	x.is("claude-proj")
}

func TestAnUnnamedSessionThatIsClearedAndThenNamedLeavesNoAutomaticName(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	x.server()
	x.at.ID = "claude:after-clear"
	x.register(Registration{Label: "lead", Name: NameFirst, Shell: true})
	x.is("lead")
	if x.f.registered("claude-proj") {
		t.Fatal("the automatic name still collects mail")
	}
}

func TestASessionStillHearsMailAfterAnotherOneGaveUpTheNameTheyShared(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	y := x
	y.at = Session{ID: "claude:s2", Process: "claude:200"}
	x.server()
	y.server()
	x.register(Registration{Label: "lead", Name: NameSet})
	if x.f.registered("claude-proj") {
		t.Fatal("the name was not given up")
	}
	if _, err := x.f.e.s.Send(t.Context(), SendInput{Agent: x.f.e.s.HumanID(), Text: "hi", To: []string{"claude-proj"}}); err != nil {
		t.Fatal(err)
	}
	y.is("claude-proj") // its next hook takes the name up again, and its mail
	if u, err := x.f.e.s.Unread(t.Context(), x.f.e.s.agentID("claude-proj", x.f.e.s.m.ID), "", false); err != nil || u.ToYou != 1 {
		t.Fatalf("%+v %v", u, err)
	}
	x.is("lead")
}

func TestAShellBeforeTheSessionIsKnownStoresNoGuess(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	x.at.Shared = false
	other := x.register(Registration{Label: "lead"})
	if a := x.register(Registration{Shell: true}); a.ID != other.ID {
		t.Fatalf("the shell takes the folder's agent, not %+v", a)
	}
	x.server()
	x.is("claude-proj")
}

func TestAKnownSessionWithoutANameIsNoneOfTheNamedOnesInItsFolder(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	x.server()
	x.register(Registration{Label: "lead", Name: NameSet})
	x.at = Session{ID: "claude:s2", Shared: true} // Codex tells its server no session at the start
	if as, _, err := x.f.e.s.SessionAgents(t.Context(), "claude", "", x.in, x.at); err != nil || len(as) != 0 {
		t.Fatalf("before its server is there: %+v %v", as, err)
	}
	if a := x.register(Registration{Shell: true}); a.Label != "claude-proj" {
		t.Fatalf("its shell acts as %s", a.Label)
	}
	x.server()
	x.is("claude-proj")
	x.at = Session{ID: "claude:s3"} // Antigravity: the server may have the name lead
	if as, _, err := x.f.e.s.SessionAgents(t.Context(), "claude", "", x.in, x.at); err != nil || len(as) != 2 {
		t.Fatalf("%+v %v", as, err)
	}
}

func TestAnUnusedNameGoesButOneThatWroteOrReadStays(t *testing.T) {
	t.Parallel()
	x := newSession(t)
	id := x.server().ID
	if _, err := x.f.e.s.Send(t.Context(), SendInput{Agent: id, Text: "hi", To: []string{HumanLabel}}); err != nil {
		t.Fatal(err)
	}
	if got := x.register(Registration{Label: "lead", Name: NameSet}); got.Before != "claude-proj" || got.BeforeUnread != 0 {
		t.Fatalf("not said: %+v", got)
	}
	if !x.f.registered("claude-proj") {
		t.Fatal("answers to claude-proj would be lost")
	}
}

func TestAHookSaysTheSameMailOnce(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a, b := []store.Read{{Key: "a", Version: "a"}}, []store.Read{{Key: "a", Version: "a"}, {Key: "b", Version: "b"}}
	for i, c := range []struct {
		who  string
		mail []store.Read
		want bool
	}{{"s1", a, true}, {"s1", a, false}, {"s2", a, true}, {"s1", b, true}, {"s1", a, false}, {"s1", nil, false},
		{"s1", []store.Read{{Key: "a", Version: "edited"}}, true}} {
		if got := e.s.News(c.who, c.mail); got != c.want {
			t.Errorf("%d: %v", i, got)
		}
	}
}

// A name said while another call is on its way stays: that call read before it
// that the session had none.
func TestANameChosenMeanwhileIsNotReplaced(t *testing.T) {
	t.Parallel()
	for point, late := range map[string]func(x session) Registered{
		"session:name": func(x session) Registered { return x.register(Registration{Label: "helper", Name: NameFirst}) },
		"session:follow": func(x session) Registered {
			x.at.ID = "claude:s2" // after /clear
			return x.register(Registration{Shell: true})
		},
	} {
		x := newSession(t)
		x.server()
		next := x
		if point == "session:follow" {
			x.register(Registration{Label: "first", Name: NameSet})
			next.at.ID = "claude:s2"
		}
		hook(t, x.f.e.s.m, point, func() error {
			x.f.e.s.m.testHook = nil
			return x.f.e.s.m.st.NameSession(t.Context(), next.at.ID, "lead", true, x.f.e.s.m.now())
		})
		if got := late(x); got.Named {
			t.Errorf("%s: %+v", point, got)
		}
		next.is("lead")
	}
}
