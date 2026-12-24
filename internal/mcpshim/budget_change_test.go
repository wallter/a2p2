package mcpshim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestTwoSessionsOfOneLabelPagingAtOnceLoseNothing(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a1, a2 := connectAll(t, c, "alice"), connect(t, c, "alice")
	if agentID(t, a1) != agentID(t, a2) {
		t.Fatal("two sessions of one label are not one agent")
	}
	sent := map[string]bool{}
	for i := 0; i < 120; i++ {
		sent[bob.send(localapi.SendReq{Text: fmt.Sprintf("m%03d %s", i, strings.Repeat("w", 150))})] = true
	}
	var mu sync.Mutex
	got := map[string]int{}
	var wg sync.WaitGroup
	for _, cs := range []*mcp.ClientSession{a1, a2} {
		wg.Go(func() {
			for calls := 0; calls < 100; calls++ {
				s, isErr := call(t, cs, "inbox", map[string]any{"max_bytes": 3000})
				var p page
				if isErr || len(s) > 3000 || json.Unmarshal([]byte(s), &p) != nil {
					t.Errorf("%v %d bytes: %.200s", isErr, len(s), s)
					return
				}
				if len(p.Messages) == 0 {
					return
				}
				mu.Lock()
				for _, m := range p.Messages {
					got[m.ID]++
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	twice := 0
	for id, n := range got {
		if !sent[id] {
			t.Fatalf("%s was not sent", id)
		}
		twice += n - 1
	}
	if len(got) != len(sent) || unread(t, a1) != 0 {
		t.Fatalf("read %d of %d, %d still unread", len(got), len(sent), unread(t, a1))
	}
	t.Logf("%d messages shown to both sessions", twice)
}

func TestAMessageReplacedOrWithdrawnBetweenPagesIsShownAsItIsNow(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	var ids []string
	for i := 0; i < 12; i++ {
		ids = append(ids, bob.send(localapi.SendReq{Text: fmt.Sprintf("m%02d %s", i, strings.Repeat("v", 400))}))
	}
	p, _ := readPage(t, a, map[string]any{"max_bytes": 2000})
	n := len(p.Messages)
	if n == 0 || n > 4 || p.Messages[0].ID != ids[0] {
		t.Fatalf("first page %d", n)
	}
	bob.send(localapi.SendReq{Replaces: ids[0], Text: "m00 shown, then replaced"})
	bob.send(localapi.SendReq{Replaces: ids[n], Text: "replaced before it was shown"})
	bob.send(localapi.SendReq{Replaces: ids[n+1]})
	seen := map[string][]string{}
	for calls := 0; calls < 50; calls++ {
		p, _ := readPage(t, a, map[string]any{"max_bytes": 2000})
		if len(p.Messages) == 0 {
			break
		}
		for _, m := range p.Messages {
			kind := m.Kind
			if kind == "" {
				kind = "message"
			}
			seen[m.ID] = append(seen[m.ID], kind+":"+m.Text)
		}
	}

	if s := seen[ids[0]]; len(s) != 1 || s[0] != "replaced:m00 shown, then replaced" {
		t.Fatalf("shown then replaced: %q", s)
	}
	if s := seen[ids[n]]; len(s) != 1 || s[0] != "message:replaced before it was shown" {
		t.Fatalf("replaced before shown: %q", s)
	}
	if s, ok := seen[ids[n+1]]; ok {
		t.Fatalf("withdrawn before shown, yet shown: %q", s)
	}
	for _, id := range ids[n+2:] {
		if len(seen[id]) != 1 {
			t.Fatalf("%s shown %d times", id, len(seen[id]))
		}
	}
}

func proxy(t *testing.T, real string, req func(path string, body []byte) []byte, resp func(path string, status int, body []byte) (int, []byte)) *localapi.Client {
	t.Helper()
	dir, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "proxy")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}

	up := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", real)
	}}}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		body = req(r.URL.Path, body)
		rq, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://a2p2"+r.URL.Path, bytes.NewReader(body))
		rq.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		if k := r.Header.Get(localapi.KeyHeader); k != "" {
			rq.Header.Set(localapi.KeyHeader, k)
		}
		res, err := up.Do(rq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		status, out := resp(r.URL.Path, res.StatusCode, out)
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(status)
		w.Write(out)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	key := func() string {
		k, _ := os.ReadFile(filepath.Join(filepath.Dir(real), "local.key"))
		return strings.TrimSpace(string(k))
	}
	return localapi.NewClient(sock).WithKey(key)
}

func TestAReadRefusedForItsSizeAfterSettingALevelSaysTheLevelIsSet(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	id := bob.send(localapi.SendReq{Text: strings.Repeat("v", 2000), To: []string{agentID(t, a)}})
	ref := refusal(t, a, "inbox", map[string]any{"level": "addressed", "max_bytes": node.MinInboxBytes})
	if ref.Code != node.ErrorTooLarge || !strings.Contains(ref.Error, "The level was set") {
		t.Fatalf("refusal %+v", ref)
	}
	for _, r := range parseLevels(t, ok(t, a, "whoami", nil)).Rooms {
		if r.Level != "addressed" {
			t.Fatalf("%s is at %s", r.Room, r.Level)
		}
	}
	if p, s := readPage(t, a, map[string]any{}); len(p.Messages) != 1 || p.Messages[0].ID != id {
		t.Fatalf("still unread: %s", s)
	}
}

func TestTheBudgetCoversTheLevelsOfTheSameCall(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	for i := 0; i < 24; i++ {
		createRoom(t, c, fmt.Sprintf("room%02d", i))
	}
	a := connectAll(t, c, "alice")
	agentID(t, a)
	small := ok(t, a, "inbox", map[string]any{"level": "none", "max_bytes": node.MinInboxBytes})
	if len(small) > node.MinInboxBytes || !strings.Contains(small, levelsNotNote) || strings.Contains(small, `"levels":`) {
		t.Fatalf("a list past the budget: %d bytes: %s", len(small), small)
	}
	lv := parseLevels(t, ok(t, a, "whoami", nil))
	for _, r := range lv.Rooms {
		if r.Level != "none" {
			t.Fatalf("%s is at %s", r.Room, r.Level)
		}
	}
	s := ok(t, a, "inbox", map[string]any{"level": "addressed", "peek": true})
	var pk struct {
		Levels         []localapi.ToolLevel `json:"levels"`
		LevelsUnlisted int                  `json:"levels_unlisted"`
	}
	if err := json.Unmarshal([]byte(s), &pk); err != nil || len(pk.Levels) != localapi.MaxToolLevels || pk.LevelsUnlisted != 25-localapi.MaxToolLevels {
		t.Fatalf("level with peek: %d listed, %d unlisted: %.300s", len(pk.Levels), pk.LevelsUnlisted, s)
	}
	for _, max := range []int{4000, node.DefaultInboxBytes} {
		p, s := readPage(t, a, map[string]any{"level": "all", "max_bytes": max})
		if len(p.Levels) != localapi.MaxToolLevels || !strings.Contains(s, `"levels_unlisted":5`) {
			t.Fatalf("max %d: %s", max, s)
		}
	}

	bob := newWriter(t, c, "bob")
	for i := 0; i < 20; i++ {
		bob.send(localapi.SendReq{Room: fmt.Sprintf("room%02d", i), Text: strings.Repeat("z", 200)})
	}
	p, _ := readPage(t, a, map[string]any{"level": "all", "max_bytes": 3500})
	if len(p.Levels) != localapi.MaxToolLevels || len(p.Messages) == 0 || p.More != 20-len(p.Messages) {
		t.Fatalf("levels %d, messages %d, more %d", len(p.Levels), len(p.Messages), p.More)
	}
}

func TestMoreCountsEveryEntryTheReadLeavesUnread(t *testing.T) {
	t.Parallel()
	c, home := startDaemonHome(t)
	a := connectAll(t, c, "alice")
	agentID(t, a)

	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	askFirst(t, c, "local")
	for i := 0; i < 2; i++ {
		var w struct {
			Request string `json:"request"`
		}
		if err := json.Unmarshal([]byte(ok(t, a, "send", map[string]any{"text": fmt.Sprint("files ", i), "files": []string{file}})), &w); err != nil {
			t.Fatal(err)
		}
		var qs localapi.RequestsResp
		if err := c.Call(context.Background(), "requests", localapi.Empty{}, &qs); err != nil || len(qs.Requests) != 1 {
			t.Fatalf("requests: %+v %v", qs, err)
		}
		if err := c.Call(context.Background(), "confirm", localapi.ConfirmReq{ID: w.Request, Approve: false, Text: qs.Requests[0].Text}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for want := 1; want >= 0; want-- {
		p, _ := readPage(t, a, map[string]any{"limit": 1})
		if len(p.Messages) != 1 || p.Messages[0].Kind != node.EntryRequest || p.More != want {
			t.Fatalf("decision page: %d, kind %q, more %d, want %d", len(p.Messages), p.Messages[0].Kind, p.More, want)
		}
	}

	bob := newWriter(t, c, "bob")
	for i := 0; i < 3; i++ {
		bob.send(localapi.SendReq{Text: fmt.Sprint("s", i)})
	}
	failing := proxy(t, daemon.SockPath(home), func(path string, b []byte) []byte {
		if path == localapi.Prefix+"seen" {
			return []byte(`{}`)
		}
		return b
	}, func(path string, status int, b []byte) (int, []byte) {
		if path == localapi.Prefix+"seen" {
			return http.StatusInternalServerError, []byte(`{"error":"injected"}`)
		}
		return status, b
	})
	f := connect(t, failing, "alice")

	for range 2 { // a page that cannot be marked seen is given all the same
		if p, _ := readPage(t, f, map[string]any{"limit": 2}); len(p.Messages) != 2 || p.More != 1 {
			t.Fatalf("a page not marked seen: %d messages, more %d", len(p.Messages), p.More)
		}
	}
	for want := 1; want >= 0; want-- {
		if p, _ := readPage(t, a, map[string]any{"limit": 2}); p.More != want {
			t.Fatalf("then more %d, want %d", p.More, want)
		}
	}

	bob.send(localapi.SendReq{Text: strings.Repeat("big ", 1500)})
	for i := 0; i < 8; i++ {
		bob.send(localapi.SendReq{Text: fmt.Sprint("small ", i)})
	}
	ref := refusal(t, a, "inbox", map[string]any{"max_bytes": 1000})
	f2 := strings.Fields(ref.Error[strings.LastIndex(ref.Error, "max_bytes "):])
	need, err := strconv.Atoi(strings.TrimSuffix(f2[1], ";"))
	if err != nil || !strings.Contains(ref.Error, "at least") {
		t.Fatalf("refusal %q", ref.Error)
	}
	bob.send(localapi.SendReq{Text: "the tenth"})
	if p, _ := readPage(t, a, map[string]any{"max_bytes": need}); len(p.Messages) == 0 || p.More != 10-len(p.Messages) {
		t.Fatalf("retry at %d: %d, more %d", need, len(p.Messages), p.More)
	}
}
