package mcpshim

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

// A page is confirmed only when the model passes its seen token back
// (D76). These tests pass "seen" themselves, so call adds none.

// heldPage is an inbox result with its seen token and note.
type heldPage struct {
	Messages []struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	} `json:"messages"`
	MarkedSeen *bool  `json:"marked_seen"`
	Confirmed  int    `json:"confirmed"`
	More       int    `json:"more"`
	Note       string `json:"note"`
	Seen       string `json:"seen"`
}

func readHeld(t *testing.T, cs *mcp.ClientSession, seen string) (heldPage, string) {
	t.Helper()
	s := ok(t, cs, "inbox", map[string]any{"seen": seen})
	var p heldPage
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return p, s
}

func ids(p heldPage) []string {
	var out []string
	for _, m := range p.Messages {
		out = append(out, m.ID)
	}
	return out
}

// [R7, D76] A page whose seen never comes back (the harness cut the
// result, set it aside, or dropped it, or the call was cancelled after
// the page was read) stays unread: the next read shows it again, saying
// so, and peek still counts it.
func TestAnInboxPageTheModelNeverReceivedIsShownAgain(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	sent := []string{bob.send(localapi.SendReq{Text: "one"}), bob.send(localapi.SendReq{Text: "two"})}

	first, _ := readHeld(t, a, "")
	if !slices.Equal(ids(first), sent) || first.MarkedSeen != nil || first.Confirmed != 0 || first.Seen == "" || first.Note != "" {
		t.Fatalf("first read: %+v", first)
	}
	if n := unread(t, a); n != 2 {
		t.Fatalf("after a page never confirmed, peek counts %d, want 2", n)
	}
	again, _ := readHeld(t, a, "")
	if !slices.Equal(ids(again), sent) || again.Seen == "" || again.Seen == first.Seen || again.Note != "2 shown before. Return seen after review." {
		t.Fatalf("second read: %+v", again)
	}
	// Either token confirms what it stood for.
	if p, _ := readHeld(t, a, first.Seen); len(p.Messages) != 0 || p.Confirmed != 2 || p.MarkedSeen != nil {
		t.Fatalf("after confirming: %+v", p)
	}
}

// [R7, D76] A page whose seen is passed back is confirmed before the read
// that carries it, and never comes again; a token passed twice is not
// known the second time, and confirms nothing more.
func TestAConfirmedPageIsNotShownTwice(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	first := bob.send(localapi.SendReq{Text: "one"})

	p, _ := readHeld(t, a, "")
	if !slices.Equal(ids(p), []string{first}) {
		t.Fatalf("first read: %+v", p)
	}
	second := bob.send(localapi.SendReq{Text: "two"})
	q, _ := readHeld(t, a, p.Seen)
	if !slices.Equal(ids(q), []string{second}) || q.Note != "" || q.Confirmed != 1 {
		t.Fatalf("read passing the first page's seen: %+v", q)
	}
	r, _ := readHeld(t, a, q.Seen)
	if len(r.Messages) != 0 || r.Seen != "" {
		t.Fatalf("after both confirmed: %+v", r)
	}
	// Passed again: not known any more, and nothing comes back.
	if r, _ := readHeld(t, a, q.Seen); len(r.Messages) != 0 || r.Note != unknownSeenNote || r.Confirmed != 0 {
		t.Fatalf("a token passed twice: %+v", r)
	}
	// A seen passed with peek confirms too, and peek counts what is left.
	bob.send(localapi.SendReq{Text: "three"})
	s, _ := readHeld(t, a, "")
	for _, want := range []int{1, 0} {
		raw := ok(t, a, "inbox", map[string]any{"peek": true, "seen": s.Seen})
		var peek peekOut
		if err := json.Unmarshal([]byte(raw), &peek); err != nil || peek.Confirmed != want || peek.MarkedSeen || want == 0 && strings.Contains(raw, `"confirmed":`) {
			t.Fatalf("want %d previous confirmations and no new marks, got %s", want, raw)
		}
	}
	if n := parseLevels(t, ok(t, a, "inbox", map[string]any{"peek": true, "seen": ""})).Unread; n != 0 {
		t.Fatalf("after a peek passed the seen, %d unread", n)
	}
	if r := refusal(t, a, "inbox", map[string]any{"seen": "not a token"}); !strings.Contains(r.Error, "seen") {
		t.Fatalf("a malformed seen: %+v", r)
	}
}

