package localapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type filesMachine struct {
	machine
	alice, bob string
}

func newFilesMachine(t *testing.T) *filesMachine {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	key := core.DeriveKey(append([]byte{7}, make([]byte, 31)...))
	mach := node.NewMachine(st, key, node.MachineOpts{})
	rooms, err := node.OpenRooms(ctx, mach)
	if err != nil {
		t.Fatal(err)
	}
	files := node.NewFiles(rooms, nil, node.FilesOpts{})
	if err := files.Start(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := node.OpenSurface(ctx, mach, rooms, node.SurfaceOpts{Name: "m"})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: Handler(s, Info{Version: "t"})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	m := &filesMachine{machine: machine{id: mach.ID, s: s, c: NewClient(filepath.Join(dir, "s")), st: st}}
	m.alice = call[store.Agent](t, m.c, "register", RegisterReq{Harness: "test", Label: "alice"}).ID
	m.bob = call[store.Agent](t, m.c, "register", RegisterReq{Harness: "test", Label: "bob"}).ID
	call[Room](t, m.c, "room/create", RoomReq{Room: "team"})

	ask := true
	call[RoomFiles](t, m.c, "room/files", RoomFilesReq{Room: "team", Ask: &ask})
	return m
}

func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func sha(body string) string {
	return core.SHA384Hex([]byte(body))
}

func requestEntry(es []Entry) *Entry {
	for i := range es {
		if es[i].Kind == node.EntryRequest {
			return &es[i]
		}
	}
	return nil
}

func (m *filesMachine) approve(t *testing.T, id string) ConfirmResp {
	t.Helper()
	for _, q := range call[RequestsResp](t, m.c, "requests", Empty{}).Requests {
		if q.ID == id {
			return call[ConfirmResp](t, m.c, "confirm", ConfirmReq{ID: id, Approve: true, Terms: q.Terms, Text: q.Text})
		}
	}
	t.Fatalf("no request %s", id)
	return ConfirmResp{}
}

func TestAnApprovalWithoutTheTermsShownIsRefused(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	w := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{writeFile(t, "a.txt", "abc")}})
	q := call[RequestsResp](t, m.c, "requests", Empty{}).Requests[0]
	for _, terms := range []string{"", strings.Repeat("0", 96), strings.ToUpper(q.Terms)} {
		err := m.c.Call(context.Background(), "confirm", ConfirmReq{ID: w.Request, Approve: true, Terms: terms, Text: q.Text}, nil)
		if r := RefusalOf(err); r.Code != node.ErrorTermsChanged || r.Retryable {
			t.Fatalf("terms %q: %+v", terms, r)
		}
	}
	if qs := call[RequestsResp](t, m.c, "requests", Empty{}); len(qs.Requests) != 1 {
		t.Fatalf("a refused approval decided the request: %+v", qs)
	}
	if c := m.approve(t, w.Request); c.State != store.RequestApproved {
		t.Fatalf("approve with the terms shown = %+v", c)
	}
	w = call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "y", Files: []string{writeFile(t, "b.txt", "b")}})
	text := shownText(t, m.c, w.Request)
	if r := RefusalOf(m.c.Call(context.Background(), "confirm", ConfirmReq{ID: w.Request}, nil)); r.Code != node.ErrorInvalid {
		t.Fatalf("decline without the text shown = %+v", r)
	}
	if c := call[ConfirmResp](t, m.c, "confirm", ConfirmReq{ID: w.Request, Text: text}); c.State != store.RequestDeclined {
		t.Fatalf("decline = %+v", c)
	}

	for _, approve := range []bool{true, false} {
		err := m.c.Call(context.Background(), "confirm", ConfirmReq{ID: w.Request, Approve: approve, Text: text, Terms: "x"}, nil)
		if r := RefusalOf(err); r.Code != node.ErrorNotFound {
			t.Fatalf("approve %v after the decline = %+v", approve, r)
		}
	}
}

