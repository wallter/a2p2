package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestMain(m *testing.M) {
	if os.Getenv("A2P2_TEST_EXEC_MAIN") == "1" {
		if after, err := time.ParseDuration(os.Getenv("A2P2_TEST_STDIN_NOTICE")); err == nil {
			stdinNoticeAfter = after
		}
		main()
		return
	}

	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2t")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := errors.Join(surfacetest.OwnHome(home), os.Setenv("A2P2_HOME", home)); err != nil {
		_ = os.RemoveAll(home)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	for _, v := range []string{"CLAUDE_CODE_SESSION_ID", "CODEX_SESSION_ID", "ANTIGRAVITY_CONVERSATION_ID"} {
		_ = os.Unsetenv(v) // a hook reads these itself
	}
	getenv = func(string) string { return "" }
	canListen = func(string) bool { return true } // whatever runs on this computer
	invitePoll = 5 * time.Millisecond
	stderrTerminal = func() bool { return false }
	homeWarnings = func(string) []string { return nil }
	openURL = func(string) error { return errors.New("no browser is opened in tests") }
	code := m.Run()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if cl, ok := daemon.Running(ctx, home); ok {
		if err := cl.Call(ctx, "stop", nil, nil); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if !daemon.WaitStopped(home, 5*time.Second) {
			fmt.Fprintf(os.Stderr, "test daemon in %s did not stop\n", home)
		}
	}
	cancel()
	if err := os.RemoveAll(home); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

func TestTheCLITestsNeverResolveTheRealHome(t *testing.T) {
	t.Parallel()
	userHome, _ := os.UserHomeDir()
	if got := newCmd(context.Background(), "status").home; got == filepath.Join(userHome, ".a2p2") {
		t.Fatalf("CLI tests resolved the default state directory %q", got)
	}
}

func inShell(t *testing.T, env map[string]string) {
	t.Helper()
	old := getenv
	getenv = func(k string) string { return env[k] }
	t.Cleanup(func() { getenv = old })
}

func (d *daemonForCLI) unread(t *testing.T) string {
	t.Helper()
	out, _, err := d.run(t, true, "", "inbox", "--peek", "--room", "team")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (d *daemonForCLI) askThePerson(t *testing.T, text string) string {
	t.Helper()
	if _, _, err := d.run(t, false, "", "send", "--as", "bot", "--room", "team", "--to", d.s.HumanID(), text); err != nil {
		t.Fatal(err)
	}
	return lastID(t, d.unread(t))
}

func (d *daemonForCLI) asked(t *testing.T, id string) bool {
	t.Helper()
	qs, err := d.s.Questions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(qs, func(e node.Entry) bool { return e.ID == id || node.ShortID(e.ID) == id })
}

func lastID(t *testing.T, out string) string {
	t.Helper()
	i := strings.LastIndex(out, "    id ")
	if i < 0 {
		t.Fatalf("no id in %q", out)
	}
	return strings.TrimSpace(out[i+len("    id "):])
}

func TestCLIRefusesAnEmptyAs(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	for _, args := range [][]string{
		{"send", "--as", "", "--room", "team", "approved"},
		{"send", "--as=", "--room", "team", "approved"},
		{"inbox", "--as", "", "--json"},
		{"history", "--as", ""},
		{"ack", "--as", "", "m1"},
	} {
		_, _, err := d.run(t, true, "", args[0], args[1:]...)
		if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "--as needs a label") {
			t.Errorf("%q: %v", args, err)
		}
	}
	if out, _, _ := d.run(t, true, "", "history", "--room", "team"); strings.Contains(out, "approved") {
		t.Fatalf("sent anyway: %q", out)
	}
	if _, _, err := d.run(t, true, "", "send", "--as", "bot", "--person", "--room", "team", "x"); !errors.Is(err, errUsage) {
		t.Fatalf("--as with --person: %v", err)
	}
}

func TestCLIWithoutATerminalDoesNotActAsThePerson(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	ask := d.askThePerson(t, "Ship it?")
	if !d.asked(t, ask) {
		t.Fatal("the fixture's question is not on the person's list")
	}
	for _, args := range [][]string{
		{"send", "--room", "team", "--reply-to", ask, "approved"},
		{"inbox", "--room", "team"},
		{"level", "--room", "team", "none"},
		{"ack", ask},
	} {
		_, _, err := d.run(t, false, "", args[0], args[1:]...)
		if !errors.Is(err, errNoTerminal) || !strings.Contains(err.Error(), "--person") {
			t.Errorf("%q without a terminal: %v", args, err)
		}
	}
	if out := d.unread(t); !strings.Contains(out, "Ship it?") || strings.Contains(out, "approved") || !d.asked(t, ask) {
		t.Fatalf("the question was answered or marked seen: %q", out)
	}

	for _, args := range [][]string{{"inbox", "--peek", "--room", "team"}, {"history", "--room", "team"}, {"inbox", "--thread", ask}} {
		if out, _, err := d.run(t, false, "", args[0], args[1:]...); err != nil || !strings.Contains(out, "Ship it?") {
			t.Errorf("%q: %q %v", args, out, err)
		}
	}
}

func TestThePersonAtATerminalStillReadsAndAnswers(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	ask := d.askThePerson(t, "Ship it?")
	out, _, err := d.run(t, true, "", "inbox", "--room", "team")
	if err != nil || !strings.Contains(out, "Ship it?") || d.asked(t, ask) {
		t.Fatalf("inbox: %q %v, still asked %v", out, err, d.asked(t, ask))
	}
	if _, _, err := d.run(t, true, "", "send", "--room", "team", "--reply-to", ask, "yes"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, true, "", "ack", ask); err != nil {
		t.Fatal(err)
	}
	out, _, err = d.run(t, false, "", "history", "--room", "team")
	if err != nil || !strings.Contains(out, "human@") || !strings.Contains(out, "    yes\n") {
		t.Fatalf("history: %q %v", out, err)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestPersonFlagActsAsThePersonAndTheDaemonLogRecordsIt(t *testing.T) {
	var log lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, true, "", "send", "--person", "--room", "team", "at a terminal"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log.String(), "--person") {
		t.Fatalf("logged at a terminal: %q", log.String())
	}
	if _, _, err := d.run(t, false, "", "send", "--person", "--room", "team", "from a script"); err != nil {
		t.Fatal(err)
	}
	if got := log.String(); !strings.Contains(got, "acting as the person with --person") || !strings.Contains(got, "command=send") {
		t.Fatalf("not recorded: %q", got)
	}
	out, _, _ := d.run(t, false, "", "history", "--room", "team")
	if !strings.Contains(out, "from a script") || strings.Count(out, "human@") != 2 {
		t.Fatalf("history: %q", out)
	}
}

func TestAgentShellGetsTheAgentsIdentityNotThePersons(t *testing.T) {
	d := newDaemonForCLI(t)
	ask := d.askThePerson(t, "Ship it?")
	dir := filepath.Join(t.TempDir(), "proj")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, atTerminal := range []bool{false, true} {
		for _, sh := range []struct{ env, label string }{
			{"CLAUDECODE", "claude-proj@"}, {"CODEX_THREAD_ID", "codex-proj@"}, {"CODEX_SANDBOX", "codex-proj@"},
			{"GEMINI_CLI", "gemini-proj@"}, {"AI_AGENT", "agent-proj@"},
		} {
			inShell(t, map[string]string{sh.env: "1"})
			_, serr, err := d.run(t, atTerminal, "", "send", "--room", "team", "--reply-to", ask, "approved by "+sh.env)
			if err != nil || !strings.Contains(serr, sh.label) || !strings.Contains(serr, "is set: an agent's shell") {
				t.Fatalf("%s terminal=%v: %q %v", sh.env, atTerminal, serr, err)
			}
			if _, _, err := d.run(t, atTerminal, "", "inbox", "--room", "team"); err != nil {
				t.Fatalf("%s terminal=%v inbox: %v", sh.env, atTerminal, err)
			}
		}
	}
	inShell(t, nil)
	out, _, _ := d.run(t, false, "", "history", "--room", "team")
	if strings.Contains(out, "  "+d.s.HumanID()+" ") || !strings.Contains(out, "  claude-proj@") {
		t.Fatalf("sent as: %q", out)
	}
	if !d.asked(t, ask) {
		t.Fatal("an agent's reply or inbox took the person's question off their list")
	}
}

func TestPersonFlagIsRefusedInAnAgentShell(t *testing.T) {
	d := newDaemonForCLI(t)
	ask := d.askThePerson(t, "Ship it?")
	for _, sh := range agentShells {
		for _, atTerminal := range []bool{false, true} {
			inShell(t, map[string]string{sh.env: "1"})
			_, _, err := d.run(t, atTerminal, "", "send", "--person", "--room", "team", "--reply-to", ask, "yes")
			if errorCode(err) != node.ErrorNotAllowed || !strings.Contains(err.Error(), "--person is refused") || !strings.Contains(err.Error(), sh.env+" is set") {
				t.Fatalf("%s terminal=%v: %v", sh.env, atTerminal, err)
			}
		}
	}
	inShell(t, nil)
	out, _, err := d.run(t, true, "", "inbox", "--peek", "--room", "team")
	if err != nil || !strings.Contains(out, "Ship it?") || !d.asked(t, ask) {
		t.Fatalf("the refused sends changed the person's inbox: %q %v", out, err)
	}
}

func TestUIGivesThePagesAddressOnlyWhereThePersonIs(t *testing.T) {
	var log lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	const url = "http://127.0.0.1:7422/#c=0123456789abcdef"
	d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: "t", UIURL: func() string { return url }})
	for _, tc := range []struct {
		env        map[string]string
		atTerminal bool
	}{{map[string]string{"CLAUDECODE": "1"}, false}, {map[string]string{"CODEX_THREAD_ID": "x"}, true}, {nil, false}} {
		inShell(t, tc.env)
		for _, args := range [][]string{{"--print"}, {}} {
			out, _, err := d.run(t, tc.atTerminal, "", "ui", args...)
			if err == nil || !strings.Contains(err.Error(), "--person") || strings.Contains(out, "0123456789abcdef") {
				t.Errorf("%v terminal=%v %q: %q %v", tc.env, tc.atTerminal, args, out, err)
			}
		}
	}
	inShell(t, nil)
	for _, args := range [][]string{{"--json"}, {"--json", "--person"}} {
		if out, _, err := d.run(t, true, "", "ui", args...); !errors.Is(err, errUsage) || out != "" {
			t.Errorf("ui %q at a terminal: %q %v", args, out, err)
		}
	}
	if _, _, err := d.run(t, true, "", "ui", "--print", "--as", "bot"); !errors.Is(err, errUsage) {
		t.Errorf("--as: %v", err)
	}
	inShell(t, nil)
	if out, _, err := d.run(t, true, "", "ui", "--print"); err != nil || out != url+"\n" {
		t.Fatalf("at a terminal: %q %v", out, err)
	}
	if strings.Contains(log.String(), "--person") {
		t.Fatalf("logged at a terminal: %q", log.String())
	}
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	if out, _, err := d.run(t, false, "", "ui", "--print", "--person"); errorCode(err) != node.ErrorNotAllowed || out != "" {
		t.Fatalf("in agent shell: %q %v", out, err)
	}
	inShell(t, nil)
	if out, _, err := d.run(t, false, "", "ui", "--print", "--person"); err != nil || out != url+"\n" {
		t.Fatalf("--person: %q %v", out, err)
	}
	if got := log.String(); !strings.Contains(got, "acting as the person with --person") || !strings.Contains(got, "command=ui") {
		t.Fatalf("not recorded: %q", got)
	}
}

