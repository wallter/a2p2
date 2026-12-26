package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type personAsked struct {
	t            *testing.T
	ctx          context.Context
	s            *Surface
	a, b         *fnode
	room, alice  string
	human, asked string
}

func askThePerson(t *testing.T) *personAsked {
	t.Helper()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(ctx, "test", "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	p := &personAsked{t: t, ctx: ctx, s: s, a: a, b: b, room: room, alice: ag.ID, human: s.HumanID()}
	q, err := s.Send(ctx, SendInput{Agent: ag.ID, Room: room, Text: "Which log?", Choices: []string{"old", "new"}, To: []string{HumanLabel}})
	if err != nil {
		t.Fatal(err)
	}
	p.asked = q.ID
	return p
}

func (p *personAsked) open() []Entry {
	p.t.Helper()
	qs, err := p.s.Questions(p.ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	return qs
}

func (p *personAsked) confirm(request string) Confirmation {
	p.t.Helper()
	v, err := p.s.waitingOne(p.ctx, request)
	if err != nil {
		p.t.Fatal(err)
	}
	c, err := p.s.Confirm(p.ctx, request, true, false, v.Send.Terms, v.Text)
	if err != nil || c.State != store.RequestApproved {
		p.t.Fatalf("confirm: %+v %v", c, err)
	}
	return c
}

func (p *personAsked) reply() SendInput {
	return SendInput{Agent: p.human, ReplyTo: p.asked, Text: "this one"}
}

func withFiles(in SendInput, files ...string) SendInput {
	in.Files = files
	return in
}

func TestAPersonsReplyWithAFileConfirmedLaterClearsTheQuestionOnlyThen(t *testing.T) {
	t.Parallel()
	p := askThePerson(t)
	if err := p.a.st.SetFilesAsk(p.ctx, p.room, true); err != nil {
		t.Fatal(err)
	}
	res, err := p.s.Send(p.ctx, withFiles(p.reply(), writeSource(t, "x.log", "a log")))
	if err != nil || res.State == RequestSent {
		t.Fatalf("send: %+v %v", res, err)
	}
	if qs := p.open(); len(qs) != 1 {
		t.Fatalf("a send that still waits settled the question: %+v", qs)
	}
	p.confirm(res.Request)
	if qs := p.open(); len(qs) != 0 {
		t.Fatalf("still open after the confirm: %+v", qs)
	}
}

func TestAQuestionEditedWhileAFileReplyWaitsStaysOpen(t *testing.T) {
	t.Parallel()
	p := askThePerson(t)
	if err := p.a.st.SetFilesAsk(p.ctx, p.room, true); err != nil {
		t.Fatal(err)
	}
	res, err := p.s.Send(p.ctx, withFiles(p.reply(), writeSource(t, "x.log", "a log")))
	if err != nil {
		t.Fatal(err)
	}
	p.a.tick()
	if _, err := p.s.Send(p.ctx, SendInput{Agent: p.alice, Replaces: p.asked, Text: "Which log now?"}); err != nil {
		t.Fatal(err)
	}
	p.confirm(res.Request)
	if qs := p.open(); len(qs) != 1 || qs[0].Text != "Which log now?" {
		t.Fatalf("an edit the reply never answered must stay open: %+v", qs)
	}
}

func TestASendWithFilesReportsWhatATextSendReports(t *testing.T) {
	t.Parallel()
	p := askThePerson(t)
	file := writeSource(t, "x.log", "a log")
	bob := core.Addressee{Node: p.b.id, Agent: "bob"}
	if err := p.a.st.SetFilesAsk(p.ctx, p.room, false); err != nil {
		t.Fatal(err)
	}
	in := SendInput{Agent: p.alice, Room: p.room, Text: "see", To: []string{bob.Agent + "@" + bob.Node}}
	text, err := p.s.Send(p.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	files, err := p.s.Send(p.ctx, withFiles(in, file))
	if err != nil {
		t.Fatal(err)
	}
	if a, b := p.s.SendNotes(p.ctx, in, text), p.s.SendNotes(p.ctx, in, files); len(a) != 1 || !slices.Equal(a, b) {
		t.Fatalf("text %q, files %q", a, b)
	}

	root := p.asked
	for i := range core.MaxTo + 2 {
		ag, err := p.s.Register(p.ctx, "test", fmt.Sprintf("w%02d", i), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.s.Send(p.ctx, SendInput{Agent: ag.ID, ReplyTo: root, Text: "me too"}); err != nil {
			t.Fatal(err)
		}
	}
	thread := SendInput{Agent: p.alice, ReplyTo: root, Text: "all of you", To: []string{All}}
	text, err = p.s.Send(p.ctx, thread)
	if err != nil {
		t.Fatal(err)
	}
	files, err = p.s.Send(p.ctx, withFiles(thread, file))
	if err != nil {
		t.Fatal(err)
	}
	if len(text.NotTold) == 0 || !slices.Equal(files.NotTold, text.NotTold) {
		t.Fatalf("left out: text %v, files %v", text.NotTold, files.NotTold)
	}
}

func samePrefix(t *testing.T) (first, second string) {
	t.Helper()
	seen := map[string]string{}
	for i := 0; i < 1<<21; i++ {
		body := fmt.Sprintf("file %d", i)
		p := core.SHA384Hex([]byte(body))[:MinFetchPrefix]
		if prior, ok := seen[p]; ok {
			return prior, body
		}
		seen[p] = body
	}
	t.Fatal("no two bodies share a prefix")
	return "", ""
}

func TestFetchTakesAPrefixThatNamesOneFileTheAgentMayFetch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(ctx, "test", "reader", "")
	if err != nil {
		t.Fatal(err)
	}
	one, two := samePrefix(t)
	sha1, sha2 := core.SHA384Hex([]byte(one)), core.SHA384Hex([]byte(two))
	shared := sha1[:MinFetchPrefix]
	_, _ = a.sendFiles(room, "alice", "two files", writeSource(t, "one.txt", one), writeSource(t, "two.txt", two))
	b.pullAll(room, a)
	b.tickFiles()
	fetch := func(sha string) (FetchResult, error) {
		return s.Fetch(ctx, ag.ID, room, sha, "", time.Second)
	}
	refusal := func(sha string, want ...string) {
		t.Helper()
		_, err := fetch(sha)
		for _, w := range want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Fatalf("fetch %s: %v, want %q", sha, err, w)
			}
		}
	}
	refusal(sha1[:16], "no file shown to reader has a sha384 that starts "+sha1[:16])
	es, err := s.History(ctx, ag.ID, room, "", 0)
	if err != nil || len(es) != 1 {
		t.Fatalf("history: %+v %v", es, err)
	}
	refusal(shared, "give more", sha1[:16], sha2[:16], "one.txt", "two.txt")
	refusal(sha1[:MinFetchPrefix-1], "at least 8")
	refusal(strings.Repeat("0", 16), "no file shown to reader")
	long := MinFetchPrefix + 1
	for sha1[:long] == sha2[:long] {
		long++
	}
	r, err := fetch(sha1[:long])
	b.f.Wait()
	if err != nil || r.Name != "one.txt" {
		t.Fatalf("fetch a unique prefix: %+v %v", r, err)
	}
}

func TestAReplacedQuestionKeepsItsChoices(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	q := e.send(SendInput{Agent: alice, Text: "Ship it?", To: []string{bob}, Choices: []string{"Yes", "No"}})
	e.send(SendInput{Agent: alice, Replaces: q.ID, Text: "Ship it today?"})
	choicesOf := func(what string, es []Entry) {
		t.Helper()
		for _, x := range es {
			if x.ID == q.ID && x.Kind == EntryMessage {
				if x.Text != "Ship it today?" || !slices.Equal(x.Choices, []string{"Yes", "No"}) {
					t.Fatalf("%s: text %q choices %v", what, x.Text, x.Choices)
				}
				return
			}
		}
		t.Fatalf("%s: no entry for the question in %+v", what, es)
	}
	th, err := e.s.Thread(ctx, bob, q.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	choicesOf("thread", th)
	hist, err := e.s.History(ctx, "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	choicesOf("history", hist)
	choicesOf("inbox", e.read(bob))
}
