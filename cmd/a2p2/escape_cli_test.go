package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

var rawHiding = []string{"\x1b", "\r", "\u202e", "\U000E0061"}

func holdsRaw(t *testing.T, what, s string) {
	t.Helper()
	for _, c := range rawHiding {
		if strings.Contains(s, c) {
			t.Errorf("%s holds a raw %q: %q", what, c, s)
		}
	}
}

func TestPrintEntryEscapesWhatAnotherMachineWrote(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	printEntry(&out, localapi.Entry{ID: "m1", Kind: "message", Created: "2026-11-25T12:00:00Z",
		From: "bot\x1b[2J@1a2b3c4d", To: []string{"you\u202e@1a2b3c4d"},
		Text:    "ok\x1b[1A\x1b[2Kforged\U000E0061\r\nline two ❤\ufe0f تیم\u200cما",
		Choices: []string{"Yes\u202e", "✔\ufe0f Done", "Yes\u00a0"}}, "", false)
	got := out.String()
	holdsRaw(t, "entry", got)
	for _, want := range []string{`bot\u{1b}[2J@1a2b3c4d → you\u{202e}@1a2b3c4d`, `ok\u{1b}[1A\u{1b}[2Kforged\u{e0061}` + "\n    line two ❤\ufe0f تیم\u200cما\n",
		`choices: Yes\u{202e} | ✔` + "\ufe0f Done | Yes" + `\u{a0}`} {
		if !strings.Contains(got, want) {
			t.Errorf("entry lacks %q: %q", want, got)
		}
	}
}

func TestAWaitingThingIsOneShortLineAndJSONHoldsAllOfIt(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 100)
	a := localapi.Alert{Kind: node.AlertQuestion, ID: strings.Repeat("ab", 32), Room: "r_1", Text: "bot@1a2b3c4d asks: " + long + "\nReally"}
	short := alertCheck(a, "team", false)
	if want := "warning: team abababababab bot@1a2b3c4d asks: " + long[:2*80] + "..."; short.Info != want ||
		short.Fix != "answer with a2p2 reply abababababab TEXT, or put it away with a2p2 ack abababababab" {
		t.Fatalf("short %+v", short)
	}
	if full := alertCheck(a, "r_1", true); full.Info != "warning: "+a.ID+" in room r_1: "+a.Text {
		t.Fatalf("full %+v", full)
	}
	name := display.Isolate(strings.Repeat("x", 90))
	q := localapi.Alert{Kind: node.AlertRequest, ID: "q_" + strings.Repeat("cd", 16), Room: "r_1", Text: "add machine " + name + " (r_1)\nmore"}
	got := alertCheck(q, "team", false)
	if !strings.HasSuffix(got.Info, "...\u2069") || !strings.HasPrefix(got.Info, "warning: team q_cdcdcdcdcdcd add machine ") ||
		got.Fix != "review with a2p2 confirm q_cdcdcdcdcdcd" {
		t.Fatalf("request %+v", got)
	}
}

func TestApprovalTextShowsARightToLeftLabelOnItsOwnLine(t *testing.T) {
	t.Parallel()
	label := "שלום (prod)"
	q := localapi.Request{ID: "q_1", Text: "add machine 0123 (" + display.Isolate("bob") + ") to room " + display.Isolate(label) + " (r_1) as a member"}
	var out bytes.Buffer
	printTerms(&out, q)
	got := out.String()
	if !strings.Contains(got, "If approved: add machine 0123 (bob) to room [1] (r_1) as a member\n    [1] "+label+"\n") {
		t.Fatalf("terms %q", got)
	}
	if strings.ContainsAny(got, "\u2068\u2069") {
		t.Errorf("isolates printed raw: %q", got)
	}
	out.Reset()
	printTerms(&out, localapi.Request{ID: "q_1", Text: "remove machine 0123 from room " + display.Isolate("ops") + " (r_1)"})
	if got := out.String(); !strings.Contains(got, "If approved: remove machine 0123 from room ops (r_1)\n") || strings.Contains(got, "[1]") {
		t.Fatalf("an ordinary label: %q", got)
	}
}

func TestTheJoinPreviewShowsARightToLeftLabelOnItsOwnLine(t *testing.T) {
	t.Parallel()
	pv := localapi.PreviewResp{Room: localapi.JoinRoom{ID: "r_1", Label: "فريق"}, Role: "member",
		Admin: "0123456789abcdef", Expires: "2026-11-25T12:00:00Z"}
	got := previewText(pv)
	if !strings.HasPrefix(got, `Invite to room "[1]" (r_1), as member`) || !strings.HasSuffix(got, "\n  [1] فريق") {
		t.Fatalf("preview %q", got)
	}
}