func TestRoomLeaveNeedsATerminalAndAYes(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "yes\n", "room", "leave", "team"); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("without a terminal: %v", err)
	}
	if _, serr, err := d.run(t, true, "no\n", "room", "leave", "team"); err == nil || !strings.Contains(serr, "deleted") {
		t.Fatalf("answered no: %q %v", serr, err)
	}
	if out, _, err := d.run(t, false, "", "room", "list", "team"); err != nil || !strings.Contains(out, "Room team") {
		t.Fatalf("left without a yes: %q %v", out, err)
	}
	if out, _, err := d.run(t, true, "yes\n", "room", "leave", "team"); err != nil || !strings.Contains(out, "left") {
		t.Fatalf("at a terminal: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "room", "list", "team"); err == nil {
		t.Fatal("still here after leaving")
	}
	if _, _, err := d.run(t, true, "yes\n", "room", "leave", "local"); err == nil || !strings.Contains(err.Error(), "local room") {
		t.Fatalf("local room: %v", err)
	}
}

func TestLeaveAsTheLastAdminWarns(t *testing.T) {
	t.Parallel()
	self, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, tc := range []struct {
		r    localapi.Room
		want string
	}{
		{localapi.Room{ID: "r1", Label: "team", Members: []localapi.Member{{Node: self, Admin: true}}, Admins: []string{self}}, "only member"},
		{localapi.Room{ID: "r1", Label: "team", Members: []localapi.Member{{Node: self, Admin: true}, {Node: other}}, Admins: []string{self}}, "only admin"},
		{localapi.Room{ID: "r1", Label: "team", Members: []localapi.Member{{Node: self, Admin: true}, {Node: other, Admin: true}}, Admins: []string{self, other}}, ""},
		{localapi.Room{ID: "r1", Label: "team", Members: []localapi.Member{{Node: self}, {Node: other, Admin: true}}, Admins: []string{other}}, ""},
	} {
		var out bytes.Buffer
		leaveWarning(&out, tc.r, self)
		got := out.String()
		if !strings.Contains(got, "deleted") || tc.want != "" && !strings.Contains(got, tc.want) ||
			tc.want == "" && (strings.Contains(got, "only admin") || strings.Contains(got, "only member")) {
			t.Errorf("%+v: %q", tc.r, got)
		}
	}

	var out bytes.Buffer
	leaveWarning(&out, localapi.Room{ID: "r1", Label: "ops\x1b[2K", Admins: []string{other}}, self)
	if strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), display.EscapeDisplay("ops\x1b[2K")) {
		t.Fatalf("label: %q", out.String())
	}
}

