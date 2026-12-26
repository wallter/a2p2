package node

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// folder is one repository with a clock and the harness's list of open sessions.
type folder struct {
	session // the first one, open and not yet started
	now     time.Time
	mu      sync.Mutex
	open    []string // session IDs
	err     error
	gone    map[int]bool // processes that ended
}

func newFolder(t *testing.T) *folder {
	f := &folder{session: newSession(t), now: time.Now()}
	f.at = Session{ID: "claude:0b0c-1111", Process: "claude:100", Shared: true}
	s := f.f.e.s
	s.m.now = func() time.Time { return f.now }
	s.sessions.alive = func(pid int) bool { return !f.gone[pid] }
	s.live = func(context.Context) (LiveSessions, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out LiveSessions
		for _, id := range f.open {
			_, id, _ := strings.Cut(id, ":")
			out.Sessions = append(out.Sessions, LiveSession{Harness: "claude", ID: id})
		}
		return out, f.err
	}
	return f
}

// another is one more session of the same folder.
func (f *folder) another(id, process string) session {
	x := f.session
	x.at = Session{ID: "claude:" + id, Process: "claude:" + process, Shared: true}
	return x
}

func (f *folder) openNow(all ...session) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open = nil
	for _, x := range all {
		f.open = append(f.open, x.at.ID)
	}
}

func (x session) hookSees() []string {
	x.f.t.Helper()
	as, _, err := x.f.e.s.SessionAgents(x.f.t.Context(), "claude", "", x.in, x.at)
	if err != nil {
		x.f.t.Fatal(err)
	}
	var out []string
	for _, a := range as {
		out = append(out, a.Label)
	}
	return out
}

func wantLabel(t *testing.T, got Registered, want string) {
	t.Helper()
	if got.Label != want {
		t.Fatalf("named %s, want %s", got.Label, want)
	}
}

func TestAFurtherSessionOpenInAFolderGetsANameOfItsOwn(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	x, y, z := f.session, f.another("22aa-9ab3", "200"), f.another("33bb-77cd", "300")
	f.openNow(x)
	wantLabel(t, x.server(), "claude-proj")
	f.now = f.now.Add(time.Hour)
	f.openNow(x, y)
	wantLabel(t, y.server(), "claude-proj-9ab3") // the last four characters
	f.now = f.now.Add(time.Hour)
	f.openNow(x, y, z)
	wantLabel(t, z.server(), "claude-proj-77cd")
	x.is("claude-proj")
	y.is("claude-proj-9ab3")
	z.is("claude-proj-77cd")

	got, err := f.f.e.s.LiveSessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range got.Sessions {
		if !at.CanWrite {
			t.Errorf("%+v", at)
		}
	}
}

func TestASessionAfterAClosedOneHasThePlainName(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	x, y := f.session, f.another("22aa-9ab3", "200")
	f.openNow(x)
	x.server()
	f.now = f.now.Add(time.Hour)
	x.is("claude-proj") // its last turn, just before it is quit
	f.now = f.now.Add(time.Second)
	f.openNow(y)
	wantLabel(t, y.server(), "claude-proj")
}

// A script that runs claude -p twice: the second begins when the first has ended.
func TestASessionRightAfterOneThatEndedHasThePlainName(t *testing.T) {
	t.Parallel()
	for name, list := range map[string]error{"list that still has the first": nil, "no list": errors.New("no answer in time")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFolder(t)
			f.err = list
			x, y := f.session, f.another("22aa-9ab3", "200")
			f.openNow(x)
			x.server()
			f.gone = map[int]bool{100: true}
			f.now = f.now.Add(time.Second)
			wantLabel(t, y.server(), "claude-proj")
		})
	}
	t.Run("codex", func(t *testing.T) { // its server is the process that is known
		t.Parallel()
		f := newFolder(t)
		x, y, z := f.session, f.session, f.session
		x.at = Session{ID: "codex:11", Server: 100, Shared: true}
		y.at = Session{ID: "codex:22aa-9ab3", Server: 200, Shared: true}
		z.at = Session{ID: "codex:33bb-77cd", Server: 300, Shared: true}
		x.server()
		f.gone = map[int]bool{100: true}
		wantLabel(t, y.server(), "claude-proj")
		wantLabel(t, z.server(), "claude-proj-77cd") // y is still there
	})
}

func TestTwoSessionsThatStartTogetherGetTwoNames(t *testing.T) {
	t.Parallel()
	// The list may not have the one that started first: it is from before.
	for name, listed := range map[string]bool{"listed": true, "not yet listed": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFolder(t)
			x, y := f.session, f.another("22aa-9ab3", "200")
			if listed {
				f.openNow(x, y)
			}
			var labels [2]string
			var wg sync.WaitGroup
			for i, at := range []session{x, y} {
				wg.Go(func() {
					out, err := at.f.e.s.RegisterIn(context.Background(), Registration{Harness: "claude", Cwd: at.in, Session: at.at})
					if err != nil {
						t.Error(err)
					}
					labels[i] = out.Label
				})
			}
			wg.Wait()
			if (labels[0] == "claude-proj") == (labels[1] == "claude-proj") {
				t.Fatalf("%v, want one with the plain name", labels)
			}
		})
	}
}

func TestWithoutTheListOfSessionsAFolderHasOneNameAsBefore(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	f.err = errors.New("no answer in time")
	x, y := f.session, f.another("22aa-9ab3", "200")
	x.server()
	f.now = f.now.Add(time.Hour)
	wantLabel(t, y.server(), "claude-proj")
}