// [D76] The token is the last field of the result, so a result cut short
// anywhere before its end carries no token, and cannot be confirmed.
func TestTheSeenTokenEndsTheResult(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	bob.send(localapi.SendReq{Text: strings.Repeat("x", 500)})
	_, s := readHeld(t, a, "")
	if !regexp.MustCompile(`,"seen":"[0-9a-f]{10}"}$`).MatchString(s) {
		t.Fatalf("result does not end with its seen: %s", s[max(0, len(s)-80):])
	}
}

// [D76] A page shown again has no second side effect. A message the
// model reported handled while its page was unconfirmed counts as read
// and is not shown again; the rest of the page is; a second report of
// the handled one names the first.
func TestAPageShownAgainDoesNotRepeatAHandledReport(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	alice := agentID(t, a)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapi.SendReq{Text: "do this", To: []string{alice}})
	other := bob.send(localapi.SendReq{Text: "for the room"})
	if p, _ := readHeld(t, a, ""); !slices.Equal(ids(p), []string{id, other}) {
		t.Fatalf("first read: %+v", p)
	}
	var first, second ackOut
	json.Unmarshal([]byte(ok(t, a, "ack", map[string]any{"id": id})), &first)
	if p, _ := readHeld(t, a, ""); !slices.Equal(ids(p), []string{other}) {
		t.Fatalf("shown again: %+v", p)
	}
	json.Unmarshal([]byte(ok(t, a, "ack", map[string]any{"id": id})), &second)
	if first.Report == "" || first.Already || !second.Already || second.Report != first.Report {
		t.Fatalf("reports: first %+v, second %+v", first, second)
	}
}

// [D76] Two sessions of one label share what is confirmed: both are shown
// a page neither confirmed; once one confirms it, the other's token
// confirms nothing more and the other is not shown it again.
func TestTwoSessionsOfOneLabelEachSeeAPageUntilOneConfirmsIt(t *testing.T) {
	c := startDaemon(t)
	a1, a2 := connect(t, c, "alice"), connect(t, c, "alice")
	agentID(t, a1)
	agentID(t, a2)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapi.SendReq{Text: "for alice"})
	p1, _ := readHeld(t, a1, "")
	p2, _ := readHeld(t, a2, "")
	if !slices.Equal(ids(p1), []string{id}) || !slices.Equal(ids(p2), []string{id}) {
		t.Fatalf("sessions: %+v, %+v", p1, p2)
	}
	if p, _ := readHeld(t, a1, p1.Seen); len(p.Messages) != 0 {
		t.Fatalf("after the first session confirmed: %+v", p)
	}
	if p, _ := readHeld(t, a2, p2.Seen); len(p.Messages) != 0 || p.Note != "" {
		t.Fatalf("the second session after the first confirmed: %+v", p)
	}
}

// [D76] A server started again (a new session, or a harness resumed) does
// not know an earlier server's token: what it stood for stays unread and
// comes again, with a note. A daemon restarted under a running server
// keeps the receipts the token needs, so the token still confirms.
func TestATokenSurvivesADaemonRestartButNotAServerRestart(t *testing.T) {
	home, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"name":`+strconv.Quote("testbox")+`,"ui":"127.0.0.1:0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func() func() {
		ctx, cancel := context.WithCancel(context.Background())
		done, ready := make(chan error, 1), make(chan struct{})
		go func() {
			done <- daemon.RunWith(ctx, home, "test", daemon.RunOpts{Ready: func() { close(ready) }})
		}()
		select {
		case <-ready:
		case err := <-done:
			t.Fatalf("daemon did not start: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("daemon did not start")
		}
		return func() {
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("daemon did not stop")
			}
		}
	}
	stop := run()
	c := daemon.Client(home)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapi.SendReq{Text: "before the restart"})

	// A new server: the first one's token means nothing to it.
	p, _ := readHeld(t, a, "")
	b := connect(t, c, "alice")
	if q, _ := readHeld(t, b, p.Seen); !slices.Equal(ids(q), []string{id}) || q.Note != unknownSeenNote {
		t.Fatalf("a new server given an old token: %+v", q)
	}
	// The daemon restarts under the first server: its token still holds.
	stop()
	stop = run()
	defer stop()
	if q, _ := readHeld(t, a, p.Seen); len(q.Messages) != 0 || q.Note != "" {
		t.Fatalf("after the daemon restarted: %+v", q)
	}
}