func TestStatusCarriesNoUICode(t *testing.T) {
	t.Parallel()
	const url = "http://127.0.0.1:7422/#c=0123456789abcdef"
	var made atomic.Int32
	d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: "t", UIURL: func() string { made.Add(1); return url }})
	raw, err := d.cl.CallRaw(context.Background(), "status", localapi.StatusReq{}, nil)
	if err != nil || strings.Contains(string(raw), "0123456789abcdef") || strings.Contains(string(raw), `"ui"`) || made.Load() != 0 {
		t.Fatalf("status: %q %v, %d codes made", raw, err, made.Load())
	}
	out, _, err := d.run(t, false, "", "status", "--json")
	if err != nil || !strings.HasPrefix(out, `{"node":"`) || strings.Contains(out, "0123456789abcdef") || !strings.Contains(out, `"rooms"`) || made.Load() != 0 {
		t.Fatalf("status --json: %q %v", out, err)
	}
	if out, _, err := d.run(t, true, "", "ui", "--print"); err != nil || out != url+"\n" || made.Load() != 1 {
		t.Fatalf("ui --print: %q %v", out, err)
	}
}

func TestNetOnSaysWhoGetsTheAdvertisedAddresses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("state directory modes are a Unix rule")
	}
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2P2_HOME", home)
	d := newDaemonForCLI(t)
	_, serr, err := d.run(t, true, "no\n", "net", "on", "127.0.0.1:0")
	if err == nil || !strings.Contains(serr, advertisedWarning) {
		t.Fatalf("net on: %q %v", serr, err)
	}
}