func TestASendWithAFileWaitsForThePersonAndTheReaderFetchesIt(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	body := "line one\nline two\n"
	p := writeFile(t, "build.log", body)
	var w SendResp
	raw, err := m.c.CallRaw(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "the log", Files: []string{p}}, &w)
	if err != nil || w.State != "waiting" || w.Request == "" {
		t.Fatalf("send = %+v %v", w, err)
	}

	if want := `{"state":"waiting","request":"` + w.Request + `","room":"` + w.Room + `","room_label":"team",` +
		`"notes":["Agents at the default level do not see it: start it with @everyone, or address them by name."]}`; strings.TrimSpace(string(raw)) != want {
		t.Fatalf("send answered %s, want %s", raw, want)
	}
	if in := call[InboxResp](t, m.c, "inbox", InboxReq{Agent: m.bob}); len(in.Entries) != 0 {
		t.Fatalf("nothing is written before approval: %+v", in.Entries)
	}
	qs := call[RequestsResp](t, m.c, "requests", Empty{})
	if len(qs.Requests) != 1 {
		t.Fatalf("requests = %+v", qs)
	}
	q := qs.Requests[0]
	if q.Kind != store.RequestSendFiles || q.Agent != m.alice || q.TextLine != "the log" || len(q.To) != 1 || q.To[0] != "everyone" ||
		q.Members != 1 || len(q.Terms) != 96 || len(q.Files) != 1 || q.Created == "" || q.Deadline == "" || !strings.Contains(q.Text, "1 file") {
		t.Fatalf("request = %+v", q)
	}
	if f := q.Files[0]; !strings.HasSuffix(f.Path, string(filepath.Separator)+"build.log") || !filepath.IsAbs(f.Path) ||
		f.Size != int64(len(body)) || f.SHA384 != sha(body) {
		t.Fatalf("request file = %+v", f)
	}
	call[LevelResp](t, m.c, "level", LevelReq{Agent: m.bob, Level: store.LevelAll})
	c := call[ConfirmResp](t, m.c, "confirm", ConfirmReq{ID: q.ID, Text: q.Text, Approve: true, Terms: q.Terms})
	if c.State != store.RequestApproved || c.Effect == "" {
		t.Fatalf("confirm = %+v", c)
	}
	in := call[InboxResp](t, m.c, "inbox", InboxReq{Agent: m.bob})
	if len(in.Entries) != 1 || in.Entries[0].ID != c.Effect || len(in.Entries[0].Files) != 1 {
		t.Fatalf("inbox = %+v", in.Entries)
	}
	if f := in.Entries[0].Files[0]; f.Name != "build.log" || f.SHA384 != sha(body) || f.State != node.FileStateHere {
		t.Fatalf("entry file = %+v", f)
	}
	userError(t, m.c, "fetch", FetchReq{Agent: m.bob, SHA384: "nothex"})
	userError(t, m.c, "fetch", FetchReq{Agent: m.bob, SHA384: sha(body), WaitMS: 200000})
	userError(t, m.c, "fetch", FetchReq{Agent: m.bob, SHA384: sha("not listed")})
	fr := call[FetchResp](t, m.c, "fetch", FetchReq{Agent: m.bob, Room: "team", SHA384: sha(body)})
	if fr.State != node.FetchHere || fr.Size != int64(len(body)) || fr.Message != c.Effect {
		t.Fatalf("fetch = %+v", fr)
	}
	if got, err := os.ReadFile(fr.Path); err != nil || !bytes.Equal(got, []byte(body)) {
		t.Fatalf("fetched copy %s: %q, %v", fr.Path, got, err)
	}
	tr := call[TraceResp](t, m.c, "trace", IDReq{ID: c.Effect})
	if len(tr.Files) != 1 || tr.Files[0].SHA384 != sha(body) || tr.Files[0].State != node.FileStateHere || tr.Files[0].Holders == nil {
		t.Fatalf("trace files = %+v", tr.Files)
	}

	ia := call[InboxResp](t, m.c, "inbox", InboxReq{Agent: m.alice})
	r := requestEntry(ia.Entries)
	if r == nil || r.State != node.RequestSent || r.ID != c.Effect || r.Request != q.ID || r.Key != q.ID {
		t.Fatalf("request entry = %+v", ia.Entries)
	}
	sr := call[SeenResp](t, m.c, "seen", SeenReq{Agent: m.alice, Entries: []SeenEntry{{Key: r.Key}}})
	if len(sr.Results) != 1 || !sr.Results[0].OK {
		t.Fatalf("seen = %+v", sr)
	}
	if ia := call[InboxResp](t, m.c, "inbox", InboxReq{Agent: m.alice}); requestEntry(ia.Entries) != nil {
		t.Fatalf("a confirmed request entry is shown again: %+v", ia.Entries)
	}

	if sr := call[SeenResp](t, m.c, "seen", SeenReq{Agent: m.bob, Entries: []SeenEntry{{Key: q.ID}}}); sr.Results[0].OK {
		t.Fatalf("another agent confirmed the request entry: %+v", sr)
	}
}

func TestAFileShownInHistoryMayBeFetchedButNotReportedHandled(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	w := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "for all", Files: []string{writeFile(t, "a.txt", "abc")}})
	c := m.approve(t, w.Request)
	h := call[Entries](t, m.c, "history", HistoryReq{Agent: m.bob, Room: "team"})
	if len(h.Entries) != 1 || len(h.Entries[0].Files) != 1 {
		t.Fatalf("history = %+v", h.Entries)
	}
	if fr := call[FetchResp](t, m.c, "fetch", FetchReq{Agent: m.bob, SHA384: sha("abc")}); fr.State != node.FetchHere {
		t.Fatalf("fetch after history = %+v", fr)
	}
	userError(t, m.c, "ack", AckReq{Agent: m.bob, ID: c.Effect})
}

