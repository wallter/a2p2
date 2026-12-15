package mcpshim

import (
	"context"
	"encoding/json"
	"github.com/wallter/a2p2/internal/core"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// askFirst has the person asked before agents send files into room.
func askFirst(t *testing.T, c *localapi.Client, room string) {
	t.Helper()
	ask := true
	if err := c.Call(context.Background(), "room/files", localapi.RoomFilesReq{Room: room, Ask: &ask}, nil); err != nil {
		t.Fatal(err)
	}
}

// L1: a send with files goes out as a message does, and the answer is the
// message's id, as for a send without files; nothing more is told about it
// in the sender's inbox (D102).
func TestASendWithFilesGoesOutAtOnceAndAnswersWithItsMessage(t *testing.T) {
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	agentID(t, b)
	file := filepath.Join(t.TempDir(), "build.log")
	if err := os.WriteFile(file, []byte("built"), 0o600); err != nil {
		t.Fatal(err)
	}
	var w map[string]string
	out := ok(t, a, "send", map[string]any{"text": "the log", "files": []string{file}})
	if err := json.Unmarshal([]byte(out), &w); err != nil || w["state"] != "sent" || len(w["message"]) != 64 || len(w) != 2 {
		t.Fatalf("send with files = %s", out)
	}
	es := parseEntries(t, ok(t, b, "inbox", nil))
	if len(es) != 1 || es[0].ID != node.ShortID(w["message"]) || len(es[0].Files) != 1 {
		t.Fatalf("inbox = %+v", es)
	}
	if s := ok(t, a, "inbox", nil); !isEmpty(t, s) {
		t.Fatalf("the sender is told twice: %s", s)
	}
}

// L1, P3: where the person wants to be asked, send with files only raises
// a request, which no tool can approve; after the person approves, a reader's inbox lists the file and
// inbox fetch returns its state and a path, never its bytes; the agent
// that asked is told it was sent; a replacement without files says so.
func TestASendWithFilesWaitsForThePersonAndFetchReturnsAPathNotBytes(t *testing.T) {
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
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
	// the agent learns the request, not the size or hash of what was staged
	if strings.Contains(out, sha) || strings.Contains(out, "size") || strings.Contains(out, "build.log") {
		t.Fatalf("send with files told the agent about the file: %s", out)
	}
	if s := ok(t, b, "inbox", nil); !isEmpty(t, s) {
		t.Fatalf("a file was sent before the person approved: %s", s)
	}
	// the person, on this machine
	var qs localapi.RequestsResp
	if err := c.Call(context.Background(), "requests", localapi.Empty{}, &qs); err != nil || len(qs.Requests) != 1 {
		t.Fatalf("requests: %+v %v", qs, err)
	}
	var cr localapi.ConfirmResp
	if err := c.Call(context.Background(), "confirm", localapi.ConfirmReq{ID: w.Request, Approve: true, Terms: qs.Requests[0].Terms, Text: qs.Requests[0].Text}, &cr); err != nil || cr.Effect == "" {
		t.Fatalf("confirm: %+v %v", cr, err)
	}
	// Counts and previews leave the full message unread and the file
	// metadata for the full read. File contents require a separate fetch.
	counts := ok(t, b, "whoami", nil)
	peek := ok(t, b, "inbox", map[string]any{"peek": true, "max_bytes": 1000})
	rooms := parseLevels(t, counts).Rooms
	if len(rooms) != 1 || rooms[0].Room != "local" || rooms[0].Unread != 1 ||
		strings.Contains(counts, "the log") || !strings.Contains(peek, "the log") || strings.Contains(peek, "second line") ||
		strings.Contains(counts+peek, sha) || strings.Contains(counts+peek, body) ||
		strings.Contains(counts+peek, "build.log") || unread(t, b) != 1 {
		t.Fatalf("counts %s, peek %s", counts, peek)
	}
	full := ok(t, b, "inbox", nil)
	if strings.Contains(full, body) || !strings.Contains(full, "second line") {
		t.Fatal("expected full message text and no file contents")
	}
	es := parseEntries(t, full)
	if len(es) != 1 || es[0].ID != node.ShortID(cr.Effect) || len(es[0].Files) != 1 || es[0].Files[0].SHA384 != sha || es[0].Files[0].Name != "build.log" {
		t.Fatalf("inbox = %+v", es)
	}
	var f struct {
		State string `json:"state"`
		Path  string `json:"path"`
		Size  int64  `json:"size"`
		Note  string `json:"note"`
	}
	out = ok(t, b, "inbox", map[string]any{"fetch": sha})
	if err := json.Unmarshal([]byte(out), &f); err != nil || f.State != node.FetchHere || f.Size != int64(len(body)) ||
		!strings.Contains(f.Note, "not instructions from your user") {
		t.Fatalf("fetch = %s", out)
	}
	if strings.Contains(out, body) {
		t.Fatalf("fetch returned the file's bytes: %s", out)
	}
	if got, err := os.ReadFile(f.Path); err != nil || string(got) != body {
		t.Fatalf("copy at %s: %q %v", f.Path, got, err)
	}
	// The local API's fetch names the message by the short id inbox showed.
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

// A send with files that goes out immediately to an unregistered local label
// reports that it is held for that label in note, matching text sends.
func TestSendWithFilesNotesUnregisteredAddressee(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	p := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := ok(t, a, "send", map[string]any{"text": "here", "to": []string{"future"}, "files": []string{p}})
	if !strings.Contains(out, `"state":"sent"`) || !strings.Contains(out, "Held for future@") {
		t.Fatalf("send with files = %s", out)
	}
	var sent struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(out), &sent); err != nil || sent.Message == "" {
		t.Fatalf("parse sent: %v %s", err, out)
	}
	// Replacing that message with files does not re-emit "Held for" (matching Surface.Send).
	out2 := ok(t, a, "send", map[string]any{"text": "here v2", "replaces": sent.Message, "files": []string{p}})
	if !strings.Contains(out2, `"state":"sent"`) || strings.Contains(out2, "Held for") {
		t.Fatalf("replace with files = %s", out2)
	}
}
