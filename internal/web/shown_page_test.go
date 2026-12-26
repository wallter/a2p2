package web

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func (e *env) questions(t *testing.T) []localapi.Entry {
	t.Helper()
	return e.state(t).Questions
}

func (e *env) seenOK(t *testing.T, q localapi.Entry) bool {
	t.Helper()
	c, b := e.do(t, "POST", "/api/seen", map[string]any{"entries": []map[string]string{{"key": q.Key, "version": q.Version}}}, nil)
	if c != 200 {
		t.Fatalf("seen: %d %s", c, b)
	}
	return strings.Contains(string(b), `"ok":true`)
}

func TestThePageCannotAnswerOrReportHandledAQuestionReplacedAfterItWasDrawn(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	q, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "May I delete the staging database?", Choices: []string{"yes"}, To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	qs := e.questions(t)
	if len(qs) != 1 || qs[0].ID != q.ID {
		t.Fatalf("questions %+v", qs)
	}
	drawn := qs[0]
	if e.seenOK(t, drawn) || len(e.questions(t)) != 1 {
		t.Fatal("reading a question closed it")
	}
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Replaces: q.ID, Text: "May I delete the production database?"}); err != nil {
		t.Fatal(err)
	}
	e.questions(t)
	if c, b := e.do(t, "POST", "/api/send", map[string]any{"text": "yes", "reply_to": q.ID, "reply_version": drawn.Version}, nil); c != 400 ||
		!strings.Contains(string(b), "new text since you were shown it") {
		t.Fatalf("reply to the text drawn before the replacement: %d %s", c, b)
	}
	if c, b := e.do(t, "POST", "/api/ack", map[string]any{"id": q.ID, "version": drawn.Version}, nil); c != 400 ||
		!strings.Contains(string(b), "new text since you were shown it") {
		t.Fatalf("handled report of the text drawn before the replacement: %d %s", c, b)
	}

	qs = e.questions(t)
	if len(qs) != 1 || qs[0].Version == drawn.Version {
		t.Fatalf("questions after the replacement %+v", qs)
	}
	e.seenOK(t, qs[0])
	if c, b := e.do(t, "POST", "/api/send", map[string]any{"text": "no", "reply_to": q.ID, "reply_version": qs[0].Version}, nil); c != 200 {
		t.Fatalf("reply to the new text drawn: %d %s", c, b)
	}
	if c, b := e.do(t, "POST", "/api/ack", map[string]any{"id": q.ID, "version": qs[0].Version}, nil); c != 200 {
		t.Fatalf("handled report of the new text drawn: %d %s", c, b)
	}
}

func TestThePagesStateRequestKeepsNoReceiptOfWhatItReturns(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	q, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "deploy?", Choices: []string{"yes"}, To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	qs := e.questions(t)
	if len(qs) != 1 {
		t.Fatalf("questions %+v", qs)
	}
	if _, err := e.s.Ack(e.ctx, e.s.HumanID(), q.ID, ""); err == nil || err.Error() != node.ErrAckNotShown.Error() {
		t.Fatalf("ack after only the page's state request: %v, want %v", err, node.ErrAckNotShown)
	}

	stale := qs[0]
	stale.Version = "0000"
	if e.seenOK(t, stale) {
		t.Fatal("seen of a version never listed was confirmed")
	}
	if _, err := e.s.Ack(e.ctx, e.s.HumanID(), q.ID, ""); err == nil || err.Error() != node.ErrAckNotShown.Error() {
		t.Fatalf("ack after a seen of another version: %v, want %v", err, node.ErrAckNotShown)
	}

	if c, b := e.do(t, "POST", "/api/ack", map[string]any{"id": q.ID, "version": qs[0].Version}, nil); c != 200 {
		t.Fatalf("handled report of the text drawn: %d %s", c, b)
	}
}

func TestThePageSendsTheVersionItDrewWithEachAnswerAndReport(t *testing.T) {
	t.Parallel()
	src := []byte(pageSource(t))
	for _, use := range []string{
		`await api("/api/ack", { id: m.id, version: m.version })`,
		`await api("/api/send", { room: m.room, text, reply_to: m.id, reply_version: m.version });`,
		`body.reply_to = S.reply.id; body.reply_version = S.reply.version;`,
	} {
		if !regexp.MustCompile(regexp.QuoteMeta(use)).Match(src) {
			t.Errorf("the page no longer sends the version drawn with %q", use)
		}
	}
	if n := len(regexp.MustCompile(`api\("/api/ack"`).FindAll(src, -1)); n != 1 {
		t.Errorf("the page calls /api/ack %d times, want once (with the version)", n)
	}
}

