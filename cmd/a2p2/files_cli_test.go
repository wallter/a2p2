package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// daemonForCLI is one machine with attachments behind a real local API,
// for commands run as a person would run them.
type daemonForCLI struct {
	brokenOut bool // run: every write to stdout fails
	s         *node.Surface
	rooms     *node.Rooms
	cl        *localapi.Client
	home      string // set when the daemon has a home of its own (wholeDaemon)
	// sock, h and srv let a test stop and start the local API (restart).
	sock string
	h    http.Handler
	srv  *http.Server
	st   *store.Store
	info localapi.Info
}

func newDaemonForCLI(t *testing.T) *daemonForCLI {
	t.Helper()
	return newDaemonForCLIWith(t, nil)
}

// newDaemonForCLIWith is newDaemonForCLI with wrap around the local API's
// handler.
func newDaemonForCLIWith(t *testing.T, wrap func(http.Handler) http.Handler) *daemonForCLI {
	t.Helper()
	return newDaemonForCLIInfo(t, wrap, localapi.Info{Version: "t"})
}

// cliTestNetwork is the networking state the next test daemon applies.
var cliTestNetwork node.Network

// newDaemonForCLIInfo is newDaemonForCLIWith whose local API reports info.
func newDaemonForCLIInfo(t *testing.T, wrap func(http.Handler) http.Handler, info localapi.Info) *daemonForCLI {
	t.Helper()
	return newDaemonForCLISurface(t, wrap, info, nil)
}