func TestADeclinedSendWithAFileTellsTheAgentThatAsked(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	w := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "x", To: []string{m.bob},
		Files: []string{writeFile(t, "a.txt", "a")}})
	q := call[RequestsResp](t, m.c, "requests", Empty{}).Requests[0]
	if w.Request != q.ID || len(q.To) != 1 || q.To[0] != m.bob || q.Members != 0 {
		t.Fatalf("request names its addressee: %+v", q)
	}
	if c := call[ConfirmResp](t, m.c, "confirm", ConfirmReq{ID: q.ID, Text: q.Text}); c.State != store.RequestDeclined {
		t.Fatalf("decline = %+v", c)
	}
	if in := call[InboxResp](t, m.c, "inbox", InboxReq{Agent: m.bob}); len(in.Entries) != 0 {
		t.Fatalf("a declined send was written: %+v", in.Entries)
	}
	r := requestEntry(call[InboxResp](t, m.c, "inbox", InboxReq{Agent: m.alice}).Entries)
	if r == nil || r.State != node.RequestDeclined || r.ID != q.ID {
		t.Fatalf("request entry = %+v", r)
	}
}

func TestASendWithFilesRefusesBadPathsAndTooManyFiles(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	userError(t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{"relative.txt"}})
	userError(t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{filepath.Join(t.TempDir(), "missing")}})
	userError(t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{t.TempDir()}})
	userError(t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "", Files: []string{writeFile(t, "a", "a")}})
	userError(t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Choices: []string{"a"}, Files: []string{writeFile(t, "a", "a")}})
	var many []string
	for i := range 9 {
		many = append(many, writeFile(t, "f", strings.Repeat("x", i+1)))
	}
	err := m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: many}, nil)
	if e, ok := err.(*Error); !ok || e.Code != node.ErrorTooLarge {
		t.Fatalf("nine files: %v", err)
	}
	if qs := call[RequestsResp](t, m.c, "requests", Empty{}); len(qs.Requests) != 0 {
		t.Fatalf("a refused send raised a request: %+v", qs)
	}
}

func TestEveryRefusalOfAPathSaysItsOwnReason(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	big := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, 257<<20); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	empty := writeFile(t, "empty.txt", "")
	own := filepath.Join(m.st.FileRoot(), "identity.key")
	if err := os.WriteFile(own, []byte("the machine key"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, reason string }{
		{"missing", filepath.Join(dir, "missing"), "there is no such file"},
		{"empty", empty, "it is empty"},
		{"directory", dir, "it is not a regular file"},
		{"too large", big, "it is larger than the limit of 256 MiB"},
		{"a2p2's own file", own, "it is one of a2p2's own files"},
	} {
		err := m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{tc.path}}, nil)
		var e *Error
		if !errors.As(err, &e) || e.Code != node.ErrorInvalid ||
			!strings.Contains(e.Msg, tc.reason) || !strings.Contains(e.Msg, tc.path) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}

	m.st.SetFileBudgets(10, 0)
	err := m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x",
		Files: []string{writeFile(t, "over.txt", "more than ten bytes")}}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != node.ErrorInvalid ||
		!strings.Contains(e.Msg, "not enough space for files") || !strings.Contains(e.Msg, "need 19 bytes, and this room has") {
		t.Errorf("over the budget: %v", err)
	}
	if qs := call[RequestsResp](t, m.c, "requests", Empty{}); len(qs.Requests) != 0 {
		t.Fatalf("a refused send raised a request: %+v", qs)
	}
}

func TestASendListingTheSameBytesTwiceRaisesOneRequestWithOneFile(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	a := writeFile(t, "a.txt", "abc")
	b := writeFile(t, "b.txt", "abc")
	if err := os.Link(a, a+".other"); err != nil {
		t.Fatal(err)
	}
	w := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{a, b}})
	qs := call[RequestsResp](t, m.c, "requests", Empty{}).Requests
	if len(qs) != 1 || qs[0].ID != w.Request || len(qs[0].Files) != 1 || qs[0].Files[0].SHA384 != sha("abc") ||
		qs[0].Files[0].Size != 3 || qs[0].Files[0].Links != 2 {
		t.Fatalf("requests = %+v", qs)
	}
}