func TestASuffixThatIsTakenGetsLonger(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	x, y, z := f.session, f.another("22aa-9ab3", "200"), f.another("33b1-9ab3", "300")
	f.openNow(x, y, z)
	x.server()
	wantLabel(t, y.server(), "claude-proj-9ab3")
	wantLabel(t, z.server(), "claude-proj-19ab3")
}

func TestTheNameWithASuffixIsNoLongerThanALabelMayBe(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	f.in = f.f.repo(strings.Repeat("p", 80), false)
	x, y := f.session, f.another("22aa-9ab3", "200")
	f.openNow(x, y)
	plain := x.server().Label
	got := y.server().Label
	if len(got) > core.MaxLabel-8 || !regexp.MustCompile(`^claude-p+-9ab3$`).MatchString(got) || got == plain {
		t.Fatalf("%s beside %s", got, plain)
	}
	y.is(got)
}

func TestAResumedSessionKeepsItsName(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	x, y := f.session, f.another("22aa-9ab3", "200")
	f.openNow(x)
	x.server()
	f.now = f.now.Add(time.Hour)
	f.openNow(y)
	wantLabel(t, y.server(), "claude-proj")
	f.now = f.now.Add(time.Hour)
	x.at.Process = "claude:400" // claude --continue
	f.openNow(x, y)
	resumed := x.server()
	wantLabel(t, resumed, "claude-proj") // they share it, as they did
	const told = "another open session has the name claude-proj too"
	for who, got := range map[string]Registered{"the resumed one": resumed, "the newer one": y.server(), "its shell": y.register(Registration{Shell: true})} {
		if !strings.HasPrefix(got.AlsoUsed, told) || !strings.Contains(got.AlsoUsed, "a2p2 whoami --name NAME") {
			t.Errorf("%s is told %q", who, got.AlsoUsed)
		}
	}
	if got := y.register(Registration{Shell: true}); got.AlsoUsed != "" {
		t.Errorf("a shell command hears it again: %q", got.AlsoUsed)
	}
	x.register(Registration{Label: "lead", Names: true})
	f.now = f.now.Add(time.Minute)
	for who, got := range map[string]Registered{"the renamed one": x.server(), "the one that kept the name": y.server()} {
		if got.AlsoUsed != "" {
			t.Errorf("%s is told %q", who, got.AlsoUsed)
		}
	}
}

func TestBeforeItsServerIsThereAFurtherSessionHearsNoneOfTheFirstsMail(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	x, y := f.session, f.another("22aa-9ab3", "200")
	f.openNow(x)
	x.server()
	f.now = f.now.Add(time.Hour)
	f.openNow(x, y)
	if got := y.hookSees(); len(got) != 0 { // its wake hook would wait for x's mail
		t.Fatalf("the hook of a session without a name is for %v", got)
	}
	wantLabel(t, y.server(), "claude-proj-9ab3")
	y.is("claude-proj-9ab3")
	x.is("claude-proj")
}

func TestOfTwoWakeHooksThatStartTogetherOneWaitsForThePlainName(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	old, x, y := f.another("99ff-0000", "9"), f.session, f.another("22aa-9ab3", "200")
	old.server()
	f.now = f.now.Add(time.Hour)
	f.openNow(x, y)
	if got := x.hookSees(); len(got) != 1 || got[0] != "claude-proj" {
		t.Fatalf("the first: %v", got)
	}
	if got := y.hookSees(); len(got) != 0 {
		t.Fatalf("the second: %v", got)
	}
	wantLabel(t, y.server(), "claude-proj-9ab3") // whichever server is first
	wantLabel(t, x.server(), "claude-proj")
}

func TestAShellCommandOfAFurtherSessionActsByItsOwnName(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	x, y := f.session, f.another("22aa-9ab3", "200") // Codex: no server registers it at its start
	f.openNow(x)
	x.server()
	f.now = f.now.Add(time.Hour)
	f.openNow(x, y)
	y.in = f.f.dir("proj/sub")
	wantLabel(t, y.register(Registration{Shell: true}), "claude-proj-9ab3")
	if got := y.hookSees(); len(got) != 1 || got[0] != "claude-proj-9ab3" {
		t.Fatalf("its hook is for %v", got)
	}
	wantLabel(t, y.server(), "claude-proj-9ab3")
	x.is("claude-proj")
}

func TestNamingAFurtherSessionAtItsFirstCallLeavesTheFirstsMailAlone(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	x, y := f.session, f.another("22aa-9ab3", "200")
	f.openNow(x)
	x.server()
	if _, err := f.f.e.s.Send(t.Context(), SendInput{Agent: f.f.e.s.HumanID(), Text: "for x", To: []string{"claude-proj"}}); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	f.openNow(x, y)
	if got := y.register(Registration{Label: "lead", Names: true}); !got.Named || got.Before != "" {
		t.Fatalf("told to read the mail of another session: %+v", got)
	}
	if !f.f.registered("claude-proj") {
		t.Fatal("the first session lost its mailbox")
	}
}

func TestWithoutTheListASessionInUseKeepsItsNameToItself(t *testing.T) {
	t.Parallel()
	f := newFolder(t)
	f.err = errors.New("no answer in time")
	x, y := f.session, f.another("22aa-9ab3", "200")
	x.server()
	f.now = f.now.Add(time.Hour)
	x.server() // calls again now
	wantLabel(t, y.server(), "claude-proj-9ab3")
}