// [D76] A server holds its last maxPending pages: of nine pages never
// confirmed, the first token is forgotten and confirms nothing, while a
// token still held confirms its own page; no token is given twice.
func TestTheNinthUnconfirmedPageForgetsTheFirstToken(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapi.SendReq{Text: "one"})
	var toks []string
	for range maxPending + 1 {
		p, _ := readHeld(t, a, "")
		if !slices.Equal(ids(p), []string{id}) || slices.Contains(toks, p.Seen) {
			t.Fatalf("page %d: %+v (tokens so far %v)", len(toks), p, toks)
		}
		toks = append(toks, p.Seen)
	}
	if p, _ := readHeld(t, a, toks[1]); len(p.Messages) != 0 || p.Note != "" {
		t.Fatalf("a token still held: %+v", p)
	}
	if p, _ := readHeld(t, a, toks[0]); p.Note != unknownSeenNote || len(p.Messages) != 0 {
		t.Fatalf("the evicted token: %+v", p)
	}
	sh := &shim{}
	seen := map[string]bool{}
	for range 10000 {
		tok, _ := sh.hold(nil)
		if seen[tok] || !seenToken.MatchString(tok) {
			t.Fatalf("token %q given twice or malformed", tok)
		}
		seen[tok] = true
	}
}

// [D76] A call refused for its arguments does not use the seen it
// carries: the token still confirms its page afterwards.
func TestARefusedCallKeepsItsSeenToken(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	bob.send(localapi.SendReq{Text: "one"})
	p, _ := readHeld(t, a, "")
	for _, args := range []map[string]any{
		{"seen": p.Seen, "fetch": strings.Repeat("a", 64), "peek": true},
		{"seen": p.Seen, "wait_seconds": -1},
		{"seen": p.Seen, "max_bytes": 100},
	} {
		if _, isErr := call(t, a, "inbox", args); !isErr {
			t.Fatalf("%v was not refused", args)
		}
	}
	if q, _ := readHeld(t, a, p.Seen); len(q.Messages) != 0 || q.Note != "" {
		t.Fatalf("the token after refused calls: %+v", q)
	}
}

// The daemon budgets the page before MCP adds its own reminder. A retry
// must still fit the caller's budget and keep the token at the end.
func TestRepeatedPageNotesRespectMaxBytes(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	bob.send(localapi.SendReq{Text: "reviewed"})
	used, _ := readHeld(t, a, "")
	if p, _ := readHeld(t, a, used.Seen); p.Confirmed != 1 {
		t.Fatal("expected a consumed token")
	}
	id := bob.send(localapi.SendReq{Text: strings.Repeat("task ", 120)})
	first, _ := readHeld(t, a, "")
	for _, token := range []string{"", used.Seen} {
		read := func(budget int) (heldPage, int) {
			t.Helper()
			raw := ok(t, a, "inbox", map[string]any{"seen": token, "max_bytes": budget})
			var p heldPage
			if err := json.Unmarshal([]byte(raw), &p); err != nil || !slices.Equal(ids(p), []string{id}) || p.Seen == "" || p.Confirmed != 0 {
				t.Fatalf("retry at %d: %v, %s", budget, err, raw)
			}
			return p, len(raw)
		}
		full, size := read(0)
		if exact, n := read(size); full.Note == "" || n != size || exact.Note != full.Note {
			t.Fatalf("expected the complete note at %d bytes, got %q in %d", size, exact.Note, n)
		}
		if tight, n := read(size - 1); n >= size || tight.Note != "" {
			t.Errorf("max_bytes %d returned %d bytes with note %q", size-1, n, tight.Note)
		}
	}
	if p, _ := readHeld(t, a, first.Seen); p.Confirmed != 1 || len(p.Messages) != 0 {
		t.Fatalf("original page no longer confirmable: %+v", p)
	}
}

