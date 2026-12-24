package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestFileRoutesRefuseWithoutTokenWithForeignOriginAndBadHost(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	body := "abc"
	msg := e.approve(t, e.sendFile(t, alice, "a.txt", body))
	routes := []struct {
		method, path string
		body         any
	}{
		{"GET", fileURL("team", msg, shaOf(body)), nil},
		{"POST", "/api/room-files", map[string]string{"room": "team", "mode": "keep"}},
	}
	for _, rt := range routes {
		if c, b := e.do(t, rt.method, rt.path, rt.body, func(r *http.Request) { r.Header.Del("Authorization") }); c != 401 || bytes.Contains(b, []byte(body)) {
			t.Errorf("%s without a token: %d", rt.path, c)
		}
		if c, _ := e.do(t, rt.method, rt.path, rt.body, func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }); c != 401 {
			t.Errorf("%s with a wrong token: %d", rt.path, c)
		}
		if c, _ := e.do(t, rt.method, rt.path, rt.body, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }); c != 403 {
			t.Errorf("%s from a foreign origin: %d", rt.path, c)
		}
		if c, _ := e.do(t, rt.method, rt.path, rt.body, func(r *http.Request) { r.Host = "evil.example:80" }); c != 403 {
			t.Errorf("%s with a bad host: %d", rt.path, c)
		}
	}

	if c, b := e.do(t, "POST", "/api/room-files", map[string]string{"room": "team", "mode": "keep"}, nil); c != 400 {
		t.Errorf("room-files without the page's Origin: %d %s", c, b)
	}
	if rf, _ := e.s.RoomFiles(e.ctx, "team", ""); rf.Mode != store.FilesCarry {
		t.Errorf("a refused request changed the setting to %s", rf.Mode)
	}
}