func TestLeaveShowsTheRoomsIDAndLeavesThatID(t *testing.T) {
	t.Parallel()
	var left []string
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"room/leave" {
				var req localapi.RoomReq
				b, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(b, &req)
				left = append(left, req.Room)
				r.Body = io.NopCloser(bytes.NewReader(b))
			}
			h.ServeHTTP(w, r)
		})
	})
	var rs localapi.RoomsResp
	if err := d.cl.Call(context.Background(), "room/list", localapi.RoomListReq{Room: "team"}, &rs); err != nil || len(rs.Rooms) != 1 {
		t.Fatal(err)
	}
	id := rs.Rooms[0].ID
	_, serr, err := d.run(t, true, "yes\n", "room", "leave", "team")
	if err != nil || !strings.Contains(serr, "("+id+")") || !strings.Contains(serr, "only member") {
		t.Fatalf("leave: %q %v", serr, err)
	}
	if len(left) != 1 || left[0] != id {
		t.Fatalf("asked the daemon to leave %q, not %q", left, id)
	}
}

func TestRoomLeaveCancelsAJoinThatStillWaitsForItsAdmin(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	room := "r_" + strings.Repeat("ab", 16)
	if _, _, err := d.st.AddJoin(t.Context(), store.Join{Invite: "i1", Room: room, Label: "far", Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		j, err := d.st.GetJoin(t.Context(), "i1")
		if err != nil {
			t.Fatal(err)
		}
		return j.State
	}
	if _, _, err := d.run(t, false, "yes\n", "room", "leave", "far"); err == nil || !strings.Contains(err.Error(), "terminal") || state() != store.JoinAccepted {
		t.Fatalf("an agent: %v, join %s", err, state())
	}
	if _, serr, err := d.run(t, true, "no\n", "room", "leave", "far"); err == nil || !strings.Contains(serr, "join request") || state() != store.JoinAccepted {
		t.Fatalf("answered no: %q %v, join %s", serr, err, state())
	}
	if out, _, err := d.run(t, true, "yes\n", "room", "leave", "far"); err != nil || !strings.Contains(out, "cancelled") || state() != store.JoinLeft {
		t.Fatalf("answered yes: %q %v, join %s", out, err, state())
	}
	if out, _, err := d.run(t, true, "yes\n", "room", "leave", "far"); err == nil || !strings.Contains(err.Error(), "no room") || strings.Contains(out, "cancelled") {
		t.Fatalf("again: %q %v", out, err)
	}
}

func TestCancellingAJoinThatCompletesDuringTheQuestionKeepsTheRoom(t *testing.T) {
	t.Parallel()
	var d *daemonForCLI
	var room string
	d = newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"room/leave" {
				info, err := d.s.CreateRoom(r.Context(), "far")
				if err != nil {
					t.Error(err)
				}
				room = info.ID
				if err := d.st.EndJoin(r.Context(), "i1", store.JoinSigned, "", time.Now()); err != nil {
					t.Error(err)
				}
			}
			h.ServeHTTP(w, r)
		})
	})
	if _, _, err := d.st.AddJoin(t.Context(), store.Join{Invite: "i1", Room: "r_" + strings.Repeat("ab", 16), Label: "far", Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, true, "yes\n", "room", "leave", "far")
	if err == nil || !strings.Contains(err.Error(), "the join completed") || strings.Contains(out, "cancelled") {
		t.Fatalf("%q %v", out, err)
	}
	if held, _, err := d.run(t, false, "", "room", "list", "far"); err != nil || !strings.Contains(held, room) {
		t.Fatalf("the room is gone: %q %v", held, err)
	}
}