func TestRoomListAndStatusEscapeARoomLabelFromAnotherMachine(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	hostile := "ops\x1b[2K\u202e\U000E0061"
	if _, err := d.rooms.CreateRoom(context.Background(), hostile); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"room", "list"}, {"status", "--all"}} {
		out, _, err := d.run(t, false, "", args[0], args[1:]...)
		if err != nil {
			t.Fatal(err)
		}
		holdsRaw(t, args[0], out)
		if !strings.Contains(out, display.EscapeDisplay(hostile)) || !strings.Contains(out, "team") {
			t.Errorf("%s: %q", args[0], out)
		}
	}
}

func TestStatusShowsTheIdsOfRoomsWhoseLabelsPrintAlike(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	ids := map[string]string{}
	for _, l := range []string{"\u0e17\u0e35\u0e21", "\u0e17\u0e35\u200b\u0e21",
		"\u05e9\u05dc\u05d5\u05dd", "\u05e9\u05dc\u200f\u05d5\u05dd", "On  call", "on call", "on\u00a0call", "on\u3000call",
		"\u3000on\u2003call\u3000", "solo"} {
		id, err := d.rooms.CreateRoom(context.Background(), l)
		if err != nil {
			t.Fatal(err)
		}
		if display.EscapeDisplay(l) != l {
			t.Fatalf("%q is escaped as %q: the test needs a label the rules keep", l, display.EscapeDisplay(l))
		}
		ids[l] = id
	}
	out, _, err := d.run(t, false, "", "status", "--all")
	if err != nil {
		t.Fatal(err)
	}
	for l, id := range ids {
		if got := strings.Contains(out, l+" ("+id+")"); got != (l != "solo") {
			t.Errorf("%q listed with its id: %v, want %v\n%s", l, got, l != "solo", out)
		}
	}
}

func TestRoomListJSONKeepsTheLabelAsStored(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	hostile := "ops\u202e🚀"
	if _, err := d.rooms.CreateRoom(context.Background(), hostile); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "room", "--json", "list")
	if err != nil {
		t.Fatal(err)
	}
	var res localapi.RoomsResp
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("not JSON: %q", out)
	}
	found := false
	for _, r := range res.Rooms {
		found = found || r.Label == hostile
	}
	if !found {
		t.Fatalf("label not kept as stored: %q", out)
	}
}

type confirmBodies struct {
	mu     sync.Mutex
	bodies []localapi.ConfirmReq
	stale  bool
}

func (cb *confirmBodies) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/confirm") {
			b, _ := io.ReadAll(r.Body)
			var q localapi.ConfirmReq
			_ = json.Unmarshal(b, &q)
			cb.mu.Lock()
			cb.bodies = append(cb.bodies, q)
			if cb.stale {
				q.Text += " (changed)"
				b, _ = json.Marshal(q)
			}
			cb.mu.Unlock()
			r.Body = io.NopCloser(bytes.NewReader(b))
			r.ContentLength = int64(len(b))
		}
		h.ServeHTTP(w, r)
	})
}

func TestConfirmSendsTheTextItShowedAndDecidesNothingWhenItChanged(t *testing.T) {
	t.Parallel()
	cb := &confirmBodies{stale: true}
	d := newDaemonForCLIWith(t, cb.wrap)
	if _, err := d.s.AskBeforeFiles(context.Background(), "team", true); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	alice, err := d.s.Register(ctx, "test", "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	aliceID := alice.Label + "@" + d.s.HumanID()[len("human@"):]
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	req, err := d.s.Send(ctx, node.SendInput{Agent: aliceID, Room: "team", Text: "the log", Files: []string{p}})
	if err != nil {
		t.Fatal(err)
	}
	qs, err := d.s.Waiting(ctx)
	if err != nil || len(qs) != 1 {
		t.Fatalf("waiting %+v %v", qs, err)
	}
	shown := qs[0].Text

	_, _, err = d.run(t, true, "yes\n", "confirm", "--decline", req.Request)
	if err == nil || !strings.Contains(err.Error(), "changed since it was shown; nothing was decided") {
		t.Fatalf("a decision on a changed request: %v", err)
	}
	if qs, _ := d.s.Waiting(ctx); len(qs) != 1 {
		t.Fatalf("decided anyway: %+v", qs)
	}

	cb.mu.Lock()
	cb.stale = false
	cb.mu.Unlock()
	if _, _, err := d.run(t, true, "yes\n", "confirm", "--decline", req.Request); err != nil {
		t.Fatal(err)
	}
	if qs, _ := d.s.Waiting(ctx); len(qs) != 0 {
		t.Fatalf("not decided: %+v", qs)
	}
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if len(cb.bodies) != 2 || cb.bodies[0].Text != shown || cb.bodies[1].Text != shown {
		t.Fatalf("confirm sent %+v, want the text shown %q", cb.bodies, shown)
	}
}

func TestNetCheckEscapesRoomLabelsAndMachineNames(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	printNetCheck(&out, node.NetCheck{State: node.NetworkOutbound, Members: []node.MemberCheck{{Room: "r_1",
		RoomLabel: "ops\x1b[2K", Node: "0123456789abcdef", Name: "box\x1b]0;x\x07"}},
		Advice: "No member was reached, none in ops\x1b[2K."})
	got := out.String()
	holdsRaw(t, "net check", got)
	for _, want := range []string{`ops\u{1b}[2K / box\u{1b}]0;x\u{7} (01234567)`, `none in ops\u{1b}[2K.`} {
		if !strings.Contains(got, want) {
			t.Errorf("net check lacks %q: %q", want, got)
		}
	}
}

func stdoutOf(t *testing.T, f func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	f()
	w.Close()
	os.Stdout = old
	return <-done
}

func noForgedLine(t *testing.T, what, out string) {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "forged") {
			t.Errorf("%s: a remote string started the line %q:\n%s", what, l, out)
		}
	}
}

