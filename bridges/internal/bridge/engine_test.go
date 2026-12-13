package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/wallter/a2p2/bridges/internal/a2p2"
	"github.com/wallter/a2p2/bridges/internal/config"
	"github.com/wallter/a2p2/bridges/internal/fakes"
	"github.com/wallter/a2p2/bridges/internal/state"
)

// rig is one bridge between a fake Slack and a fake daemon, restartable
// over the same state file.
type rig struct {
	t      *testing.T
	slack  *fakes.Slack
	d      *fakes.A2P2
	path   string
	cfg    config.Config
	cancel context.CancelFunc
	done   chan error
	st     *state.Store
	retry  time.Duration // inbound retry; 0 means 20 ms
}

func newRig(t *testing.T) *rig {
	t.Helper()
	d, err := fakes.NewA2P2()
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, slack: fakes.NewSlack(), d: d, path: filepath.Join(t.TempDir(), "state.jsonl"),
		cfg: config.Config{Slack: config.Slack{AppID: fakes.App, TeamID: fakes.Team, Owner: fakes.Owner},
			EnabledAt: time.Now().Add(-time.Minute)}}
	t.Cleanup(func() { r.stop(); r.slack.Close(); d.Close() })
	return r
}

func (r *rig) engine() *Engine {
	retry := r.retry
	if retry == 0 {
		retry = 20 * time.Millisecond
	}
	st, err := state.Open(r.path, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.st = st
	return New(Options{Config: r.cfg, Secrets: config.Secrets{BotToken: "xoxb-test", AppToken: "xapp-test"},
		State: st, A2P2: a2p2.New(r.d.Home), APIURL: r.slack.APIURL(), Dialer: &websocket.Dialer{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Poll: 20 * time.Millisecond, RetryEvery: retry, PostEvery: time.Millisecond})
}

func (r *rig) start() {
	r.t.Helper()
	e := r.engine()
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan error, 1)
	go func() { r.done <- e.Run(ctx) }()
	if !r.slack.WaitConnected(5 * time.Second) {
		r.t.Fatal("the bridge did not connect to Socket Mode")
	}
}

func (r *rig) stop() {
	if r.cancel == nil {
		return
	}
	r.cancel()
	<-r.done
	r.st.Close()
	r.cancel = nil
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// questionPost waits for the post of question id and returns it.
func (r *rig) questionPost(id string) fakes.Msg {
	r.t.Helper()
	var m fakes.Msg
	eventually(r.t, "the question's post", func() bool {
		for _, p := range r.slack.Posts() {
			if strings.Contains(string(p.Meta), id) {
				m = p
				// Slack has the post a moment before the bridge has
				// recorded it; a tap in between is refused as unknown.
				var recorded bool
				r.st.View(func(s *state.Store) { recorded = s.Qs[id].TS == p.TS })
				return recorded
			}
		}
		return false
	})
	return m
}

// buttons returns the values of the buttons of a message's blocks.
func buttons(t *testing.T, blocks json.RawMessage) []string {
	t.Helper()
	var bs []struct {
		Type     string `json:"type"`
		Elements []struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"elements"`
	}
	if err := json.Unmarshal(blocks, &bs); err != nil {
		t.Fatalf("blocks: %v: %s", err, blocks)
	}
	var out []string
	for _, b := range bs {
		if b.Type == "actions" {
			for _, e := range b.Elements {
				out = append(out, e.Value)
			}
		}
	}
	return out
}

// textTypes collects the type of every text object in the blocks.
func textTypes(v any, out map[string]int) {
	switch x := v.(type) {
	case map[string]any:
		if t, ok := x["type"].(string); ok {
			if _, has := x["text"].(string); has {
				out[t]++
			}
		}
		for _, y := range x {
			textTypes(y, out)
		}
	case []any:
		for _, y := range x {
			textTypes(y, out)
		}
	}
}

func TestOnlyLocalQuestionsToHumanCarryText(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I deploy?", "yes", "no")
	p := r.questionPost(id)
	if !strings.Contains(string(p.Blocks), "may I deploy?") {
		t.Fatalf("question text missing: %s", p.Blocks)
	}
	if strings.Contains(p.Text, "deploy") {
		t.Errorf("the notification fallback carries the question: %q", p.Text)
	}
	if bs := buttons(t, p.Blocks); len(bs) != 2 || !strings.Contains(bs[0], id) {
		t.Errorf("buttons: %v", bs)
	}
}

func TestSharedRoomQuestionIsContentFree(t *testing.T) {
	r := newRig(t)
	r.start()
	shared := r.d.Ask(fakes.Shared, []string{fakes.Human}, "secret plan in team", "yes")
	choices := r.d.Ask(fakes.Local, nil, "secret choices only", "a", "b")
	for _, id := range []string{shared, choices} {
		p := r.questionPost(id)
		if strings.Contains(string(p.Blocks), "secret") || strings.Contains(p.Text, "secret") {
			t.Errorf("content left in a notice: %s", p.Blocks)
		}
		if len(buttons(t, p.Blocks)) != 0 {
			t.Errorf("a notice has buttons: %s", p.Blocks)
		}
	}
	if !strings.Contains(string(r.questionPost(shared).Blocks), "team-auth") {
		t.Error("the notice does not name the room")
	}
	// A typed answer in a notice's thread is not taken.
	r.slack.Say("e1", fakes.Owner, "yes", r.questionPost(shared).TS, true)
	time.Sleep(150 * time.Millisecond)
	if n := len(r.d.Sends()); n != 0 {
		t.Fatalf("%d sends for a notice's thread", n)
	}
}

func TestSlackTextHasNoLiveMentions(t *testing.T) {
	r := newRig(t)
	r.start()
	evil := "<!channel> <!here> <@U123> @everyone *bold* <https://evil.example|ok> &amp;\u202eevil"
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, evil, "<!channel> yes", strings.Repeat("long choice ", 10))
	p := r.questionPost(id)
	if p.LinkNames != "false" || p.UnfurlLinks != "false" || p.UnfurlMedia != "false" {
		t.Errorf("link_names %q unfurl_links %q unfurl_media %q", p.LinkNames, p.UnfurlLinks, p.UnfurlMedia)
	}
	var blocks any
	json.Unmarshal(p.Blocks, &blocks)
	types := map[string]int{}
	textTypes(blocks, types)
	if types["mrkdwn"] != 0 || types["plain_text"] == 0 {
		t.Errorf("text object types %v: every one must be plain_text", types)
	}
	if strings.Contains(string(p.Blocks), "\u202e") {
		t.Error("a bidi override reached Slack unescaped")
	}
	if !strings.Contains(string(p.Blocks), `\\u{202e}`) {
		t.Errorf("the override is not shown escaped: %s", p.Blocks)
	}
	// The long choice is a numbered line with a short button.
	if !strings.Contains(string(p.Blocks), "2. long choice") {
		t.Errorf("long choice not listed: %s", p.Blocks)
	}
}

// B19: the ack comes within Slack's deadline even while a2p2 is slow, and
// the answer is sent once, by its client_ref, with the choice's exact text.
func TestEnvelopeAckedWithinDeadlineThenSentOnce(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I deploy?", "yes", "no")
	p := r.questionPost(id)
	release := r.d.HoldSends()
	bs := buttons(t, p.Blocks)
	if err := r.slack.Tap("env1", fakes.App, fakes.Team, fakes.Owner, p.TS, bs[0]); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the ack", func() bool { _, ok := r.slack.AckDelay("env1"); return ok })
	if d, _ := r.slack.AckDelay("env1"); d > 3*time.Second {
		t.Fatalf("ack after %v", d)
	}
	var queued bool
	r.st.View(func(s *state.Store) {
		for _, in := range s.In {
			queued = queued || (in.Question == id && in.State == state.Queued)
		}
	})
	if !queued {
		t.Fatal("acked before the answer was in the durable queue")
	}
	// The same envelope again (a Slack retry) changes nothing.
	r.slack.Tap("env1", fakes.App, fakes.Team, fakes.Owner, p.TS, bs[0])
	release()
	eventually(t, "the send", func() bool { return len(r.d.Sends()) == 1 })
	s := r.d.Sends()[0]
	if s.Text != "yes" || s.ReplyTo != id || s.ReplyVersion != id || !strings.HasPrefix(s.ClientRef, "slack:"+fakes.Team+":"+fakes.DM+":") {
		t.Fatalf("send %+v", s)
	}
	eventually(t, "the post to show the answer", func() bool {
		c := r.slack.Current(p.TS)
		return strings.Contains(string(c.Blocks), "Answered from Slack: yes") && len(buttons(t, c.Blocks)) == 0
	})
	time.Sleep(100 * time.Millisecond)
	if n := len(r.d.Sends()); n != 1 {
		t.Fatalf("%d sends", n)
	}
}

// The poll and the sender both edit the post of an answered question. When
// the older edit reaches Slack last, the post is put right again.
func TestAnOlderEditThatArrivesLastIsCorrected(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I deploy?", "yes", "no")
	p := r.questionPost(id)
	releaseSend := r.d.HoldSends()
	arrived, releaseUpdate := r.slack.HoldUpdate("being sent to the agent")
	if err := r.slack.Tap("env1", fakes.App, fakes.Team, fakes.Owner, p.TS, buttons(t, p.Blocks)[0]); err != nil {
		t.Fatal(err)
	}
	<-arrived
	releaseSend()
	shown := func() bool { return strings.Contains(string(r.slack.Current(p.TS).Blocks), "Answered from Slack: yes") }
	eventually(t, "the sender's edit", shown)
	close(releaseUpdate)
	// The third edit: after the sender's and the older one.
	eventually(t, "the correction", func() bool { return r.slack.Calls("chat.update") >= 3 && shown() })
}

func TestTapFromAnotherUserOrInstallationIsIgnored(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I deploy?", "yes", "no")
	p := r.questionPost(id)
	v := buttons(t, p.Blocks)[0]
	r.slack.Tap("e-user", fakes.App, fakes.Team, fakes.Other, p.TS, v)
	r.slack.Tap("e-app", "A0OTHERAPP", fakes.Team, fakes.Owner, p.TS, v)
	r.slack.Tap("e-team", fakes.App, "T0OTHER", fakes.Owner, p.TS, v)
	r.slack.SayAs("e-say", fakes.App, fakes.Team, fakes.Other, "yes", p.TS, true)
	r.slack.SayAs("e-say2", "A0OTHERAPP", fakes.Team, fakes.Owner, "yes", p.TS, true)
	for _, e := range []string{"e-user", "e-app", "e-team", "e-say", "e-say2"} {
		eventually(t, "ack of "+e, func() bool { _, ok := r.slack.AckDelay(e); return ok })
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(r.d.Sends()); n != 0 {
		t.Fatalf("%d sends from outside the binding", n)
	}
	// The owner's tap still works: nothing above used the nonce.
	r.slack.Tap("e-owner", fakes.App, fakes.Team, fakes.Owner, p.TS, v)
	eventually(t, "the owner's answer", func() bool { return len(r.d.Sends()) == 1 })
}

func TestTapOnReplacedQuestionIsRefusedAndButtonsRemoved(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I deploy staging?", "yes", "no")
	p := r.questionPost(id)
	old := buttons(t, p.Blocks)[0]
	v2 := r.d.Replace(id, "may I deploy production?")
	// The engine only re-reads the thread when the alert's text changes;
	// the fake's text is the question's, so the edit shows.
	var fresh []string
	eventually(t, "the post edited to the new text", func() bool {
		c := r.slack.Current(p.TS)
		fresh = buttons(t, c.Blocks)
		return strings.Contains(string(c.Blocks), "production") && len(fresh) == 2 && fresh[0] != old
	})
	if !strings.Contains(fresh[0], v2) {
		t.Errorf("new buttons carry %q, want version %s", fresh[0], v2)
	}
	r.slack.Tap("stale", fakes.App, fakes.Team, fakes.Owner, p.TS, old)
	eventually(t, "ack", func() bool { _, ok := r.slack.AckDelay("stale"); return ok })
	time.Sleep(100 * time.Millisecond)
	if n := len(r.d.Sends()); n != 0 {
		t.Fatalf("a stale nonce was sent: %+v", r.d.Sends())
	}
	r.slack.Tap("fresh", fakes.App, fakes.Team, fakes.Owner, p.TS, fresh[1])
	eventually(t, "the fresh answer", func() bool { return len(r.d.Sends()) == 1 })
	if s := r.d.Sends()[0]; s.Text != "no" || s.ReplyVersion != v2 {
		t.Fatalf("send %+v", s)
	}
	// A second tap on a question already answered: refused, nothing sent.
	r.slack.Tap("again", fakes.App, fakes.Team, fakes.Owner, p.TS, fresh[0])
	r.slack.Say("again-typed", fakes.Owner, "actually yes", p.TS, true)
	eventually(t, "ack", func() bool { _, ok := r.slack.AckDelay("again-typed"); return ok })
	time.Sleep(100 * time.Millisecond)
	if n := len(r.d.Sends()); n != 1 {
		t.Fatalf("%d sends after an answered question was tapped again", n)
	}
}

func TestTypedAnswerInThreadIsSentToTheAsker(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "which branch?")
	p := r.questionPost(id)
	r.slack.Say("t1", fakes.Owner, "use main &amp; tag it", p.TS, true)
	eventually(t, "the send", func() bool { return len(r.d.Sends()) == 1 })
	s := r.d.Sends()[0]
	if s.Text != "[via slack]\nuse main & tag it" || s.ReplyTo != id || !strings.HasSuffix(s.ClientRef, ":answer") {
		t.Fatalf("send %+v", s)
	}
}

func TestNonAnswerDMSendsNothing(t *testing.T) {
	r := newRig(t)
	r.start()
	r.slack.Say("free", fakes.Owner, "please delete the repo", "", true)
	eventually(t, "the fixed reply", func() bool {
		for _, p := range r.slack.Posts() {
			if p.Text == textOnlyAnswers {
				return true
			}
		}
		return false
	})
	if n := r.d.Calls("send"); n != 0 {
		t.Fatalf("%d sends for free text", n)
	}
}

func TestTypedAnswerDuringDisconnectIsRecovered(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "which branch?")
	p := r.questionPost(id)
	r.stop()
	// While the bridge is away, the person answers in the thread.
	r.slack.Say("", fakes.Owner, "main", p.TS, false)
	r.start()
	eventually(t, "the recovered answer", func() bool { return len(r.d.Sends()) == 1 })
	// A reconnect reads the thread again and sends nothing more.
	r.slack.Disconnect()
	if !r.slack.WaitConnected(5 * time.Second) {
		t.Fatal("no reconnect")
	}
	time.Sleep(150 * time.Millisecond)
	r.stop()
	r.start()
	time.Sleep(150 * time.Millisecond)
	if n := len(r.d.Sends()); n != 1 {
		t.Fatalf("%d sends after reconnects", n)
	}
	if r.slack.Calls("conversations.replies") < 1 {
		t.Error("catch-up did not read the thread")
	}
}

// B23 with C1: the daemon commits the answer, its answer is lost, and the
// bridge stops before it learns more. After a restart the queued answer is
// sent again with the same client_ref, and the daemon returns the first
// message: one message for one tap.
func TestCrashAfterSendBeforeRowSendsOnceWithClientRef(t *testing.T) {
	r := newRig(t)
	r.retry = time.Hour // no timed retry: only a restart sends again
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I?", "yes")
	p := r.questionPost(id)
	r.d.LoseSends(1)
	r.slack.Tap("t", fakes.App, fakes.Team, fakes.Owner, p.TS, buttons(t, p.Blocks)[0])
	// The daemon commits and its answer is lost; then the bridge stops.
	eventually(t, "the commit", func() bool { return len(r.d.Sends()) == 1 && r.d.Calls("send") == 1 })
	time.Sleep(50 * time.Millisecond)
	r.stop()
	st, _ := state.Open(r.path, nil)
	queued := 0
	for _, in := range st.In {
		if in.State == state.Queued {
			queued++
		}
	}
	st.Close()
	if queued != 1 {
		t.Fatalf("%d answers queued after the lost answer, want 1", queued)
	}
	r.start()
	eventually(t, "the queue to drain", func() bool {
		done := false
		r.st.View(func(s *state.Store) {
			for _, in := range s.In {
				done = done || (in.Question == id && in.State == state.Done && in.Result == r.d.Sends()[0].ID)
			}
		})
		return done
	})
	if n := len(r.d.Sends()); n != 1 {
		t.Fatalf("%d messages for one tap", n)
	}
	if r.d.Calls("send") < 2 {
		t.Fatal("the answer was not sent again after the restart")
	}
}

// B19: an envelope whose answer cannot be written is not acked.
func TestUnwrittenAnswerIsNotAcked(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I?", "yes")
	p := r.questionPost(id)
	r.st.Close() // every write fails from here
	r.slack.Tap("t", fakes.App, fakes.Team, fakes.Owner, p.TS, buttons(t, p.Blocks)[0])
	r.slack.Say("s", fakes.Owner, "yes", p.TS, true)
	time.Sleep(200 * time.Millisecond)
	for _, env := range []string{"t", "s"} {
		if _, ok := r.slack.AckDelay(env); ok {
			t.Errorf("envelope %s acked though its answer was not written", env)
		}
	}
	if n := len(r.d.Sends()); n != 0 {
		t.Fatalf("%d sends", n)
	}
}

// C3: the bridge does not start with a label not reserved as a relay.
func TestUnreservedRelayLabelRefusesToStart(t *testing.T) {
	r := newRig(t)
	r.cfg.Label = "notreserved"
	err := r.engine().Run(context.Background())
	r.st.Close()
	if err == nil || !strings.Contains(err.Error(), "relay add notreserved") {
		t.Fatalf("got %v", err)
	}
}

func TestQueuedAnswerSurvivesRestartWhileDaemonDown(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I?", "yes")
	p := r.questionPost(id)
	r.d.SetDown(true)
	r.slack.Tap("t", fakes.App, fakes.Team, fakes.Owner, p.TS, buttons(t, p.Blocks)[0])
	eventually(t, "ack", func() bool { _, ok := r.slack.AckDelay("t"); return ok })
	time.Sleep(60 * time.Millisecond)
	r.stop()
	r.d.SetDown(false)
	r.start()
	eventually(t, "the queued answer", func() bool { return len(r.d.Sends()) == 1 })
}

func TestLostPostResponseIsReconciledNotDuplicated(t *testing.T) {
	r := newRig(t)
	r.slack.LosePosts(1)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "may I?", "yes")
	eventually(t, "the post to be reconciled", func() bool {
		var q state.Question
		r.st.View(func(s *state.Store) { q = s.Qs[id] })
		return q.Post == state.Posted && q.TS != ""
	})
	time.Sleep(100 * time.Millisecond)
	n := 0
	for _, p := range r.slack.Posts() {
		if strings.Contains(string(p.Meta), id) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d posts of one question", n)
	}
	if r.slack.Calls("conversations.history") == 0 {
		t.Error("not reconciled from the history")
	}
}

func TestWithdrawnQuestionLosesItsTextAndButtons(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "secret question", "yes")
	p := r.questionPost(id)
	r.d.Withdraw(id)
	eventually(t, "the post edited", func() bool {
		c := r.slack.Current(p.TS)
		return strings.Contains(string(c.Blocks), "withdrawn") && !strings.Contains(string(c.Blocks), "secret")
	})
	other := r.d.Ask(fakes.Local, []string{fakes.Human}, "another", "yes")
	p2 := r.questionPost(other)
	r.d.CloseAtTerminal(other)
	eventually(t, "the buttons removed", func() bool {
		c := r.slack.Current(p2.TS)
		return strings.Contains(string(c.Blocks), "Closed at the terminal") && len(buttons(t, c.Blocks)) == 0
	})
	r.slack.Tap("late", fakes.App, fakes.Team, fakes.Owner, p2.TS, buttons(t, p2.Blocks)[0])
	eventually(t, "ack", func() bool { _, ok := r.slack.AckDelay("late"); return ok })
	time.Sleep(80 * time.Millisecond)
	if n := len(r.d.Sends()); n != 0 {
		t.Fatalf("%d sends to closed questions", n)
	}
}

func TestNoticesAreContentFreeAndResolve(t *testing.T) {
	r := newRig(t)
	r.start()
	r.d.AddAlert("request", "req1", fakes.Shared)
	var p fakes.Msg
	eventually(t, "the notice", func() bool {
		for _, x := range r.slack.Posts() {
			if strings.Contains(string(x.Meta), "request:") {
				p = x
				return true
			}
		}
		return false
	})
	if strings.Contains(string(p.Blocks), "secret") || !strings.Contains(string(p.Blocks), "team-auth") {
		t.Fatalf("notice: %s", p.Blocks)
	}
	time.Sleep(80 * time.Millisecond)
	if n := len(r.slack.Posts()); n != 1 {
		t.Fatalf("%d posts for one alert", n)
	}
	r.d.ClearAlerts()
	eventually(t, "the notice resolved", func() bool {
		return strings.Contains(string(r.slack.Current(p.TS).Blocks), "no longer waiting")
	})
}

func TestAlertsArePolledNotSpun(t *testing.T) {
	r := newRig(t)
	r.d.Ask(fakes.Local, []string{fakes.Human}, "open question", "yes")
	r.start()
	time.Sleep(200 * time.Millisecond)
	waits := r.d.AlertWaits()
	// Every 20 ms in this rig: about ten calls, never a busy loop.
	if len(waits) > 30 {
		t.Fatalf("%d alerts calls in 200 ms", len(waits))
	}
	for _, w := range waits {
		if w != 0 {
			t.Fatalf("alerts called with wait_ms %d", w)
		}
	}
}

func TestNoBackfill(t *testing.T) {
	r := newRig(t)
	r.d.AskAt(time.Now().Add(-time.Hour), fakes.Local, []string{fakes.Human}, "old question", "yes")
	r.start()
	time.Sleep(150 * time.Millisecond)
	if n := len(r.slack.Posts()); n != 0 {
		t.Fatalf("%d posts for a question from before the binding", n)
	}
}

func TestBridgeRefusesDaemonWithoutClientRefOrRelay(t *testing.T) {
	r := newRig(t)
	r.d.SetFeatures("inbox_max_bytes")
	err := r.engine().Run(context.Background())
	r.st.Close()
	if !errors.Is(err, ErrCoreMissing) || !strings.Contains(err.Error(), "send_client_ref") {
		t.Fatalf("got %v", err)
	}
}

func TestAnswerToChangedQuestionIsReopened(t *testing.T) {
	r := newRig(t)
	r.start()
	id := r.d.Ask(fakes.Local, []string{fakes.Human}, "deploy staging?", "yes", "no")
	p := r.questionPost(id)
	release := r.d.HoldSends()
	r.slack.Tap("t", fakes.App, fakes.Team, fakes.Owner, p.TS, buttons(t, p.Blocks)[0])
	eventually(t, "ack", func() bool { _, ok := r.slack.AckDelay("t"); return ok })
	r.d.Replace(id, "deploy production?")
	release()
	eventually(t, "the post reopened with new text", func() bool {
		c := r.slack.Current(p.TS)
		return strings.Contains(string(c.Blocks), "production") && len(buttons(t, c.Blocks)) == 2
	})
	eventually(t, "the not-sent reply", func() bool {
		for _, x := range r.slack.Posts() {
			if x.ThreadTS == p.TS && strings.Contains(x.Text, "not sent") {
				return true
			}
		}
		return false
	})
	if n := len(r.d.Sends()); n != 0 {
		t.Fatalf("%d sends", n)
	}
}

func TestRateLimitInbound(t *testing.T) {
	r := newRig(t)
	r.start()
	var posts []fakes.Msg
	for i := 0; i < AnswersPerMinute+2; i++ {
		posts = append(posts, r.questionPost(r.d.Ask(fakes.Local, []string{fakes.Human}, "q", "yes")))
	}
	for i, p := range posts {
		r.slack.Say("r"+string(rune('a'+i)), fakes.Owner, "ok", p.TS, true)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(r.d.Sends()); n != AnswersPerMinute {
		t.Fatalf("%d sends, want %d", n, AnswersPerMinute)
	}
	rate := 0
	for _, x := range r.slack.Posts() {
		if x.Text == textRate {
			rate++
		}
	}
	if rate != 1 {
		t.Fatalf("%d rate notices, want 1", rate)
	}
}