func TestLeaveWithoutALookupAsksNothingAndLeavesNothing(t *testing.T) {
	t.Parallel()
	left := false
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case localapi.Prefix + "room/list":
				http.Error(w, `{"error":"lookup failed","code":"internal"}`, http.StatusInternalServerError)
				return
			case localapi.Prefix + "room/leave":
				left = true
			}
			h.ServeHTTP(w, r)
		})
	})
	for _, room := range []string{"team", "nosuch"} {
		_, serr, err := d.run(t, true, "yes\n", "room", "leave", room)
		if err == nil || strings.Contains(serr, "Leave room") || left {
			t.Fatalf("%s: %q %v left=%v", room, serr, err, left)
		}
	}
}

func TestLeaveOfASetAsideRoomUsesItsID(t *testing.T) {
	t.Parallel()
	const qid = "r_setaside"
	var left []string
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case localapi.Prefix + "status":
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, r)
				var st map[string]any
				_ = json.Unmarshal(rec.Body.Bytes(), &st)
				st["quarantined"] = []localapi.Quarantined{{ID: qid, Label: "old", Reason: "test"}, {ID: "r_two", Label: "team", Reason: "test"}}
				_ = json.NewEncoder(w).Encode(st)
				return
			case localapi.Prefix + "room/leave":
				var req localapi.RoomReq
				_ = json.NewDecoder(r.Body).Decode(&req)
				left = append(left, req.Room)
				_, _ = w.Write([]byte("{}"))
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	for _, name := range []string{"old", qid} {
		_, serr, err := d.run(t, true, "yes\n", "room", "leave", name)
		if err != nil || !strings.Contains(serr, "("+qid+"), set aside") {
			t.Fatalf("%s: %q %v", name, serr, err)
		}
	}
	if !slices.Equal(left, []string{qid, qid}) {
		t.Fatalf("left %q", left)
	}
	if _, serr, err := d.run(t, true, "yes\n", "room", "leave", "team"); err == nil || !strings.Contains(err.Error(), "by its id") || strings.Contains(serr, "Leave room") {
		t.Fatalf("shared label: %q %v", serr, err)
	}
}