func TestThePageListsASendWithFilesWithEveryTermAndApprovesIt(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	body := "line one\nline two\n"
	q := e.sendFile(t, alice, "build.log", body)
	if q.Kind != store.RequestSendFiles || q.Agent != alice || q.RoomLabel != "team" || q.TextLine != "the log" ||
		len(q.To) != 1 || q.To[0] != node.Everyone || q.Members != 1 || len(q.Terms) != 96 || len(q.Files) != 1 || q.Created == "" {
		t.Fatalf("request = %+v", q)
	}
	if f := q.Files[0]; !filepath.IsAbs(f.Path) || !strings.HasSuffix(f.Path, "build.log") || f.Name != "build.log" ||
		f.Size != int64(len(body)) || f.SHA384 != shaOf(body) {
		t.Fatalf("request file = %+v", f)
	}
	msg := e.approve(t, q)
	if st := e.state(t); len(st.Requests) != 0 {
		t.Fatalf("a decided request is still listed: %+v", st.Requests)
	}
	_, hb := e.do(t, "GET", "/api/history?room=team", nil, nil)
	var h struct{ Entries []localapi.Entry }
	if err := json.Unmarshal(hb, &h); err != nil || len(h.Entries) != 1 || h.Entries[0].ID != msg || len(h.Entries[0].Files) != 1 {
		t.Fatalf("history: %v %s", err, hb)
	}
	if f := h.Entries[0].Files[0]; f.Name != "build.log" || f.Size != int64(len(body)) || f.SHA384 != shaOf(body) || f.State != node.FileStateHere {
		t.Fatalf("history file = %+v", f)
	}

	js := pageSource(t)
	for _, want := range []string{`r.kind === "send_files"`, "everyone in the room (", "the author of message ",
		"the replacement keeps its recipients and has only the files listed here", "r.body", "reply_author", "terms: r.terms", "kept from the message replaced", "r.terms", "f.path", "f.sha384",
		"declined unless approved"} {
		if !strings.Contains(js, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

func TestTheFileRouteServesAHereFileAsAnAttachmentWithItsExactBytes(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	body := "<html><script>alert(1)</script>\x00\xff"
	msg := e.approve(t, e.sendFile(t, alice, "résumé page.html", body))
	e.shown(t)
	resp, b := e.get(t, fileURL("team", msg, shaOf(body)))
	if resp.StatusCode != 200 || string(b) != body {
		t.Fatalf("file: %d %q", resp.StatusCode, b)
	}
	for k, v := range map[string]string{
		"Content-Type":            "application/octet-stream",
		"Content-Disposition":     "attachment; filename*=UTF-8''r%C3%A9sum%C3%A9%20page.html",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Content-Length":          strconv.Itoa(len(body)),
	} {
		if got := resp.Header.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}

	if resp, b := e.get(t, fileURL("", "", shaOf(body))); resp.StatusCode != 200 || string(b) != body {
		t.Fatalf("by hash: %d %q", resp.StatusCode, b)
	}

	res, err := e.s.Fetch(e.ctx, e.s.HumanID(), "team", shaOf(body), msg, 0)
	if err != nil || res.State != node.FetchHere {
		t.Fatalf("fetch: %+v %v", res, err)
	}
	if err := os.WriteFile(res.Path, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if resp, b := e.get(t, fileURL("team", msg, shaOf(body))); resp.StatusCode != 200 || string(b) != body {
		t.Fatalf("after an earlier copy was changed: %d %q", resp.StatusCode, b)
	}

	e.web.fileHook = func(stage, path string) {
		if stage == "fetched" {
			_ = os.WriteFile(path, []byte("tampered"), 0o600)
		}
	}
	if resp, b := e.get(t, fileURL("team", msg, shaOf(body))); resp.StatusCode != 404 || bytes.Contains(b, []byte("tampered")) ||
		resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("a changed copy: %d %s", resp.StatusCode, b)
	}
}

func TestADownloadRacedWithAChangeServesOnlyVerifiedBytes(t *testing.T) {
	e, alice := setupFiles(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	for _, stage := range []string{"opened", "verified"} {
		body := "the verified bytes of " + stage
		evil := strings.ToUpper(body)
		msg := e.approve(t, e.sendFile(t, alice, stage+".txt", body))
		e.shown(t)
		e.web.fileHook = func(s, path string) {
			if s != stage {
				return
			}
			f, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				t.Errorf("%s: %v", stage, err)
				return
			}
			_, _ = f.WriteAt([]byte(evil), 0)
			f.Close()
		}
		resp, b := e.get(t, fileURL("team", msg, shaOf(body)))
		switch {
		case bytes.Contains(b, []byte(evil)):
			t.Errorf("changed at %s: served the changed bytes", stage)
		case stage == "opened" && resp.StatusCode != 404:
			t.Errorf("changed after the open: %d %s", resp.StatusCode, b)
		case stage == "verified" && (resp.StatusCode != 200 || string(b) != body):
			t.Errorf("changed after the check: %d %q", resp.StatusCode, b)
		}
		if left, _ := os.ReadDir(tmp); len(left) != 0 {
			t.Errorf("changed at %s: %d files in the system's temporary directory", stage, len(left))
		}
		if left := e.snapshots(t); len(left) != 0 {
			t.Errorf("changed at %s: snapshots left %v", stage, left)
		}
	}
}

func TestTheFileRouteDoesNotServeAFileThatIsNotHere(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	body := "old bytes"
	msg := e.approve(t, e.sendFile(t, alice, "a.txt", body))
	e.shown(t)

	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Replaces: msg, Text: "no file now"}); err != nil {
		t.Fatal(err)
	}
	resp, b := e.get(t, fileURL("team", msg, shaOf(body)))
	var fr localapi.FetchResp
	if resp.StatusCode != 409 || resp.Header.Get("Content-Type") != "application/json" || json.Unmarshal(b, &fr) != nil ||
		fr.State != node.FetchGone || fr.Path != "" || bytes.Contains(b, []byte(body)) {
		t.Fatalf("a replaced file: %d %s", resp.StatusCode, b)
	}
	if resp, b := e.get(t, fileURL("team", msg, shaOf("never sent"))); resp.StatusCode != 400 || resp.Header.Get("Content-Disposition") != "" {
		t.Fatalf("a file no message lists: %d %s", resp.StatusCode, b)
	}
	if resp, _ := e.get(t, fileURL("team", msg, "nothex")); resp.StatusCode != 400 {
		t.Fatalf("a bad hash: %d", resp.StatusCode)
	}

	unseen := "never shown"
	msg2 := e.approve(t, e.sendFile(t, alice, "b.txt", unseen))
	if resp, b := e.get(t, fileURL("team", msg2, shaOf(unseen))); resp.StatusCode != 400 ||
		!strings.Contains(string(b), "read it first") || bytes.Contains(b, []byte(unseen)) {
		t.Fatalf("a file never shown: %d %s", resp.StatusCode, b)
	}
	e.shown(t)
	if resp, b := e.get(t, fileURL("team", msg2, shaOf(unseen))); resp.StatusCode != 200 || string(b) != unseen {
		t.Fatalf("the same file once shown: %d %q", resp.StatusCode, b)
	}
}

func TestThePageApprovesASendWithFilesOnlyWithTheTermsItShowed(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	q := e.sendFile(t, alice, "a.txt", "abc")
	if q.Body != "the log\nmore" {
		t.Fatalf("body = %q", q.Body)
	}
	for _, terms := range []string{"", strings.Repeat("0", 96)} {
		if c, b := e.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": q.Text, "terms": terms}, origin); c != 400 {
			t.Fatalf("terms %q: %d %s", terms, c, b)
		}
	}
	if st := e.state(t); len(st.Requests) != 1 {
		t.Fatalf("a refused approval decided the request: %+v", st.Requests)
	}
	e.approve(t, q)
}