func TestAnInternalFileErrorIsLoggedAndAnsweredWithoutItsPath(t *testing.T) {
	t.Parallel()
	secret := filepath.Join(t.TempDir(), "private-report.txt")
	_, err := os.Open(secret)
	for _, e := range []error{err, fmt.Errorf("stage: %w", err), &os.LinkError{Op: "link", Old: secret, New: secret + "2", Err: os.ErrExist}} {
		if got := scrub(e); strings.Contains(got, "private-report") || got == "" {
			t.Errorf("scrub(%v) = %q", e, got)
		}
	}
}

func TestTheRequestEscapesBidiCharactersInThePathAndNamesTheReplacedMessage(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	first := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "first version\nmore",
		Files: []string{writeFile(t, "a.txt", "a")}})
	c := m.approve(t, first.Request)

	p := writeFile(t, "report\u202etxt.exe", "b")
	w := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Text: "second", Replaces: c.Effect,
		Files: []string{p, "sha384:" + sha("a")}})
	q := call[RequestsResp](t, m.c, "requests", Empty{}).Requests[0]
	if q.ID != w.Request {
		t.Fatalf("request %s, send answered %s", q.ID, w.Request)
	}
	if q.Replaces == nil || q.Replaces.ID != c.Effect || q.Replaces.Line != "first version" || q.TextLine != "second" ||
		!strings.Contains(q.Text, "replace message "+c.Effect) {
		t.Fatalf("request = %+v", q)
	}
	f := q.Files[0]
	if strings.ContainsRune(f.Path, 0x202e) || !strings.HasSuffix(f.Path, `report\u{202e}txt.exe`) ||
		strings.ContainsRune(f.Name, 0x202e) {
		t.Fatalf("path not escaped: %q, name %q", f.Path, f.Name)
	}
	if k := q.Files[1]; !k.Kept || k.Path != "sha384:"+sha("a") || k.Name != "a.txt" {
		t.Fatalf("kept file = %+v", k)
	}
}

func TestEscapeDisplayWritesControlsAndBidiAsEscapes(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"plain/path.txt":           "plain/path.txt",
		"a\nb\tc\x1b[2J":           `a\u{a}b\u{9}c\u{1b}[2J`,
		"x\u0085y\u009b":           `x\u{85}y\u{9b}`,
		"\u200e\u200f\u061c":       `\u{200e}\u{200f}\u{61c}`,
		"\u202a\u202e\u2066\u2069": `\u{202a}\u{202e}\u{2066}\u{2069}`,
		"bad\xffbyte":              `bad\x{ff}byte`,
		"日本語.txt":                  "日本語.txt",
	} {
		if got := display.EscapeDisplay(in); got != want {
			t.Errorf("EscapeDisplay(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRoomFilesSetsTheSettingAndStatusShowsTheBudgets(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	rf := call[RoomFiles](t, m.c, "room/files", RoomFilesReq{Room: "team"})
	if rf.Mode != store.FilesCarry || rf.Budget <= 0 || rf.Held != 0 {
		t.Fatalf("room/files = %+v", rf)
	}
	if rf := call[RoomFiles](t, m.c, "room/files", RoomFilesReq{Room: "team", Mode: "keep"}); rf.Mode != store.FilesKeep {
		t.Fatalf("room/files keep = %+v", rf)
	}
	userError(t, m.c, "room/files", RoomFilesReq{Room: "team", Mode: "always"})
	userError(t, m.c, "room/files", RoomFilesReq{Room: "nowhere"})
	call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{writeFile(t, "a", "abc")}})
	st := call[Status](t, m.c, "status", StatusReq{})
	if st.Files.Budget <= 0 || st.Files.Held != 3 {
		t.Fatalf("status files = %+v", st.Files)
	}
	for _, r := range st.Rooms {
		if r.Label == "team" && (r.Files == nil || r.Files.Mode != store.FilesKeep || r.Files.Held != 3) {
			t.Fatalf("status room files = %+v", r.Files)
		}
	}
}

func TestTraceIncludesFormerFileHoldersInIDChecks(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	room, err := m.s.ResolveRoom(t.Context(), "team")
	if err != nil {
		t.Fatal(err)
	}
	w := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "log", Files: []string{writeFile(t, "build.log", "text")}})
	msg := m.approve(t, w.Request).Effect
	former := m.id[:8] + strings.Repeat("0", 56)
	if err := m.st.NoteFileObs(t.Context(), room, msg, sha("text"), former, store.AnswerNotYet, time.Now()); err != nil {
		t.Fatal(err)
	}
	tr := call[TraceResp](t, m.c, "trace", IDReq{ID: msg})
	if !tr.IDShared || len(tr.Files) != 1 || len(tr.Files[0].Holders) != 1 {
		t.Fatalf("trace: %+v", tr)
	}
	h := tr.Files[0].Holders[0]
	if h.Node != former || h.IDShared == nil || !*h.IDShared {
		t.Fatalf("former holder: %+v", h)
	}
}