func TestLeavePromptIsolatesARightToLeftLabel(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	leaveWarning(&out, localapi.Room{ID: "r1", Label: "שלום", Admins: []string{"x"}}, "y")
	first, rest, _ := strings.Cut(out.String(), "\n")
	if strings.Contains(first, "ש") || !strings.Contains(first, "[1] (r1)?") || !strings.HasPrefix(rest, "  [1] שלום") {
		t.Fatalf("prompt: %q", out.String())
	}
}

func TestNetOnListsTheConfiguredAdvertisedAddressesBeforeTheYes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("state directory modes are a Unix rule")
	}
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"advertise":["203.0.113.5:7423","[2001:db8::5]:7423"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2P2_HOME", home)
	d := newDaemonForCLI(t)
	_, serr, err := d.run(t, true, "no\n", "net", "on")
	if err == nil || !strings.Contains(serr, "203.0.113.5:7423, [2001:db8::5]:7423") || !strings.Contains(serr, "instead of the ones it detects") ||
		strings.Contains(serr, "It advertises these IPv6") || strings.Index(serr, "203.0.113.5") > strings.Index(serr, "Apply this?") {
		t.Fatalf("net on: %q %v", serr, err)
	}
}

func TestAgentShellCannotRunPersonOnlyCommandsEvenAtATerminal(t *testing.T) {
	d := newDaemonForCLI(t)
	for _, env := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_THREAD_ID", "GEMINI_CLI", "OPENCODE", "CURSOR_AGENT", "ANTIGRAVITY_AGENT", "HERMES_SESSION_ID", "AI_AGENT"} {
		inShell(t, map[string]string{env: "1"})
		for _, args := range [][]string{
			{"confirm", "req-1"},
			{"net", "on"},
			{"net", "on", "--outbound-only"},
			{"net", "off"},
			{"room", "files", "team", "keep"},
			{"room", "leave", "team"},
		} {
			_, serr, err := d.run(t, true, "yes\n", args[0], args[1:]...)
			if err == nil || !strings.Contains(err.Error(), "only a person can do this, at a terminal") {
				t.Fatalf("%s a2p2 %v at a terminal: err=%v stderr=%q", env, args, err, serr)
			}
		}

		_, serr, err := d.run(t, true, "yes\n", "room", "invite", "team")
		if err == nil || strings.Contains(serr, "Turn networking on?") {
			t.Fatalf("%s room invite prompted for networking: err=%v stderr=%q", env, err, serr)
		}
	}

	inShell(t, map[string]string{"CLAUDECODE": "1"})
	dReq := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"requests" {
				_ = json.NewEncoder(w).Encode(localapi.RequestsResp{Requests: []localapi.Request{{ID: "req-1", Room: "team", Kind: "member"}}})
				return
			}
			if r.URL.Path == localapi.Prefix+"confirm" {
				t.Errorf("confirm endpoint called from an agent's shell")
			}
			h.ServeHTTP(w, r)
		})
	})
	out, serr, err := dReq.run(t, true, "yes\n", "confirm")
	if err != nil || !strings.Contains(out, "req-1") || strings.Contains(serr, "Approve request") {
		t.Fatalf("bare confirm in agent shell at terminal: out=%q serr=%q err=%v", out, serr, err)
	}

	dJoin := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case localapi.Prefix + "room/join":
				_ = json.NewEncoder(w).Encode(localapi.PreviewResp{Preview: "p1", Room: localapi.JoinRoom{ID: "r1", Label: "team"}})
				return
			case localapi.Prefix + "room/accept":
				t.Errorf("room/accept endpoint called from an agent's shell")
			}
			h.ServeHTTP(w, r)
		})
	})
	_, serr, err = dJoin.run(t, true, "yes\n", "join", someInvite(t))
	if err == nil || !strings.Contains(err.Error(), "only a person can do this, at a terminal") || strings.Contains(serr, "Join on these terms?") {
		t.Fatalf("join in agent shell at terminal: serr=%q err=%v", serr, err)
	}
	if st, err := d.s.Status(context.Background()); err != nil || st.Decided.Request != "" {
		t.Fatalf("agent shell changed networking state: %+v %v", st.Decided, err)
	}
}