// newDaemonForCLISurface is newDaemonForCLIInfo whose surface options
// opts changes (with the machine's rooms, for a joiner).
func newDaemonForCLISurface(t *testing.T, wrap func(http.Handler) http.Handler, info localapi.Info,
	opts func(*node.Rooms, *node.SurfaceOpts)) *daemonForCLI {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := node.NewMachine(st, derive(append([]byte{5}, make([]byte, 31)...)), node.MachineOpts{})
	rooms, err := node.OpenRooms(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := node.NewFiles(rooms, nil, node.FilesOpts{}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	so := node.SurfaceOpts{Name: "m", Network: cliTestNetwork}
	if opts != nil {
		opts(rooms, &so)
	}
	s, err := node.OpenSurface(ctx, m, rooms, so)
	if err != nil {
		t.Fatal(err)
	}
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	h := localapi.Handler(s, info)
	if wrap != nil {
		h = wrap(h)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	d := &daemonForCLI{s: s, rooms: rooms, cl: localapi.NewClient(filepath.Join(dir, "s")), sock: filepath.Join(dir, "s"), h: h, srv: srv, st: st, info: info}
	if _, err := s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	return d
}

// run runs one command against d with stdin answering asks, at a
// terminal or not, and returns what it wrote to stdout and stderr.
func (d *daemonForCLI) run(t *testing.T, atTerminal bool, answers string, name string, args ...string) (string, string, error) {
	t.Helper()
	if d.home != "" {
		t.Setenv("A2P2_HOME", d.home)
	}
	oldTerm, oldIn, oldOut, oldErr := terminal, stdin, os.Stdout, os.Stderr
	t.Cleanup(func() { terminal, stdin, stdinEnded, os.Stdout, os.Stderr = oldTerm, oldIn, false, oldOut, oldErr })
	terminal = func() bool { return atTerminal }
	stdin, stdinEnded = bufio.NewReader(strings.NewReader(answers)), false
	ro, wo, _ := os.Pipe()
	if d.brokenOut {
		ro.Close() // every write to stdout fails
	}
	re, we, _ := os.Pipe()
	os.Stdout, os.Stderr = wo, we
	outc, errc := make(chan string), make(chan string)
	go func() { b, _ := io.ReadAll(ro); outc <- string(b) }()
	go func() { b, _ := io.ReadAll(re); errc <- string(b) }()
	c := newCmd(context.Background(), name)
	c.fs.SetOutput(io.Discard)
	c.cl = d.cl
	var err error
	switch name {
	case "send":
		err = send(c, args)
	case "room":
		err = room(c, args)
	case "confirm":
		err = confirm(c, args)
	case "status":
		err = statusCmd(c, args)
	case "trace":
		err = traceCmd(c, args)
	case "inbox":
		err = inbox(c, args)
	case "wait":
		err = waitCmd(c, args)
	case "ack":
		err = ack(c, args)
	case "history":
		err = history(c, args)
	case "search":
		err = search(c, args)
	case "fetch":
		err = fetch(c, args)
	case "net":
		err = netCmd(c, args)
	case "join":
		err = join(c, args)
	case "ui":
		err = uiCmd(c, args)
	case "invite":
		err = invite(c, args)
	case "allow":
		err = allowCmd(c, args)
	default:
		t.Fatalf("no command %s here", name)
	}
	wo.Close()
	we.Close()
	out, serr := <-outc, <-errc
	ro.Close()
	re.Close()
	terminal, stdin, os.Stdout, os.Stderr = oldTerm, oldIn, oldOut, oldErr
	return out, serr, err
}

func (d *daemonForCLI) mode(t *testing.T) string {
	t.Helper()
	v, err := d.s.RoomFiles(context.Background(), "team", "")
	if err != nil {
		t.Fatal(err)
	}
	return v.Mode
}

// Finding 1: changing a room's files setting is a person's decision,
// asked at a terminal; reading it needs none.
func TestRoomFilesChangesTheSettingOnlyAtATerminalAfterAYes(t *testing.T) {
	d := newDaemonForCLI(t)
	if out, _, err := d.run(t, false, "", "room", "files", "team"); err != nil || !strings.Contains(out, "files carry") {
		t.Fatalf("read without a terminal: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "yes\n", "room", "files", "team", "keep"); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("change without a terminal: %v", err)
	}
	if d.mode(t) != store.FilesCarry {
		t.Fatal("changed without a terminal")
	}
	if _, serr, err := d.run(t, true, "no\n", "room", "files", "team", "keep"); err == nil || !strings.Contains(serr, "fetches and keeps every file") {
		t.Fatalf("change answered no: %q %v", serr, err)
	}
	if d.mode(t) != store.FilesCarry {
		t.Fatal("changed without a yes")
	}
	if out, _, err := d.run(t, true, "yes\n", "room", "files", "team", "keep"); err != nil || !strings.Contains(out, "files keep") {
		t.Fatalf("change at a terminal: %q %v", out, err)
	}
	if d.mode(t) != store.FilesKeep {
		t.Fatal("not changed after a yes at a terminal")
	}
}

// Finding 2 and 9: a2p2 send --file answers with the request alone and
// a relative path is sent as an absolute one; a path that cannot be
// staged is refused with the reason it cannot (D107).
func TestSendWithAFilePrintsTheRequestAloneAndSendsAnAbsolutePath(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.AskBeforeFiles(context.Background(), "team", true); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir()) // the daemon shows the path resolved
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build.log"), []byte("line one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	out, _, err := d.run(t, true, "", "send", "--room", "team", "--file", "build.log", "the log")
	if err != nil || !strings.Contains(out, " waiting: a person must confirm") || strings.Contains(out, "build.log") || strings.Contains(out, "bytes") {
		t.Fatalf("send: %q %v", out, err)
	}
	qs, err := d.s.Waiting(context.Background())
	if err != nil || len(qs) != 1 || qs[0].Send == nil || len(qs[0].Send.Files) != 1 || qs[0].Send.Files[0].Path != filepath.Join(dir, "build.log") {
		t.Fatalf("request: %+v %v", qs, err)
	}
	if _, _, err := d.run(t, true, "", "send", "--room", "team", "--file", "missing.log", "x"); err == nil || !strings.Contains(err.Error(), "there is no such file") || !strings.Contains(err.Error(), filepath.Join(dir, "missing.log")) {
		t.Fatalf("missing file: %v", err)
	}
}

// Findings 5 and 9: the approval of a replacement, rendered by a2p2
// confirm from a real request, shows the recipients it keeps, the version
// it replaces and every line of the new text escaped, and the approval
// carries the terms shown.
func TestConfirmRendersAReplacementWithItsRecipientsVersionAndWholeText(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.AskBeforeFiles(context.Background(), "team", true); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	alice, err := d.s.Register(ctx, "test", "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := d.s.Register(ctx, "test", "bob", "")
	if err != nil {
		t.Fatal(err)
	}
	aliceID, bobID := alice.Label+"@"+d.s.HumanID()[len("human@"):], bob.Label+"@"+d.s.HumanID()[len("human@"):]
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := d.s.SendFiles(ctx, node.SendInput{Agent: aliceID, Room: "team", To: []string{bobID}, Text: "first"}, []string{p})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, true, "yes\n", "confirm", first.Request); err != nil {
		t.Fatal(err)
	}
	qs, _ := d.s.Waiting(ctx)
	if len(qs) != 0 {
		t.Fatalf("still waiting: %+v", qs)
	}
	in, err := d.s.Inbox(ctx, bobID, "team", node.InboxOpts{})
	if err != nil || len(in.Entries) != 1 {
		t.Fatalf("bob's inbox: %+v %v", in, err)
	}
	msg := in.Entries[0].ID
	second, err := d.s.SendFiles(ctx, node.SendInput{Agent: aliceID, Replaces: msg, Text: "new first line\nsecond \u202eline\nthird"}, []string{p})
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "confirm")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"to        " + bobID, "replaces  " + msg + `: "first"`, "its version " + msg,
		"keeps its recipients", "text      | new first line\n", `          | second \u{202e}line` + "\n", "          | third\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.ContainsRune(out, 0x202e) {
		t.Fatalf("an unescaped bidirectional character: %q", out)
	}
	if _, _, err := d.run(t, true, "yes\n", "confirm", second.Request); err != nil {
		t.Fatalf("approve with the terms shown: %v", err)
	}
}

// A send that waits because a file looks like a secret says so where the
// person decides it, and one that does not look so goes out (D102).
func TestConfirmSaysWhichFileLooksLikeASecret(t *testing.T) {
	d := newDaemonForCLI(t)
	dir := t.TempDir()
	for _, n := range []string{"server.key", "plain.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, _, err := d.run(t, true, "", "send", "--room", "team", "--file", filepath.Join(dir, "plain.txt"), "x"); err != nil || strings.Contains(out, "waiting") {
		t.Fatalf("a plain file: %q %v", out, err)
	}
	if out, _, err := d.run(t, true, "", "send", "--room", "team", "--file", filepath.Join(dir, "server.key"), "x"); err != nil || !strings.Contains(out, "waiting") {
		t.Fatalf("a key: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "confirm"); err != nil || !strings.Contains(out, "WARNING") || !strings.Contains(out, "server.key") || !strings.Contains(out, "secret") {
		t.Fatalf("confirm: %q %v", out, err)
	}
}

// [D109] a2p2 search TEXT finds the messages whose text holds TEXT, a
// case-insensitive substring, newest last as history prints, in every room
// without --room; a2p2 history TEXT is the same read. Nothing is marked
// seen, and an empty answer names what was searched.
func TestSearchFindsTheWordInEveryRoomAndHistoryDoesTheSame(t *testing.T) {
	d := newDaemonForCLI(t)
	for _, text := range []string{"the Unicorn report", "a plain note"} {
		if _, _, err := d.run(t, true, "", "send", "--room", "team", text); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, true, "", "search", "unicorn")
	if err != nil || !strings.Contains(out, "the Unicorn report") || strings.Contains(out, "a plain note") {
		t.Fatalf("search: %q %v", out, err)
	}
	if out, _, err = d.run(t, true, "", "search", "UNICORN", "--room", "team"); err != nil || !strings.Contains(out, "the Unicorn report") {
		t.Fatalf("search in team: %q %v", out, err)
	}
	if out, _, err = d.run(t, true, "", "history", "zebra"); err != nil || !strings.Contains(out, `No message holds "zebra"`) {
		t.Fatalf("history with no match: %q %v", out, err)
	}
	if _, _, err = d.run(t, true, "", "search", "one", "two"); err == nil || !errors.Is(err, errUsage) {
		t.Fatalf("search with two words: %v", err)
	}
}

// [D109] fetch waits up to 30 seconds by default for bytes still coming;
// --wait 0 requests no repeat checks.
func TestFetchRequestsDefaultAndZeroWait(t *testing.T) {
	var (
		mu    sync.Mutex
		waits []int64
	)
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/fetch") {
				b, _ := io.ReadAll(r.Body)
				var req localapi.FetchReq
				if json.Unmarshal(b, &req) == nil {
					mu.Lock()
					waits = append(waits, req.WaitMS)
					mu.Unlock()
				}
				r.Body = io.NopCloser(bytes.NewReader(b))
			}
			h.ServeHTTP(w, r)
		})
	})
	sha := strings.Repeat("ab", 48)
	for _, args := range [][]string{{"fetch", "--as", "bob", sha}, {"fetch", "--as", "bob", "--wait", "0", sha}} {
		if _, _, err := d.run(t, false, "", args[0], args[1:]...); err == nil {
			t.Fatalf("%v: a file no message lists is refused", args)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(waits) != 2 || waits[0] != 30000 || waits[1] != 0 {
		t.Fatalf("waits: %v", waits)
	}
}

// [D109] a fetch of a file no message shown to the acting agent lists
// says what to do: read the message first, or name the agent that did
// with --as. The daemon's sentence gains that way on the command line;
// agent tools read it as it is.
func TestFetchRefusalNamesTheAgentAndTheAsWay(t *testing.T) {
	d := newDaemonForCLI(t)
	sha := strings.Repeat("ab", 48)
	_, _, err := d.run(t, false, "", "fetch", "--as", "bob", sha)
	if err == nil || !strings.Contains(err.Error(), "no message shown to bob lists that file") ||
		!strings.Contains(err.Error(), "read it first, or name the agent that did with --as") ||
		!strings.Contains(err.Error(), "a withdrawn or expired message lists none") {
		t.Fatalf("fetch: %v", err)
	}
}

// [D109] a2p2 send --replaces prints the id the message keeps and readers
// see, the original's, not the replacing record's; --json keeps both with
// clear names: id is the record's, message the message's.
func TestSendReplacesPrintsTheIdTheMessageKeeps(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, true, "", "send", "--room", "team", "v1"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, true, "", "history", "--room", "team", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var h localapi.Entries
	if err := json.Unmarshal([]byte(out), &h); err != nil || len(h.Entries) != 1 {
		t.Fatalf("history: %q %v", out, err)
	}
	first := h.Entries[0].ID
	out, _, err = d.run(t, true, "", "send", "--room", "team", "--replaces", first, "v2")
	if err != nil || strings.TrimSpace(out) != node.ShortID(first) {
		t.Fatalf("the replace printed %q, want the kept id %q, err %v", strings.TrimSpace(out), node.ShortID(first), err)
	}
	out, _, err = d.run(t, true, "", "send", "--room", "team", "--replaces", first, "--json", "v3")
	if err != nil {
		t.Fatal(err)
	}
	var sr localapi.SendResp
	if err := json.Unmarshal([]byte(out), &sr); err != nil || sr.ID == first || sr.Message != first {
		t.Fatalf("--json: record %s, message %s, want a new record and message %s: %v", sr.ID, sr.Message, first, err)
	}
}

// [D109] A send --file with no text says a file goes with a message's
// text, in the command's own form, and does not repeat the --to or --room
// typed.
func TestSendWithAFileAndNoTextSaysAFileGoesWithAMessagesText(t *testing.T) {
	d := newDaemonForCLI(t)
	p := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(p, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := d.run(t, false, "", "send", "--as", "w", "--to", "human", "--room", "team", "--file", p)
	if err == nil || !strings.Contains(err.Error(), `a file goes with a message's text: a2p2 send --file PATH "what it is"`) {
		t.Fatalf("send --file with no text: %v", err)
	}
	if strings.Contains(err.Error(), "--to") || strings.Contains(err.Error(), "--room") {
		t.Fatalf("the refusal repeats the flags typed: %v", err)
	}
}

// A --file send to an unregistered local label prints the same held line as a text send.
func TestSendWithAFileToUnregisteredLabelPrintsHeldLine(t *testing.T) {
	d := newDaemonForCLI(t)
	p := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(p, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, serr, err := d.run(t, false, "", "send", "--as", "alice", "--to", "future", "--file", p, "here")
	if err != nil {
		t.Fatalf("send --file: %v\nstdout: %s\nstderr: %s", err, out, serr)
	}
	if !strings.Contains(serr, "held for future@") || !strings.Contains(serr, "until it first uses a2p2") {
		t.Fatalf("stderr missing held line:\n%s", serr)
	}
}

// The first write committed but the script never received the id (D90).
func TestCLISendClientRefRecoversLostOutput(t *testing.T) {
	d := newDaemonForCLI(t)
	args := []string{"--as", "builder", "--to", "reviewer", "--client-ref", "build-42"}
	d.brokenOut = true
	for _, tail := range [][]string{{"ready"}, {"--json", "ready"}} {
		if _, _, err := d.run(t, false, "", "send", slices.Concat(args, tail)...); exitCode(err) != 1 {
			t.Fatalf("send %v to closed stdout: %v", tail, err)
		}
	}
	d.brokenOut = false
	out, stderr, err := d.run(t, false, "", "send", append(args, "--json", "ready")...)
	var replay localapi.SendResp
	if err != nil || stderr != "" || json.Unmarshal([]byte(out), &replay) != nil || !replay.Already || replay.ID == "" {
		t.Fatalf("retry: %q, %q, %v", out, stderr, err)
	}
	out, diagnostic, err := d.run(t, false, "", "send", append(args, "ready")...)
	if err != nil || strings.TrimSpace(out) != node.ShortID(replay.ID) || strings.TrimSpace(diagnostic) != "already sent" {
		t.Fatalf("plain retry: %q, %q, %v", out, diagnostic, err)
	}
	if _, _, err := d.run(t, false, "", "send", append(args, "failed")...); err == nil || !strings.Contains(err.Error(), "different message") {
		t.Fatalf("changed text: %v", err)
	}
	out, _, err = d.run(t, true, "", "history", "--json")
	var history localapi.Entries
	if err != nil || json.Unmarshal([]byte(out), &history) != nil || len(history.Entries) != 1 || history.Entries[0].ID != replay.ID {
		t.Fatalf("history: %q, %v", out, err)
	}
}

func TestCLISendClientRefReplaysEditWithOriginalMessageID(t *testing.T) {
	d := newDaemonForCLI(t)
	id, _, err := d.run(t, true, "", "send", "v1")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--client-ref", "edit-1", "--replaces", strings.TrimSpace(id), "v2"}
	if _, _, err := d.run(t, true, "", "send", args...); err != nil {
		t.Fatal(err)
	}
	out, diagnostic, err := d.run(t, true, "", "send", args...)
	if err != nil || out != id || strings.TrimSpace(diagnostic) != "already sent" {
		t.Fatalf("edit replay: %q, %q, %v", out, diagnostic, err)
	}
}

func TestCLISendRejectsInvalidClientRefs(t *testing.T) {
	d := newDaemonForCLI(t)
	for _, args := range [][]string{
		{"--client-ref="},
		{"--client-ref", "a", "--client-ref", "b"},
		{"--client-ref", "a", "--file", "notes.txt"},
	} {
		_, _, err := d.run(t, true, "", "send", append(args, "ready")...)
		if !errors.Is(err, errUsage) {
			t.Errorf("%v: want usage error, got %v", args, err)
		}
	}
	for _, key := range []string{strings.Repeat("a", node.MaxClientRef+1), "line\nbreak"} {
		if _, _, err := d.run(t, true, "", "send", "--client-ref", key, "ready"); err == nil || !strings.Contains(err.Error(), "client_ref") {
			t.Errorf("invalid key %q: %v", key, err)
		}
	}
}

func TestCLIReportsLostReplyOutput(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	id := d.mailBob(t, "alice", "test output")
	d.brokenOut = true
	for _, cmd := range [][]string{
		{"status"}, {"trace", id}, {"room", "list"}, {"confirm"},
		{"history", "--as", "bob"}, {"search", "--as", "bob", "test"},
		{"inbox", "--as", "bob", "--levels"}, {"inbox", "--as", "bob", "--thread", id},
	} {
		for _, jsonMode := range []bool{false, true} {
			args := cmd[1:]
			if jsonMode {
				args = append([]string{"--json"}, args...)
			}
			var write *os.PathError
			if _, _, err := d.run(t, false, "", cmd[0], args...); exitCode(err) != 1 || !errors.As(err, &write) || write.Op != "write" {
				t.Errorf("%v json=%t: %v, want broken pipe", cmd, jsonMode, err)
			}
		}
	}
}