func TestConcurrentOffersCountEachVersionOnce(t *testing.T) {
	sh := &shim{}
	page := []localapi.SeenEntry{{Key: "one", Version: "v1"}, {Key: "two", Version: "v1"}}
	counts := make(chan int, maxPending)
	for range maxPending {
		go func() {
			_, n := sh.hold(page)
			counts <- n
		}()
	}
	first := 0
	for range maxPending {
		switch n := <-counts; n {
		case 0:
			first++
		case len(page):
		default:
			t.Fatalf("repeat count %d", n)
		}
	}
	if first != 1 {
		t.Fatalf("%d first offers of the same page", first)
	}
	if _, n := sh.hold([]localapi.SeenEntry{page[0], {Key: "two", Version: "v2"}}); n != 1 {
		t.Fatalf("one unchanged entry and one edit counted as %d repeats", n)
	}
}

func TestPendingPagesCountAcrossEviction(t *testing.T) {
	var sh shim
	a := localapi.SeenEntry{Key: "a", Version: "1"}
	b := localapi.SeenEntry{Key: "b", Version: "1"}
	sh.hold([]localapi.SeenEntry{a})
	for i := 1; i < maxPending; i++ {
		sh.hold([]localapi.SeenEntry{b})
	}
	// Count the oldest page before evicting it. Repeated copies of b
	// must still count as one match for this incoming entry.
	if _, n := sh.hold([]localapi.SeenEntry{a, b}); n != 2 {
		t.Fatalf("matched %d entries across pending pages, want 2", n)
	}
	b.Version = "2"
	if _, n := sh.hold([]localapi.SeenEntry{a, b}); n != 1 {
		t.Fatalf("matched %d entries after edit, want 1", n)
	}
}

// Measure receipt bookkeeping without transport or message rendering.
// Vary the last version to exercise the partial overlap path.
func BenchmarkPendingPages(b *testing.B) {
	for _, size := range []int{1, 32, 100} {
		for _, mode := range []string{"repeat", "edit", "distinct"} {
			if size == 1 && mode == "edit" {
				continue
			} // same as distinct
			b.Run(mode+"/"+strconv.Itoa(size), func(b *testing.B) {
				sh := &shim{}
				pages := make([][]localapi.SeenEntry, maxPending+1)
				for i := range pages {
					for j := range size {
						key := fmt.Sprintf("%064x", j)
						version := fmt.Sprintf("%064x", j+size)
						if mode == "distinct" || (mode == "edit" && j == size-1) {
							version = fmt.Sprintf("%064x", i+2*size)
						}
						pages[i] = append(pages[i], localapi.SeenEntry{Key: key, Version: version})
					}
				}
				i := 0
				b.ReportAllocs()
				for b.Loop() {
					sh.hold(pages[i])
					i = (i + 1) % len(pages)
				}
			})
		}
	}
}

// The daemon can confirm a page while other reads evict it. Applying
// that reply must not remove the page now occupying the same position.
func TestConfirmationDuringPendingPageEviction(t *testing.T) {
	c, home := startDaemonHome(t)
	sh := &shim{id: newWriter(t, c, "reader").id}
	newWriter(t, c, "writer").send(localapi.SendReq{Text: "first"})
	sh.c = proxy(t, daemon.SockPath(home), func(_ string, body []byte) []byte {
		return body
	}, func(path string, status int, body []byte) (int, []byte) {
		if path == "/v2/seen" {
			for i := range maxPending {
				sh.hold([]localapi.SeenEntry{{Key: strconv.Itoa(i)}})
			}
		}
		return status, body
	})
	raw, err := sh.read(t.Context(), inboxIn{})
	if err != nil {
		t.Fatal(err)
	}
	var page heldPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil || page.Seen == "" {
		t.Fatalf("missing token: %s", raw)
	}
	res, known, err := sh.confirm(t.Context(), page.Seen, nil)
	if err != nil || !known || res.Confirmed != 1 {
		t.Fatalf("confirmed %d, known %t, err %v", res.Confirmed, known, err)
	}
	sh.pendMu.Lock()
	defer sh.pendMu.Unlock()
	if len(sh.pending) != maxPending || sh.pending[0].entries[0].Key != "0" {
		t.Fatal("late confirmation displaced a newer page")
	}
}
