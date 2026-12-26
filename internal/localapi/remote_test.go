package localapi

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

const elsewhere = "the computer elsewhere"

type args = map[string]any

// fromElsewhere is m as a computer sees it that may see and write.
func fromElsewhere(m *machine) remote.Serve {
	h := RemoteHost(m.s, "t", nil)
	h.Rights = func(context.Context, string) ([]remote.Right, error) {
		return []remote.Right{remote.See, remote.Write}, nil
	}
	return remote.NewServe(h)
}

func ask[T any](t *testing.T, serve remote.Serve, from, op, key string, in args) (out T, refused string) {
	t.Helper()
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	r := serve(t.Context(), from, remote.Request{Op: op, Args: b, Key: key})
	if r.Code != "" {
		return out, r.Code + ": " + r.Error
	}
	if err := json.Unmarshal(r.Result, &out); err != nil {
		t.Fatalf("%s: %v in %s", op, err, r.Result)
	}
	return out, ""
}

func registerBob(t *testing.T, m *machine) string {
	t.Helper()
	return call[store.Agent](t, m.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/bob"}).ID
}

func openQuestions(t *testing.T, m *machine) int {
	t.Helper()
	qs, err := m.s.Questions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return len(qs)
}

func TestEveryRemoteOperationHasItsHandlerAndNothingElseDoes(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	var ops []string
	for _, op := range remote.Ops {
		ops = append(ops, op.Name)
	}
	slices.Sort(ops)
	if hs := slices.Sorted(maps.Keys(RemoteHost(a.s, "t", nil).Handlers)); !slices.Equal(hs, ops) {
		t.Fatalf("handlers %v, operations %v", hs, ops)
	}
}

// The person here has read nothing when they read it elsewhere, and has no
// receipt either: an ack here still says to read it first.
func TestReadingFromElsewhereMarksNothing(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	serve, bob := fromElsewhere(a), registerBob(t, a)
	m := call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: "may I?", To: []string{"human"}})
	reads := map[string]args{"status": {}, "rooms": {"room": "local"}, "history": {"limit": 5}, "search": {"match": "may"},
		"thread": {"id": m.ID}, "trace": {"id": m.ID}, "agents": {}, "requests": {}}
	for op, in := range reads {
		out, bad := ask[json.RawMessage](t, serve, elsewhere, op, "", in)
		if bad != "" {
			t.Errorf("%s: %s", op, bad)
		}
		if has := strings.Contains(string(out), "may I?"); has != slices.Contains([]string{"history", "search", "thread"}, op) {
			t.Errorf("%s answers %s", op, out)
		}
		if op == "agents" && (strings.Contains(string(out), "/w/bob") || !strings.Contains(string(out), bob)) {
			t.Errorf("agents: %s", out)
		}
	}
	userError(t, a.c, "ack", AckReq{Agent: a.human, ID: m.ID})
	if in := call[InboxResp](t, a.c, "inbox", InboxReq{Agent: a.human}); len(in.Entries) != 1 {
		t.Fatalf("read elsewhere, and gone here: %+v", in)
	}
}

func TestAMessageFromElsewhereIsOneOfThePersonHere(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	bob := registerBob(t, a)
	sent, bad := ask[SendResp](t, fromElsewhere(a), elsewhere, "send", "k", args{"text": "go on", "to": []string{bob}})
	if bad != "" || sent.State != node.RequestSent {
		t.Fatalf("%+v %s", sent, bad)
	}
	in := call[InboxResp](t, a.c, "inbox", InboxReq{Agent: bob})
	if len(in.Entries) != 1 || in.Entries[0].From != a.human || in.Entries[0].ID != sent.ID || in.Entries[0].Text != "go on" {
		t.Fatalf("bob reads %+v", in.Entries)
	}
	log := call[RemoteLogResp](t, a.c, "remote/log", Empty{})
	if len(log.Lines) != 1 || log.Lines[0].Op != "send" || log.Lines[0].About != bob || log.Lines[0].ID != elsewhere {
		t.Fatalf("log %+v", log)
	}
	if text, _ := json.Marshal(log); strings.Contains(string(text), "go on") {
		t.Fatalf("the log holds the text: %s", text)
	}
}

