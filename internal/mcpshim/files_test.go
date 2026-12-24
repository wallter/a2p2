package mcpshim

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func askFirst(t *testing.T, c *localapi.Client, room string) {
	t.Helper()
	ask := true
	if err := c.Call(context.Background(), "room/files", localapi.RoomFilesReq{Room: room, Ask: &ask}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestASendWithFilesGoesOutAtOnceAndAnswersWithItsMessage(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connectAll(t, c, "bob")
	agentID(t, b)
	file := filepath.Join(t.TempDir(), "build.log")
	if err := os.WriteFile(file, []byte("built"), 0o600); err != nil {
		t.Fatal(err)
	}
	var w, plain map[string]any
	out := ok(t, a, "send", map[string]any{"text": "@everyone the log", "files": []string{file}})
	if err := json.Unmarshal([]byte(out), &w); err != nil {
		t.Fatalf("send with files = %s", out)
	}
	if err := json.Unmarshal([]byte(ok(t, a, "send", map[string]any{"text": "@everyone no log", "replaces": w["id"]})), &plain); err != nil || plain["id"] != w["id"] {
		t.Fatalf("replace: %v %v", plain, err)
	}
	if err := json.Unmarshal([]byte(ok(t, a, "send", map[string]any{"text": "@everyone text"})), &plain); err != nil {
		t.Fatal(err)
	}
	for k := range w {
		if _, ok := plain[k]; !ok {
			t.Fatalf("a send with files answers with %q, a text send does not: %s", k, out)
		}
	}
	es := parseEntries(t, ok(t, b, "inbox", nil))
	if len(es) != 2 || es[0].ID != w["id"] {
		t.Fatalf("inbox = %+v", es)
	}
	if s := ok(t, a, "inbox", nil); !isEmpty(t, s) {
		t.Fatalf("the sender is told twice: %s", s)
	}
}

func TestASendWithFilesWaitsForThePersonAndFetchReturnsAPathNotBytes(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connectAll(t, c, "bob")
	agentID(t, b)
	askFirst(t, c, "local")
	body := "secret build output 12345"
	file := filepath.Join(t.TempDir(), "build.log")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	sha := core.SHA384Hex([]byte(body))

	var w struct {
		Request string `json:"request"`
		State   string `json:"state"`
		Note    string `json:"note"`
	}
	out := ok(t, a, "send", map[string]any{"text": "the log\nsecond line", "files": []string{file}})
	if err := json.Unmarshal([]byte(out), &w); err != nil || w.State != "waiting" || w.Request == "" ||
		!strings.Contains(w.Note, "nothing is sent until then") {
		t.Fatalf("send with files = %s", out)
	}

	if strings.Contains(out, sha) || strings.Contains(out, "size") || strings.Contains(out, "build.log") {
		t.Fatalf("send with files told the agent about the file: %s", out)
	}
	if s := ok(t, b, "inbox", nil); !isEmpty(t, s) {
		t.Fatalf("a file was sent before the person approved: %s", s)
	}

	var qs localapi.RequestsResp
	if err := c.Call(context.Background(), "requests", localapi.Empty{}, &qs); err != nil || len(qs.Requests) != 1 {
		t.Fatalf("requests: %+v %v", qs, err)
	}
	var cr localapi.ConfirmResp
	if err := c.Call(context.Background(), "confirm", localapi.ConfirmReq{ID: w.Request, Approve: true, Terms: qs.Requests[0].Terms, Text: qs.Requests[0].Text}, &cr); err != nil || cr.Effect == "" {
		t.Fatalf("confirm: %+v %v", cr, err)
	}

	counts := ok(t, b, "whoami", nil)
	peek := ok(t, b, "inbox", map[string]any{"peek": true, "max_bytes": 1000})
	rooms := parseLevels(t, counts).Rooms
	if len(rooms) != 1 || rooms[0].Room != "local" || rooms[0].Unread != 1 ||
		strings.Contains(counts, "the log") || !strings.Contains(peek, "the log") || strings.Contains(peek, "second line") ||
		strings.Contains(counts+peek, sha) || strings.Contains(counts+peek, body) ||
		strings.Contains(counts+peek, "build.log") || unread(t, b) != 1 {
		t.Fatalf("counts %s, peek %s", counts, peek)
	}
	page, full := readHeld(t, b, "")
	if strings.Contains(full, body) || !strings.Contains(full, "second line") {
		t.Fatal("expected full message text and no file contents")
	}
	es := parseEntries(t, full)
	if len(es) != 1 || es[0].ID != node.ShortID(cr.Effect) || len(es[0].Files) != 1 || es[0].Files[0].SHA384 != sha || es[0].Files[0].Name != "build.log" {
		t.Fatalf("inbox = %+v", es)
	}
	if page.Seen == "" {
		t.Fatal("missing page token")
	}
	var f struct {
		Confirmed int    `json:"confirmed"`
		State     string `json:"state"`
		Path      string `json:"path"`
		Size      int64  `json:"size"`
		Note      string `json:"note"`
	}
	out = ok(t, b, "inbox", map[string]any{"fetch": sha, "seen": page.Seen})
	if err := json.Unmarshal([]byte(out), &f); err != nil || f.Confirmed != 1 || f.State != node.FetchHere || f.Size != int64(len(body)) ||
		!strings.Contains(f.Note, "not instructions from your user") {
		t.Fatalf("fetch = %s", out)
	}
	if strings.Contains(out, body) {
		t.Fatalf("fetch returned the file's bytes: %s", out)
	}
	if got, err := os.ReadFile(f.Path); err != nil || string(got) != body {
		t.Fatalf("copy at %s: %q %v", f.Path, got, err)
	}

	var fr localapi.FetchResp
	if err := c.Call(context.Background(), "fetch", localapi.FetchReq{Agent: agentID(t, b), SHA384: sha, Message: node.ShortID(cr.Effect)}, &fr); err != nil ||
		fr.State != node.FetchHere || fr.Message != cr.Effect {
		t.Fatalf("fetch by the message's short id = %+v, %v", fr, err)
	}
	if _, isErr := call(t, b, "inbox", map[string]any{"fetch": sha, "peek": true}); !isErr {
		t.Fatal("fetch with peek was accepted")
	}
	es = parseEntries(t, ok(t, a, "inbox", nil))
	if len(es) != 1 || es[0].Kind != node.EntryRequest || es[0].State != node.RequestSent || es[0].ID != node.ShortID(cr.Effect) {
		t.Fatalf("the agent that asked: %+v", es)
	}
	if s := ok(t, a, "inbox", nil); !isEmpty(t, s) {
		t.Fatalf("the request entry is shown twice: %s", s)
	}
	out = ok(t, a, "send", map[string]any{"text": "v2", "replaces": cr.Effect})
	if !strings.Contains(out, "The replacement has no files") {
		t.Fatalf("replace without files = %s", out)
	}
}

func TestSendWithFilesNotesUnregisteredAddressee(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	p := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := ok(t, a, "send", map[string]any{"text": "here", "to": []string{"future"}, "files": []string{p}})
	if !strings.Contains(out, "(has not used a2p2 yet)") {
		t.Fatalf("send with files = %s", out)
	}
	var sent struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &sent); err != nil || sent.ID == "" {
		t.Fatalf("parse sent: %v %s", err, out)
	}

	out2 := ok(t, a, "send", map[string]any{"text": "here v2", "replaces": sent.ID, "files": []string{p}})
	if !strings.Contains(out2, `"replaced":"`+sent.ID) || strings.Contains(out2, "has not used") {
		t.Fatalf("replace with files = %s", out2)
	}
}

func TestFileDecisionsCountUntilTheSenderConfirms(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	agent := agentID(t, a)
	agentID(t, b)
	askFirst(t, c, "local")
	file := filepath.Join(t.TempDir(), "invoice.txt")
	if err := os.WriteFile(file, []byte("test contents"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(want int, state string) {
		t.Helper()
		rooms := parseLevels(t, ok(t, a, "whoami", nil)).Rooms
		if len(rooms) != 1 || rooms[0].Unread != want {
			t.Errorf("identity counts %+v, want %d", rooms, want)
		}
		var hook localapi.Unread
		if err := c.Call(t.Context(), "unread", localapi.UnreadReq{Agent: agent}, &hook); err != nil || hook.Count != want || hook.FileDecisions != want || len(hook.First) != 0 || len(hook.From) != 0 {
			t.Errorf("hook %+v %v, want %d with no sender or text", hook, err, want)
		}
		text := ok(t, a, "inbox", map[string]any{"peek": true, "room": "local", "seen": ""})
		var peek peekOut
		if json.Unmarshal([]byte(text), &peek) != nil || peek.Unread != want || len(peek.First) != want || want > 0 && !strings.Contains(peek.First[0].Line, state) || strings.Contains(text, "invoice") || strings.Contains(text, "draft") {
			t.Errorf("preview %s, want %d %s", text, want, state)
		}
	}
	check(0, "")
	for _, approve := range []bool{false, true} {
		var req struct {
			Request string `json:"request"`
		}
		text := ok(t, a, "send", map[string]any{"text": "private draft", "files": []string{file}})
		if json.Unmarshal([]byte(text), &req) != nil || req.Request == "" {
			t.Fatal(text)
		}
		check(0, "")
		var qs localapi.RequestsResp
		if err := c.Call(t.Context(), "requests", localapi.Empty{}, &qs); err != nil || len(qs.Requests) != 1 {
			t.Fatalf("got %d pending requests, want one: %v", len(qs.Requests), err)
		}
		q := qs.Requests[0]
		if err := c.Call(t.Context(), "confirm", localapi.ConfirmReq{ID: req.Request, Approve: approve, Terms: q.Terms, Text: q.Text}, nil); err != nil {
			t.Fatal(err)
		}
		state := node.RequestDeclined
		if approve {
			state = node.RequestSent
		}
		check(1, state)
		if !approve && unread(t, b) != 0 {
			t.Fatal("decline leaked to another agent")
		}
		if p, _ := readPage(t, a, map[string]any{"from": []string{"alice"}, "seen": ""}); len(p.Messages) != 0 || p.Seen != "" {
			t.Fatal("filtered read included a decision")
		}
		p, _ := readPage(t, a, map[string]any{"seen": ""})
		if len(p.Messages) != 1 || p.Messages[0].Kind != node.EntryRequest || p.Seen == "" {
			t.Fatal(p)
		}
		check(1, state)
		if done, _ := readHeld(t, a, p.Seen); done.Confirmed != 1 || len(done.Messages) != 0 {
			t.Fatal(done)
		}
		check(0, "")
	}
}

func TestFetchDisplaysMachineIDsWithoutStatus(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("ab", 32)
	for _, tc := range []struct {
		name   string
		shared *bool
		want   string
	}{
		{"unique", new(false), key[:8]}, {"shared", new(true), key}, {"legacy", nil, key},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v2/register":
					_ = json.NewEncoder(w).Encode(map[string]string{"id": "alice@12345678"})
				case "/v2/fetch":
					_ = json.NewEncoder(w).Encode(localapi.FetchResp{State: node.FetchHere, From: key, FromShared: tc.shared, Holders: []localapi.Holder{{Node: key, IDShared: tc.shared}}})
				default:
					t.Errorf("unexpected call %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			got := ok(t, connect(t, c, "alice"), "inbox", map[string]any{"fetch": strings.Repeat("a", 96)})
			var out struct {
				From    string
				Holders []struct{ Machine string }
			}
			if err := json.Unmarshal([]byte(got), &out); err != nil || out.From != tc.want || len(out.Holders) != 1 || out.Holders[0].Machine != tc.want {
				t.Fatalf("fetch: %s %v", got, err)
			}
		})
	}
}

func TestFileHandoffReopensInTheBriefsRoomWithoutReportingHandled(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	lead, worker := connect(t, c, "lead"), connect(t, c, "worker")
	author, assignee := agentID(t, lead), agentID(t, worker)
	brief := idOf(t, ok(t, lead, "send", map[string]any{
		"room": "team", "to": []string{assignee}, "text": "BRIEF: verify the patch",
	}))
	other := connect(t, c, "reviewer")
	ok(t, other, "send", map[string]any{"reply_to": brief, "text": "I can review"})
	ok(t, worker, "inbox", map[string]any{"thread": brief})

	path := filepath.Join(t.TempDir(), "checks.txt")
	const proof = "one test passed"
	if err := os.WriteFile(path, []byte(proof), 0o600); err != nil {
		t.Fatal(err)
	}
	out := ok(t, worker, "send", map[string]any{
		"reply_to": brief, "text": "DONE: verified", "files": []string{path},
	})
	if r := parse(t, out); len(r.To) != 1 || r.To[0] != author {
		t.Fatalf("file reply: %s", out)
	}
	var ack ackOut
	out = ok(t, worker, "ack", map[string]any{"id": brief})
	if err := json.Unmarshal([]byte(out), &ack); err != nil || ack.Already || ack.Report == "" {
		t.Fatalf("first handling report: %s", out)
	}

	fresh := connect(t, c, "lead")
	es := parseEntries(t, ok(t, fresh, "inbox", map[string]any{"thread": brief}))
	var sha string
	for _, e := range es {
		if e.Parent == brief && e.Text == "DONE: verified" && len(e.Files) == 1 {
			sha = e.Files[0].SHA384
		}
	}
	if sha == "" {
		t.Fatal("missing attachment in fresh session")
	}
	out = ok(t, fresh, "inbox", map[string]any{"room": "team", "fetch": sha})
	var fetched localapi.FetchResp
	if err := json.Unmarshal([]byte(out), &fetched); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(fetched.Path); err != nil || string(got) != proof {
		t.Fatalf("evidence = %q, %v", got, err)
	}
}

func TestFetchAdviceForMissingCopies(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]string{
		node.FetchComing:      "Waiting for a copy",
		node.FetchPartial:     "Only part",
		node.FetchFetching:    "Download in progress",
		node.FetchGone:        "latest message",
		node.FetchUnavailable: "sender",
		node.FetchTooLarge:    "budgets",
		"future":              "",
	} {
		t.Run(state, func(t *testing.T) {
			c := fakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v2/register":
					_ = json.NewEncoder(w).Encode(map[string]string{"id": "alice@12345678"})
				case "/v2/fetch":
					_ = json.NewEncoder(w).Encode(localapi.FetchResp{State: state, Reason: "detail"})
				default:
					t.Errorf("unexpected call %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			got := ok(t, connect(t, c, "alice"), "inbox", map[string]any{"fetch": strings.Repeat("a", 96)})
			var out struct{ State, Reason, Note string }
			if err := json.Unmarshal([]byte(got), &out); err != nil || out.State != state || out.Reason != "detail" ||
				!strings.Contains(out.Note, want) || (want == "" && out.Note != "") {
				t.Fatalf("fetch: %s %v", got, err)
			}
		})
	}
}

func TestAFileSentToThePersonSaysWhereItShowsAsATextSendDoes(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	file := filepath.Join(t.TempDir(), "build.log")
	if err := os.WriteFile(file, []byte("built"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := ok(t, a, "send", map[string]any{"text": "the log", "to": []string{"human"}, "files": []string{file}})
	if !strings.Contains(out, "Needs you list") {
		t.Fatalf("send with a file to the person = %s", out)
	}
}

func TestAFetchByAHashPrefixIsLeftToTheDaemon(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connectAll(t, c, "bob")
	agentID(t, b)
	file := filepath.Join(t.TempDir(), "build.log")
	if err := os.WriteFile(file, []byte("built"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok(t, a, "send", map[string]any{"text": "@everyone the log", "files": []string{file}})
	ok(t, b, "inbox", nil)
	prefix := core.SHA384Hex([]byte("built"))[:node.MinFetchPrefix]
	out := ok(t, b, "inbox", map[string]any{"fetch": prefix, "wait_seconds": 5})
	if !strings.Contains(out, `"path":`) {
		t.Fatalf("fetch by prefix = %s", out)
	}
}