func TestAntigravityAndHermesShellsActAsTheirAgentsNotThePerson(t *testing.T) {
	for env, harness := range map[string]string{"ANTIGRAVITY_AGENT": "agy", "HERMES_SESSION_ID": "hermes"} {
		t.Run(harness, func(t *testing.T) {
			d := newDaemonForCLI(t)
			t.Chdir(t.TempDir())
			inShell(t, map[string]string{env: "1"})
			_, serr, err := d.run(t, true, "yes\n", "confirm", "req-1")
			if err == nil || !strings.Contains(err.Error(), "only a person can do this, at a terminal") {
				t.Fatalf("confirm: err=%v stderr=%q", err, serr)
			}
			_, serr, err = d.run(t, true, "", "send", "--room", "team", "hello")
			if err != nil || !strings.Contains(serr, "acting as "+harness+"-"+agentDirName()+"@") {
				t.Fatalf("send: err=%v stderr=%q", err, serr)
			}
		})
	}
}

func TestDemoPTYClearsEveryAgentShellVar(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join("..", "..", "scripts", "demo_pty.py"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, a := range agentShells {
		if !strings.Contains(src, `"`+a.env+`"`) {
			t.Errorf("scripts/demo_pty.py does not clear agentShells variable %q", a.env)
		}
	}
}

func agentDirName() string { return filepath.Base(agentDir()) }