func TestARepeatedWriteFromElsewhereIsDoneOnceAlsoAfterARestart(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	hello := args{"text": "hello", "room": "local"}
	first, bad := ask[SendResp](t, fromElsewhere(a), elsewhere, "send", "k", hello)
	if bad != "" {
		t.Fatal(bad)
	}
	a.st.Close()
	st, err := store.OpenTest(a.db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := node.NewMachine(st, core.DeriveKey(append([]byte{1}, make([]byte, 31)...)), node.MachineOpts{})
	rooms, err := node.OpenRooms(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	s, err := node.OpenSurface(t.Context(), m, rooms, node.SurfaceOpts{Name: "m"})
	if err != nil {
		t.Fatal(err)
	}
	serve := fromElsewhere(&machine{s: s})
	if again, bad := ask[SendResp](t, serve, elsewhere, "send", "k", hello); bad != "" || again.ID != first.ID || !again.Already {
		t.Errorf("repeated: %+v %s", again, bad)
	}
	if _, bad := ask[SendResp](t, serve, elsewhere, "send", "k", args{"text": "another", "room": "local"}); !strings.HasPrefix(bad, remote.CodeBadRequest) {
		t.Errorf("another text with the same key: %q", bad)
	}
	if other, bad := ask[SendResp](t, serve, "a third computer", "send", "k", hello); bad != "" || other.ID == first.ID {
		t.Errorf("the same key of another computer: %+v %s", other, bad)
	}
	if h, bad := ask[Entries](t, serve, elsewhere, "history", "", args{}); bad != "" || len(h.Entries) != 2 {
		t.Errorf("%d messages, want 2 %s", len(h.Entries), bad)
	}
}

func TestMailOfThePersonIsAnsweredAndHandledFromElsewhere(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	serve, bob := fromElsewhere(a), registerBob(t, a)
	question := func(text string) Entry {
		t.Helper()
		m := call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: text, To: []string{"human"}, Choices: []string{"yes", "no"}})
		es, bad := ask[Entries](t, serve, elsewhere, "thread", "", args{"id": m.ID})
		if bad != "" || len(es.Entries) != 1 {
			t.Fatalf("%+v %s", es, bad)
		}
		return es.Entries[0]
	}
	q := question("deploy?")
	sent, bad := ask[SendResp](t, serve, elsewhere, "send", "1", args{"text": "yes", "reply_to": q.ID, "reply_version": q.Version})
	if n := openQuestions(t, a); bad != "" || len(sent.Notes) != 0 || n != 0 {
		t.Fatalf("answered: %+v %s, %d questions open", sent, bad, n)
	}
	if tr := call[TraceResp](t, a.c, "trace", IDReq{ID: q.ID}); len(tr.Handled) != 1 || tr.Handled[0].Agent != a.human {
		t.Fatalf("not handled: %+v", tr.Handled)
	}

	q = question("remove it?")
	for what, in := range map[string]args{"no version": {"id": q.ID}, "another version": {"id": q.ID, "version": strings.Repeat("0", len(q.Version))}} {
		if _, bad := ask[AckResp](t, serve, elsewhere, "ack", "2", in); !strings.HasPrefix(bad, remote.CodeBadRequest) || openQuestions(t, a) != 1 {
			t.Errorf("%s: %q", what, bad)
		}
	}
	for range 2 {
		if h, bad := ask[AckResp](t, serve, elsewhere, "ack", "3", args{"id": q.ID, "version": q.Version}); bad != "" || h.Handled == "" || openQuestions(t, a) != 0 {
			t.Fatalf("ack: %+v %s", h, bad)
		}
	}
}

// A lost answer is asked for again: by then the question may have another text.
func TestARepeatedAnswerSettlesNoNewerTextOfTheQuestion(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	serve, bob := fromElsewhere(a), registerBob(t, a)
	m := call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: "deploy a?", To: []string{"human"}})
	es, _ := ask[Entries](t, serve, elsewhere, "thread", "", args{"id": m.ID})
	reply := args{"text": "yes", "reply_to": m.ID, "reply_version": es.Entries[0].Version}
	if _, bad := ask[SendResp](t, serve, elsewhere, "send", "k", reply); bad != "" {
		t.Fatal(bad)
	}
	call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: "deploy b?", Replaces: m.ID})
	if again, bad := ask[SendResp](t, serve, elsewhere, "send", "k", reply); bad != "" || !again.Already {
		t.Fatalf("%+v %s", again, bad)
	}
	if n := openQuestions(t, a); n != 1 {
		t.Fatalf("%d questions open, want the new text", n)
	}
}