func TestThePageReadsAndSetsTheRoomsFilesSetting(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	team := func() *localapi.RoomFiles {
		for _, r := range e.state(t).Status.Rooms {
			if r.Label == "team" {
				return r.Files
			}
		}
		return nil
	}
	if f := team(); f == nil || f.Mode != store.FilesCarry || f.Budget <= 0 || f.Held != 0 {
		t.Fatalf("state files = %+v", f)
	}
	c, b := e.do(t, "POST", "/api/room-files", map[string]string{"room": "team", "mode": "keep"}, origin)
	var rf localapi.RoomFiles
	if c != 200 || json.Unmarshal(b, &rf) != nil || rf.Mode != store.FilesKeep || rf.Budget <= 0 {
		t.Fatalf("set keep: %d %s", c, b)
	}
	if c, b := e.do(t, "POST", "/api/room-files", map[string]string{"room": "team"}, origin); c != 200 || !strings.Contains(string(b), `"mode":"keep"`) {
		t.Fatalf("read: %d %s", c, b)
	}

	e.sendFile(t, alice, "a.txt", "abc")
	if f := team(); f == nil || f.Mode != store.FilesKeep || f.Held != 3 {
		t.Fatalf("state files after a send = %+v", f)
	}
	if c, _ := e.do(t, "POST", "/api/room-files", map[string]string{"room": "team", "mode": "always"}, origin); c != 400 {
		t.Fatalf("a bad mode: %d", c)
	}
	if c, _ := e.do(t, "POST", "/api/room-files", map[string]string{"room": "nowhere", "mode": "off"}, origin); c != 400 {
		t.Fatalf("an unknown room: %d", c)
	}
}

func TestADownloadNameIsSanitisedAndPercentEncoded(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"report.txt":             "report.txt",
		`a"b'c.txt`:              "a_b_c.txt",
		"../../etc/passwd":       "_.._etc_passwd",
		`dir\file:x`:             "dir_file_x",
		"line\nbreak\x00.txt":    "line_break_.txt",
		"report\u202etxt.exe":    "report_txt.exe",
		" .hidden. ":             "hidden",
		"":                       "file",
		"...":                    "file",
		"bad\xffbyte":            "bad_byte",
		strings.Repeat("é", 150): strings.Repeat("é", 100),
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := percentName("a b;é\"%.txt"); got != "a%20b%3B%C3%A9%22%25.txt" {
		t.Errorf("percentName = %q", got)
	}
}