func TestNetCheckEscapesMemberAddressesDetailsAndEveryRemoteString(t *testing.T) {
	hostile := "203.0.113.9:1\x1b[2K\u202e\nforged line"
	nc := node.NetCheck{State: node.NetworkOn, Fault: "listen\x1b[1A", Advertised: []string{"198.51.100.1:7423\x1b[2K"},
		Members: []node.MemberCheck{{Room: "r_1", RoomLabel: "ops", Node: "0123456789abcdef", Name: "box",
			Addrs: []wire.AddrCheck{{Addr: hostile, Result: wire.ProbeUnreachable, MS: 3, Detail: "dial tcp " + hostile},
				{Addr: "203.0.113.10:7423", Result: wire.ProbeRefused, MS: 4, Detail: "connect: connection refused"},
				{Addr: "x:1", Result: "odd\x1b[2K", MS: 1}}}},
		Reach: node.Reach{State: node.ReachUnknown, Reached: []string{"a\x1b:1"}, NotTried: []string{"b\u202e:1"},
			Saw: []string{"192.0.2.1\x1b[2J\nforged saw"}, NotChecked: []string{"not checked\x1b"},
			Why: "no member answered the dial-back: " + hostile},
		NotAdvertised: []string{"c\x1b:1"}, Forward: "\"advertise\": [\"d\x1b:1\"]",
		Advice: "No member could be reached, none in ops\nforged advice."}
	var rendered bytes.Buffer
	printNetCheck(&rendered, nc)
	got := rendered.String()
	holdsRaw(t, "net check", got)
	noForgedLine(t, "net check", got)
	esc := display.EscapeDisplay(hostile)
	for _, want := range []string{"  " + esc + " unreachable in 3 ms: dial tcp " + esc,
		"203.0.113.10:7423            refused in 4 ms: connect: connection refused", `odd\u{1b}[2K`,
		`192.0.2.1\u{1b}[2J\u{a}forged saw`,
		`none in ops\u{a}forged advice.`, "(no member answered the dial-back: " + esc + ")"} {
		if !strings.Contains(got, want) {
			t.Errorf("net check lacks %q:\n%s", want, got)
		}
	}

	arg := "bad\x1b[2K\u202e.invalid:1"
	out, err := cli(t, "net", "check", arg)
	if err == nil || !strings.Contains(err.Error(), "did not answer as an a2p2 machine") {
		t.Fatal(err)
	}
	holdsRaw(t, "net check HOST:PORT", out)
	if !strings.Contains(out, display.EscapeDisplay(arg)) {
		t.Errorf("the address is not shown escaped: %q", out)
	}
	out, err = cli(t, "net", "check", "--json", arg)
	if err == nil || !strings.Contains(err.Error(), "did not answer as an a2p2 machine") {
		t.Fatal(err)
	}
	var res addrCheckOut
	if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Addrs) != 1 || res.Addrs[0].Addr != arg {
		t.Fatalf("--json: %q %v", out, err)
	}
}

func TestOtherPrintSitesEscapeWhatAnotherMachineWrote(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	printSendTerms(&out, localapi.Request{Agent: "alice@01234567", RoomLabel: "ops", Room: "r_1",
		ReplyTo: "m1\x1b[2K", ReplyAuthor: "bob\x1b[2J\u202e@89abcdef", Body: "hi", Terms: "t"})
	holdsRaw(t, "send terms", out.String())
	if !strings.Contains(out.String(), `to        bob\u{1b}[2J\u{202e}@89abcdef, the author of message m1\u{1b}[2K`) {
		t.Errorf("send terms %q", out.String())
	}
	out.Reset()
	printFetch(&out, io.Discard, localapi.FetchResp{State: node.FetchUnavailable, Reason: "member said \x1b[2K\nforged",
		Holders: []localapi.Holder{{Node: "\x1b[2J0123456789", Answer: "no\u202e", At: "never\x1b"}}})
	holdsRaw(t, "fetch", out.String())
	noForgedLine(t, "fetch", out.String())
	if short("0123456789abcdef") != "01234567" || clock("2026-11-25T12:00:00Z") == "" {
		t.Error("an honest key or time stamp is changed")
	}
	if got := errorText(errors.New("refused: \x1b[2K\nforged")); got != `refused: \u{1b}[2K\u{a}forged` {
		t.Errorf("error %q", got)
	}
}