func TestPageKeepsQuestionsBeyondTheUnreadLimit(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	var hidden node.Sent
	for range node.MaxInboxLimit + 1 {
		sent, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "room update"})
		if err != nil {
			t.Fatal(err)
		}
		hidden = sent
	}
	q, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "ready?", Choices: []string{"yes"}, To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	st := e.state(t)
	if len(st.Unread) != node.MaxInboxLimit {
		t.Fatalf("got %d unread entries", len(st.Unread))
	}
	for _, m := range st.Unread {
		if m.ID == hidden.ID || m.ID == q.ID {
			t.Fatalf("entry beyond the page appeared in unread: %s", m.ID)
		}
	}
	if len(st.Questions) != 1 || st.Questions[0].ID != q.ID {
		t.Fatalf("questions %+v", st.Questions)
	}
	if len(st.Alerts) != 1 || st.Alerts[0].Kind != node.AlertQuestion || st.Alerts[0].ID != q.ID {
		t.Fatalf("alerts %+v", st.Alerts)
	}
	if e.seenOK(t, localapi.Entry{Key: hidden.ID, Version: hidden.ID}) {
		t.Fatal("confirmed a message outside both lists")
	}
	e.do(t, "POST", "/api/ack", map[string]any{"id": q.ID, "version": st.Questions[0].Version}, nil)
	if len(e.questions(t)) != 0 {
		t.Fatal("could not clear the question beyond the unread limit")
	}
}

func TestPageReservesUnreadForRoomMail(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	parent, err := e.s.Send(e.ctx, node.SendInput{Agent: e.s.HumanID(), Text: "Start here"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range node.MaxInboxLimit {
		in := node.SendInput{Agent: alice, Text: "Ready?", Choices: []string{"yes"}, To: []string{e.s.HumanID()}}
		if i%2 == 1 {
			in.ReplyTo, in.Text, in.Choices = parent.ID, "Progress report", nil
		}
		if _, err := e.s.Send(e.ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	mail, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "Room update"})
	if err != nil {
		t.Fatal(err)
	}
	st := e.state(t)
	if len(st.Questions) != node.MaxInboxLimit/2 || len(st.Replies) != node.MaxInboxLimit/2 {
		t.Fatalf("got %d questions and %d replies", len(st.Questions), len(st.Replies))
	}
	if len(st.Unread) != 1 || st.Unread[0].ID != mail.ID {
		t.Fatalf("want only the room update, got %d unread entries", len(st.Unread))
	}
	if !e.seenOK(t, st.Unread[0]) {
		t.Fatal("could not confirm the room update")
	}
	after := e.state(t)
	if len(after.Unread) != 0 || len(after.Questions) != len(st.Questions) || len(after.Replies) != len(st.Replies) {
		t.Fatalf("after confirmation: %d ordinary, %d questions, %d replies", len(after.Unread), len(after.Questions), len(after.Replies))
	}
}

func TestConsoleCountsAllRoomsButPagesOnlyTheSelectedRoom(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	quiet, err := e.s.CreateRoom(e.ctx, "quiet")
	if err != nil {
		t.Fatal(err)
	}
	for range node.MaxInboxLimit + 1 {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "busy update"}); err != nil {
			t.Fatal(err)
		}
	}
	update, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: quiet.ID, Text: "quiet update"})
	if err != nil {
		t.Fatal(err)
	}
	c, b := e.do(t, "GET", "/api/state?check=1", nil, nil)
	var check map[string]any
	if c != 200 || json.Unmarshal(b, &check) != nil || len(check) != 1 || check["run"] == nil || check["run"] == "" {
		t.Errorf("expected only the run check, got %d fields", len(check))
	}
	local := e.s.LocalRoom()
	st := e.state(t)
	if len(st.Unread) != node.MaxInboxLimit || st.Counts[local] != node.MaxInboxLimit+1 || st.Counts[quiet.ID] != 1 {
		t.Errorf("local page has %d entries, counts %v", len(st.Unread), st.Counts)
	}
	st = e.roomState(t, quiet.ID)
	if len(st.Unread) != 1 || st.Unread[0].ID != update.ID {
		t.Fatalf("wanted the quiet room update, got %d entries", len(st.Unread))
	}
	m := st.Unread[0]
	if e.seenOK(t, m) {
		t.Fatal("a local page confirmed another room's mail")
	}
	c, b = e.do(t, "POST", "/api/seen", map[string]any{"room": quiet.ID, "entries": []map[string]string{{"key": m.Key, "version": m.Version}}}, nil)
	if c != 200 || !strings.Contains(string(b), `"ok":true`) {
		t.Fatalf("quiet room receipt: %d %s", c, b)
	}
	after := e.roomState(t, quiet.ID)
	if len(after.Unread) != 0 || after.Counts[quiet.ID] != 0 || after.Counts[local] != node.MaxInboxLimit+1 {
		t.Fatalf("after reading quiet room: %v", after.Counts)
	}
}