func TestALongHistoryOrThreadComesInPages(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	serve := fromElsewhere(a)
	root := call[SendResp](t, a.c, "send", SendReq{Agent: a.human, Text: "root"}).ID
	const n = 25
	for range n {
		call[SendResp](t, a.c, "send", SendReq{Agent: a.human, Text: strings.Repeat("<", 15000), ReplyTo: root}) // six bytes each in JSON
	}
	for _, op := range []string{"history", "thread"} {
		in, pages, got := args{"limit": 100}, 0, map[string]bool{}
		if op == "thread" {
			in = args{"id": root}
		}
		for more := true; more; pages++ {
			es, bad := ask[Entries](t, serve, elsewhere, op, "", in)
			if bad != "" || len(es.Entries) == 0 {
				t.Fatalf("%s, page %d: %s", op, pages, bad)
			}
			for _, e := range es.Entries {
				got[e.ID] = true
			}
			if op == "thread" {
				in["after"] = es.Entries[len(es.Entries)-1].ID
			} else {
				in["before"] = es.Entries[0].ID
			}
			more = es.More
		}
		if len(got) != n+1 || pages < 3 {
			t.Errorf("%s: %d messages in %d pages", op, len(got), pages)
		}
	}
}

func TestWhatWaitsForThePersonIsSeenFromElsewhereAndStaysUnread(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	bob, me := registerBob(t, a), a.s.HumanID()
	send := func(text string, in SendReq) string {
		in.Agent, in.Text = bob, text
		return call[SendResp](t, a.c, "send", in).Message
	}
	first := send("which one?", SendReq{Room: "local", To: []string{me}, Choices: []string{"left", "right"}})
	mine := call[SendResp](t, a.c, "send", SendReq{Agent: me, Room: "local", Text: "do it", To: []string{bob}}).Message
	send("done", SendReq{ReplyTo: mine, To: []string{me}})
	send("only for the room", SendReq{Room: "local"})

	serve := fromElsewhere(a)
	status := func() RemoteStatus {
		st, refused := ask[RemoteStatus](t, serve, elsewhere, "status", "", nil)
		if refused != "" {
			t.Fatal(refused)
		}
		return st
	}
	before := status()
	for range 2 {
		m, refused := ask[RemoteMail](t, serve, elsewhere, "mail", "", nil)
		if refused != "" || len(m.Questions) != 1 || m.Questions[0].ID != first || len(m.Questions[0].Choices) != 2 ||
			len(m.Replies) != 1 || m.Replies[0].Text != "done" || m.More || m.Activity[a.s.LocalRoom()] == 0 {
			t.Fatalf("mail: %s %+v", refused, m)
		}
	}
	if st := status(); st.Changed != before.Changed || !slices.Equal(st.May, []remote.Right{remote.See, remote.Write}) {
		t.Fatalf("reading changed something: %+v, then %+v", before, st)
	}
	send("and now?", SendReq{Room: "local", To: []string{me}})
	if status().Changed == before.Changed {
		t.Fatal("a new message does not show in changed")
	}
	if n := openQuestions(t, a); n < 2 {
		t.Fatalf("%d questions are left", n)
	}
}

func TestTheVersionOfARoomTellsWhenItsMessagesLookDifferent(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	serve, bob := fromElsewhere(a), registerBob(t, a)
	other := call[Room](t, a.c, "room/create", RoomReq{Room: "other"}).ID
	versions := func() map[string]string {
		t.Helper()
		out, bad := ask[RemoteRooms](t, serve, elsewhere, "rooms", "", nil)
		if bad != "" || len(out.Versions) != len(out.Rooms) {
			t.Fatalf("%s %+v", bad, out)
		}
		return out.Versions
	}
	last, here := versions(), a.s.LocalRoom()
	step := func(name string, moves bool, do func()) {
		t.Helper()
		do()
		now := versions()
		if (now[here] != last[here]) != moves {
			t.Errorf("%s: from %s to %s", name, last[here], now[here])
		}
		last = now
	}
	var m SendResp
	send := func(r SendReq) func() {
		return func() { t.Helper(); r.Agent = bob; m = call[SendResp](t, a.c, "send", r) }
	}
	step("nothing", false, func() {})
	step("a message", true, send(SendReq{Text: "may I?", To: []string{"human"}}))
	first := m.ID
	step("a message in another room", false, send(SendReq{Room: other, Text: "elsewhere"}))
	step("an agent reads", false, func() { call[InboxResp](t, a.c, "inbox", InboxReq{Agent: bob}) })
	step("the person reads", false, func() {
		for _, e := range call[InboxResp](t, a.c, "inbox", InboxReq{Agent: a.human}).Entries {
			call[SeenResp](t, a.c, "seen", SeenReq{Agent: a.human, Entries: []SeenEntry{{Key: e.Key, Version: e.Version}}})
		}
	})
	step("handled", true, func() { call[AckResp](t, a.c, "ack", AckReq{Agent: a.human, ID: first}) })
	step("an edit", true, send(SendReq{Replaces: first, Text: "may I now?"}))
	step("a withdrawal", true, send(SendReq{Replaces: first}))
}
