package peer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// mustLinkErr fails unless err is a link transport failure (never data,
// never a refusal).
func mustLinkErr(t *testing.T, what string, err error) {
	t.Helper()
	var pe *node.PullError
	if errors.As(err, &pe) {
		t.Fatalf("%s: became a refusal %d %s; want a transport failure", what, pe.Status, pe.Code)
	}
	if !IsILinkTransportFailure(err) {
		t.Fatalf("%s: err = %v; want a link transport failure", what, err)
	}
}

// readReqHead reads a request's envelope head in a hook, for its AUTH.
func readReqHead(t *testing.T, r *http.Request) (core.ILinkRequestAuth, []byte) {
	t.Helper()
	head, err := core.ReadILinkHead(bufio.NewReaderSize(r.Body, 16<<10))
	if err != nil {
		t.Errorf("hook: head: %v", err)
		return core.ILinkRequestAuth{}, nil
	}
	a, _ := core.ParseILinkRequestAuth(head.Auth)
	return a, head.Auth
}

// A pull through a link URL: a hello first, then the signed request; the
// answer is the pinned route's response, and the requester is the node
// whose signature verified.
//
// Requirements: N1
func TestILinkPullThroughLinkURL(t *testing.T) {
	c, f, me := linkPair(t)
	var from atomic.Value
	f.pull = func(n string, q *node.PullRequest) fakeAnswer {
		from.Store(n)
		b, _ := json.Marshal(&node.PullResponse{V: node.PullVersion, Same: true, Log: node.PullLog{Heads: q.Log.Heads}})
		return fakeAnswer{st: 200, body: b}
	}
	resp, err := c.Pull(bgCtx, f.node, f.url, opening())
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Same || from.Load() != me.NodeID() {
		t.Fatalf("resp %+v from %v", resp, from.Load())
	}
	heads := f.allHeads()
	if len(heads) != 2 || heads[0].Route != core.ILinkHello || heads[1].Route != core.ILinkPull || heads[1].Key != "" {
		t.Fatalf("requests %+v; want a hello then a pull without key", heads)
	}
	// A second pull reuses the run: no second hello.
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	if f.helloCount() != 1 {
		t.Fatalf("%d hellos", f.helloCount())
	}
}

// Through a person-named HTTP proxy (L5's dialer), a pull, a file get, a
// file put and a join all reach the link URL; the proxy, like the
// network's inspector, sees the bodies, and nothing it saw is a secret.
//
// Requirements: N1
func TestILinkPullJoinAndFilesThroughProxyDialer(t *testing.T) {
	c, f, _ := linkPair(t)
	fs := newFileStore(bytes.Repeat([]byte("x"), 3<<20/2))
	f.file = fs.serve
	px := startProxy(t, &testProxy{})
	c.Proxy = mustProxy(t, px, "", "")
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	got := getAll(t, c, f, fs)
	if !bytes.Equal(got, fs.data) {
		t.Fatal("file fetched through the proxy differs")
	}
	st, have, err := c.PutFile(bgCtx, f.node, f.url, fs.put(), bytes.NewReader(fs.data))
	if err != nil || st != 200 || have != int64(len(fs.data)) {
		t.Fatalf("put: %d %d %v", st, have, err)
	}
	if _, err := c.Join(bgCtx, f.url, f.node, func(string) error { return nil }, []byte(`{"v":3}`)); err != nil {
		t.Fatal(err)
	}
	targets, up, _ := px.seen()
	if len(targets) == 0 || !strings.HasPrefix(f.url, "http://"+targets[0]) {
		t.Fatalf("proxy targets %v, url %s", targets, f.url)
	}
	if !bytes.Contains(up, []byte(`"r":"join"`)) {
		t.Fatal("the proxy did not see the join request: it was not dialled through it")
	}
}

// fileStore is a fake receiver and holder of one file.
type fileStore struct {
	mu   sync.Mutex
	data []byte
	sha  string
	got  []byte // what puts stored
	puts []core.ILinkFileParams
	gets []core.ILinkFileParams
	// edit may change a get's answer.
	edit func(p core.ILinkFileParams, a *fakeAnswer)
	// dropAck, if set, is called with each put; true: the answer is lost.
}

func newFileStore(data []byte) *fileStore {
	h := sha512.Sum384(data)
	return &fileStore{data: data, sha: hex.EncodeToString(h[:])}
}

func (s *fileStore) put() node.FilePut {
	return node.FilePut{Room: tRoom, Msg: tMsg, SHA384: s.sha, Offset: 0, Length: int64(len(s.data)), Total: int64(len(s.data))}
}

var tMsg = strings.Repeat("7", core.IDHexLen)

func (s *fileStore) serve(_ string, p core.ILinkFileParams, chunk []byte) fakeAnswer {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Op == core.ILinkPut {
		s.puts = append(s.puts, p)
		switch {
		case p.Offset == 0:
			s.got = append([]byte(nil), chunk...) // 0 restarts the part
		case p.Offset == int64(len(s.got)):
			s.got = append(s.got, chunk...)
		default:
			return fakeAnswer{st: 416, body: []byte(`{"error":"range"}`)}
		}
		b, _ := core.ILinkFileAnswer{Have: int64(len(s.got))}.Encode(core.ILinkPut, 200)
		return fakeAnswer{st: 200, body: b}
	}
	s.gets = append(s.gets, p)
	total := int64(len(s.data))
	n := min(total-p.Offset, core.ILinkChunkMax)
	st := 206
	if p.Offset == 0 && n == total {
		st = 200
	}
	b, _ := core.ILinkFileAnswer{Total: total, Offset: p.Offset}.Encode(core.ILinkGet, st)
	a := fakeAnswer{st: st, body: b, chunk: s.data[p.Offset : p.Offset+n]}
	if s.edit != nil {
		s.edit(p, &a)
	}
	return a
}

// getAll fetches the whole file the way node.Files does: a request per
// answer, from the next offset.
func getAll(t *testing.T, c *ILinkClient, f *fakeILink, s *fileStore) []byte {
	t.Helper()
	var out []byte
	for int64(len(out)) < int64(len(s.data)) {
		rep, err := c.GetFile(bgCtx, f.node, f.url, node.FileGet{Room: tRoom, Msg: tMsg, SHA384: s.sha, Offset: int64(len(out))})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Status != 200 && rep.Status != 206 || rep.Offset != int64(len(out)) || rep.Total != int64(len(s.data)) {
			t.Fatalf("reply %+v", rep)
		}
		b, _ := io.ReadAll(rep.Body)
		rep.Body.Close()
		if int64(len(b)) != rep.Length {
			t.Fatalf("length %d, body %d", rep.Length, len(b))
		}
		out = append(out, b...)
	}
	return out
}

// An 8 MiB upload and download (one node chunk each way) become 1 MiB
// link requests.
//
// Requirements: N1
func TestILinkFileSplitIntoMegabyteRequests(t *testing.T) {
	c, f, _ := linkPair(t)
	fs := newFileStore(bytes.Repeat([]byte("abcdefgh"), 1<<20))
	f.file = fs.serve
	st, have, err := c.PutFile(bgCtx, f.node, f.url, fs.put(), bytes.NewReader(fs.data))
	if err != nil || st != 200 || have != 8<<20 {
		t.Fatalf("put: %d %d %v", st, have, err)
	}
	if !bytes.Equal(fs.got, fs.data) || len(fs.puts) != 8 {
		t.Fatalf("stored %d bytes in %d puts", len(fs.got), len(fs.puts))
	}
	for _, r := range f.requests() {
		if r.route == core.ILinkFile && len(r.chunk) > core.ILinkChunkMax {
			t.Fatalf("a link request carried %d bytes", len(r.chunk))
		}
	}
	if got := getAll(t, c, f, fs); !bytes.Equal(got, fs.data) || len(fs.gets) != 8 {
		t.Fatalf("fetched %d bytes in %d gets", len(got), len(fs.gets))
	}
}

// The range of a fetched chunk comes from signed fields only: an answer
// at another offset, a 200 that is not the whole file, or one that runs
// past its total is refused; Content-Range is not read.
//
// Requirements: N1
func TestILinkFileRangeFromSignedFields(t *testing.T) {
	c, f, _ := linkPair(t)
	fs := newFileStore(bytes.Repeat([]byte("y"), 3000))
	f.file = fs.serve
	f.after = func(_ string, h http.Header, env []byte) []byte {
		h.Set("Content-Range", "bytes 0-9/10")
		return env
	}
	q := node.FileGet{Room: tRoom, Msg: tMsg, SHA384: fs.sha, Offset: 1000}
	rep, err := c.GetFile(bgCtx, f.node, f.url, q)
	if err != nil || rep.Status != 206 || rep.Offset != 1000 || rep.Length != 2000 || rep.Total != 3000 {
		t.Fatalf("honest answer: %+v %v", rep, err)
	}
	rep.Body.Close()
	cases := map[string]func(p core.ILinkFileParams, a *fakeAnswer){
		"another offset": func(p core.ILinkFileParams, a *fakeAnswer) {
			a.body, _ = core.ILinkFileAnswer{Total: 3000, Offset: p.Offset - 1}.Encode(core.ILinkGet, 206)
			a.chunk = fs.data[p.Offset-1 : 3000]
		},
		"200 of a part": func(p core.ILinkFileParams, a *fakeAnswer) {
			a.st = 200
			a.body, _ = core.ILinkFileAnswer{Total: 3000, Offset: 0}.Encode(core.ILinkGet, 206)
			a.chunk = fs.data[:10]
		},
		"past the total": func(p core.ILinkFileParams, a *fakeAnswer) {
			a.body, _ = core.ILinkFileAnswer{Total: 1500, Offset: p.Offset}.Encode(core.ILinkGet, 206)
		},
	}
	for name, edit := range cases {
		fs.edit = edit
		rep, err := c.GetFile(bgCtx, f.node, f.url, q)
		if rep != nil {
			t.Fatalf("%s: a reply %+v", name, rep)
		}
		mustLinkErr(t, name, err)
	}
}

// A changed chunk is refused before anything is handed to the node: the
// fetch fails as a transport failure (node.Files then asks another
// holder), never as bad bytes of the peer.
//
// Requirements: N1, T2
func TestILinkChunkCheckedBeforeKept(t *testing.T) {
	c, f, _ := linkPair(t)
	fs := newFileStore(bytes.Repeat([]byte("z"), 5000))
	f.file = fs.serve
	f.after = func(route string, _ http.Header, env []byte) []byte {
		if route == core.ILinkFile {
			env = bytes.Clone(env)
			env[len(env)-1] ^= 1 // the last byte of CHUNK
		}
		return env
	}
	rep, err := c.GetFile(bgCtx, f.node, f.url, node.FileGet{Room: tRoom, Msg: tMsg, SHA384: fs.sha})
	if rep != nil {
		t.Fatalf("reply %+v", rep)
	}
	mustLinkErr(t, "changed chunk", err)
}

// An upload whose acknowledgement is lost ends with an error and no
// guessed have; the next upload starts at offset 0, which the receiver
// accepts, and completes.
//
// Requirements: N1
func TestILinkUploadLostAckRestartsAtZero(t *testing.T) {
	c, f, _ := linkPair(t)
	fs := newFileStore(bytes.Repeat([]byte("q"), 5<<20/2))
	f.file = fs.serve
	var puts atomic.Int32
	f.after = func(route string, _ http.Header, env []byte) []byte {
		if route == core.ILinkFile && puts.Add(1) == 2 {
			return env[:len(env)/2] // the answer to the second chunk is cut
		}
		return env
	}
	st, have, err := c.PutFile(bgCtx, f.node, f.url, fs.put(), bytes.NewReader(fs.data))
	if err == nil || have != 0 {
		t.Fatalf("lost ack: %d %d %v", st, have, err)
	}
	mustLinkErr(t, "lost ack", err)
	before := len(fs.puts)
	st, have, err = c.PutFile(bgCtx, f.node, f.url, fs.put(), bytes.NewReader(fs.data))
	if err != nil || st != 200 || have != int64(len(fs.data)) {
		t.Fatalf("restart: %d %d %v", st, have, err)
	}
	if fs.puts[before].Offset != 0 || !bytes.Equal(fs.got, fs.data) {
		t.Fatalf("restart began at %d", fs.puts[before].Offset)
	}
}

// A join through a link URL: a hello whose key must hash to the admin's
// node id; check is called with it before any body is sent; the server
// receives the key the request's signature proved.
//
// Requirements: T2, T3
func TestILinkJoinThroughLinkURL(t *testing.T) {
	c, f, me := linkPair(t)
	var got atomic.Value
	f.join = func(k *core.PublicKey, body []byte) fakeAnswer {
		got.Store(k.NodeID())
		return fakeAnswer{st: 200, body: []byte(`{"ok":true}`)}
	}
	wrong := errors.New("wrong key")
	_, err := c.Join(bgCtx, f.url, f.node, func(s string) error { return wrong }, []byte(`{"v":3}`))
	if !errors.Is(err, wrong) || len(f.requests()) != 0 {
		t.Fatalf("a refused check sent %d requests (%v)", len(f.requests()), err)
	}
	var checked string
	rp, err := c.Join(bgCtx, f.url, f.node, func(s string) error { checked = s; return nil }, []byte(`{"v":3}`))
	if err != nil || rp.Status != 200 || string(rp.Body) != `{"ok":true}` {
		t.Fatalf("join: %+v %v", rp, err)
	}
	if checked != f.node || got.Load() != me.NodeID() {
		t.Fatalf("checked %s, server saw %v", checked, got.Load())
	}
	// A URL that reaches another machine: the hello's key does not hash
	// to the node asked for, and nothing is sent.
	other := newFakeILink(t)
	_, err = c.Join(bgCtx, other.url, f.node, func(string) error { return nil }, []byte(`{"v":3}`))
	if err == nil || len(other.requests()) != 0 {
		t.Fatalf("join to another machine: %v, %d requests", err, len(other.requests()))
	}
}

// An in-process proxy that reads the join request (the link is
// inspectable) and races its own: the captured request replayed is
// refused, and signing the captured body with its own key makes it the
// joiner, which the invite's proof (bound to the joiner's node id, D78)
// does not name.
//
// Requirements: T2, T3
func TestILinkJoinThroughReadingProxyCannotBeStolen(t *testing.T) {
	c, f, me := linkPair(t)
	var accepted []string
	var mu sync.Mutex
	f.join = func(k *core.PublicKey, body []byte) fakeAnswer {
		var q struct {
			Proof string `json:"proof"`
		}
		_ = json.Unmarshal(body, &q)
		if q.Proof != k.NodeID() { // the proof is bound to the joiner's node id
			return fakeAnswer{st: 403, body: []byte(`{"error":"not_allowed"}`)}
		}
		mu.Lock()
		accepted = append(accepted, k.NodeID())
		mu.Unlock()
		return fakeAnswer{st: 200, body: []byte(`{}`)}
	}
	var captured []byte
	var capPath string
	rp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/join") {
			captured, capPath = b, r.URL.Path
		}
		resp, err := http.Post(f.url+r.URL.Path, "application/json", bytes.NewReader(b))
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Length", resp.Header.Get("Content-Length"))
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer rp.Close()
	body := []byte(`{"v":3,"proof":"` + me.NodeID() + `"}`)
	if r, err := c.Join(bgCtx, rp.URL, f.node, func(string) error { return nil }, body); err != nil || r.Status != 200 {
		t.Fatalf("honest join: %+v %v", r, err)
	}
	// The proxy replays what it read.
	resp, err := http.Post(f.url+capPath, "application/json", bytes.NewReader(captured))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 401 || !bytes.Contains(b, []byte("replay")) {
		t.Fatalf("replay: %d %s", resp.StatusCode, b)
	}
	// It signs the captured body as itself.
	thief := NewILinkClient(newID(t))
	defer thief.Close()
	r2, err := thief.Join(bgCtx, f.url, f.node, func(string) error { return nil }, body)
	if err != nil || r2.Status != 403 {
		t.Fatalf("stolen join: %+v %v", r2, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(accepted) != 1 || accepted[0] != me.NodeID() {
		t.Fatalf("accepted %v", accepted)
	}
}

// Answers whose signature, key or hashes do not hold are never data: a
// changed BODY, an answer signed by another key, and an answer signed
// for the request by another node are each a transport failure.
//
// Requirements: N1, T2
func TestILinkResponseForgedIgnored(t *testing.T) {
	c, f, _ := linkPair(t)
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	impostor := newID(t)
	cases := map[string]func(env []byte) []byte{
		"changed body": func(env []byte) []byte {
			return bytes.Replace(bytes.Clone(env), []byte(`"same":true`), []byte(`"same":fals`), 1)
		},
		"changed auth": func(env []byte) []byte {
			return bytes.Replace(bytes.Clone(env), []byte(`"st":200`), []byte(`"st":201`), 1)
		},
		"another key": func(env []byte) []byte {
			head, _ := core.ReadILinkHead(bufio.NewReader(bytes.NewReader(env)))
			sig, _ := core.SignILinkResponse(impostor.Key, head.Auth)
			var b bytes.Buffer
			_ = core.WriteILinkHead(&b, head.Auth, sig)
			return append(b.Bytes(), env[b.Len():]...)
		},
	}
	for name, mangle := range cases {
		f.after = func(route string, _ http.Header, env []byte) []byte {
			if route == core.ILinkPull {
				return mangle(env)
			}
			return env
		}
		_, err := c.Pull(bgCtx, f.node, f.url, opening())
		mustLinkErr(t, name, err)
	}
}

// A signed answer to an earlier request, replayed to a new one, does not
// answer it (rh): a transport failure.
//
// Requirements: N1, T2
func TestILinkResponseReplayedToNewRequestIgnored(t *testing.T) {
	c, f, _ := linkPair(t)
	var old []byte
	f.after = func(route string, _ http.Header, env []byte) []byte {
		if route != core.ILinkPull {
			return env
		}
		if old == nil {
			old = env
			return env
		}
		return old
	}
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	_, err := c.Pull(bgCtx, f.node, f.url, opening())
	mustLinkErr(t, "replayed answer", err)
}

// An answer signed for this request but naming another run than the one
// the attempt named is refused; only a hello may bring a new run.
//
// Requirements: N1, T2
func TestILinkAnswerWithOtherRunRefused(t *testing.T) {
	c, f, _ := linkPair(t)
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	f.answerRun = strings.Repeat("e", 32)
	_, err := c.Pull(bgCtx, f.node, f.url, opening())
	mustLinkErr(t, "other run", err)
	if !strings.Contains(err.Error(), "another run") {
		t.Fatalf("err = %v", err)
	}
}

// What an intermediary answers on its own is a failed dial, never a
// refusal and never `same`: a 403 page, a 200 HTML page, an unsigned
// `same`, an unsigned 413 (no shrinking), an unsigned 429 or 503 with
// Retry-After.
//
// Requirements: N1
func TestILinkUnsignedErrorPageCountsAsFailedDial(t *testing.T) {
	c, f, _ := linkPair(t)
	pages := []struct {
		name, ctype string
		st          int
		body        string
	}{
		{"403 page", "text/html", 403, "<html>blocked by policy</html>"},
		{"200 html", "text/html", 200, "<html>login</html>"},
		{"unsigned same", "application/json", 200, `{"v":3,"same":true,"log":{"heads":[]}}`},
		{"unsigned 413", "application/json", 413, `{"error":"too_large"}`},
		{"unsigned 401 replay", "application/json", 401, `{"error":"replay"}`},
		{"unsigned 401 other", "text/plain", 401, `{"error":"unknown_key"` + strings.Repeat(" ", 300)},
	}
	for _, p := range pages {
		f.before = func(w http.ResponseWriter, r *http.Request, route string) bool {
			if route != core.ILinkPull {
				return false
			}
			w.Header().Set("Content-Type", p.ctype)
			w.WriteHeader(p.st)
			_, _ = w.Write([]byte(p.body))
			return true
		}
		_, err := c.Pull(bgCtx, f.node, f.url, opening())
		mustLinkErr(t, p.name, err)
	}
}

// An unsigned 413 is a transport failure (no shrinking, no probing); a
// signed 413 is the pull refusal of PROTOCOL 4.5, which halves the offer.
//
// Requirements: N1
func TestILinkUnsigned413IsTransportFailure(t *testing.T) {
	c, f, _ := linkPair(t)
	var pulls atomic.Int32
	f.before = func(w http.ResponseWriter, r *http.Request, route string) bool {
		if route == core.ILinkPull {
			pulls.Add(1)
			unsigned(w, http.StatusRequestEntityTooLarge, "too_large")
			return true
		}
		return false
	}
	_, err := c.Pull(bgCtx, f.node, f.url, opening())
	mustLinkErr(t, "unsigned 413", err)
	if n := pulls.Load(); n != 1 {
		t.Fatalf("%d pull requests; an unsigned 413 is not retried smaller", n)
	}
	f.before = nil
	f.pull = func(string, *node.PullRequest) fakeAnswer {
		e := &node.PullError{Status: 413, Code: node.CodeTooLarge}
		return fakeAnswer{st: 413, body: node.PullErrorBody(e)}
	}
	_, err = c.Pull(bgCtx, f.node, f.url, opening())
	var pe *node.PullError
	if !errors.As(err, &pe) || pe.Status != 413 {
		t.Fatalf("signed 413: %v", err)
	}
}

// HTTP Retry-After is never read: an unsigned 503 with it is a transport
// failure, and a signed 503 waits its signed ra, not the header.
//
// Requirements: N1
func TestILinkRetryAfterHeaderIgnored(t *testing.T) {
	c, f, _ := linkPair(t)
	f.before = func(w http.ResponseWriter, r *http.Request, route string) bool {
		if route == core.ILinkPull {
			w.Header().Set("Retry-After", "30")
			unsigned(w, http.StatusServiceUnavailable, "unavailable")
			return true
		}
		return false
	}
	_, err := c.Pull(bgCtx, f.node, f.url, opening())
	mustLinkErr(t, "unsigned 503", err)
	f.before = nil
	f.pull = func(string, *node.PullRequest) fakeAnswer {
		e := &node.PullError{Status: 503, Code: node.CodeUnavailable}
		return fakeAnswer{st: 503, body: node.PullErrorBody(e), ra: 7}
	}
	f.after = func(_ string, h http.Header, env []byte) []byte { h.Set("Retry-After", "99"); return env }
	_, err = c.Pull(bgCtx, f.node, f.url, opening())
	var pe *node.PullError
	if !errors.As(err, &pe) || pe.Status != 503 || pe.RetryAfter != 7*time.Second {
		t.Fatalf("signed 503: %+v", err)
	}
}

// Each unsigned answer of the table maps to its action: clock_skew and
// stale_run, a hello then one new attempt; unknown_key, one new attempt
// carrying key; anything else, a transport failure.
//
// Requirements: N1
func TestILinkUnsignedHintsMapToActions(t *testing.T) {
	defer setVar(&ilinkHelloEvery, 0)()
	t.Run("clock_skew", func(t *testing.T) {
		c, f, _ := linkPair(t)
		if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
			t.Fatal(err)
		}
		f.skew.Store(int64(10 * time.Minute)) // the server's clock steps
		if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
			t.Fatal(err)
		}
		if f.helloCount() != 2 {
			t.Fatalf("%d hellos", f.helloCount())
		}
		if off := c.snap(c.state(f.node, f.url)).offset; off < 9*time.Minute {
			t.Fatalf("offset %v", off)
		}
	})
	t.Run("stale_run", func(t *testing.T) {
		c, f, _ := linkPair(t)
		if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
			t.Fatal(err)
		}
		f.run = strings.Repeat("a", 32) // the server restarted
		if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
			t.Fatal(err)
		}
		if f.helloCount() != 2 || c.snap(c.state(f.node, f.url)).run != f.run {
			t.Fatalf("%d hellos", f.helloCount())
		}
	})
	t.Run("unknown_key", func(t *testing.T) {
		f := newFakeILink(t)
		c := NewILinkClient(newID(t)) // a node no log here names
		defer c.Close()
		if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
			t.Fatal(err)
		}
		h := f.allHeads()
		if len(h) != 3 || h[1].Key != "" || h[2].Key == "" {
			t.Fatalf("requests %+v; want hello, pull, pull with key", h)
		}
	})
}

func setVar[T any](p *T, v T) func() {
	old := *p
	*p = v
	return func() { *p = old }
}

// One recovery per logical call, whatever the order of hints: a second
// hint ends the call as a transport failure; there is at most one hello
// and at most two requests beyond the first, each charged.
//
// Requirements: N1
func TestILinkOneRecoveryPerCall(t *testing.T) {
	defer setVar(&ilinkHelloEvery, 0)()
	for _, order := range [][2]string{{hintUnknownKey, hintStaleRun}, {hintStaleRun, hintUnknownKey}, {hintClockSkew, hintClockSkew}} {
		t.Run(order[0]+"_then_"+order[1], func(t *testing.T) {
			c, f, _ := linkPair(t)
			if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
				t.Fatal(err)
			}
			hellos := f.helloCount()
			var n atomic.Int32
			f.before = func(w http.ResponseWriter, r *http.Request, route string) bool {
				if route != core.ILinkPull {
					return false
				}
				i := n.Add(1)
				if i <= 2 {
					unsigned(w, 401, order[i-1])
					return true
				}
				return false
			}
			var charged int
			body := mustBody(t, opening())
			_, err := c.call(bgCtx, f.node, f.url, core.ILinkPull, body, nil, false, func(context.Context) error {
				charged++
				return nil
			})
			mustLinkErr(t, "second hint", err)
			extraHellos := f.helloCount() - hellos
			sent := int(n.Load()) + extraHellos
			if extraHellos > 1 || sent > 3 || charged != sent-1 {
				t.Fatalf("hellos %d, requests %d, charged %d", extraHellos, sent, charged)
			}
		})
	}
}

// Every attempt has its own nonce, a retry included.
//
// Requirements: N1
func TestILinkRetryUsesNewNonce(t *testing.T) {
	defer setVar(&ilinkHelloEvery, 0)()
	c, f, _ := linkPair(t)
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	f.run = strings.Repeat("b", 32)
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, h := range f.allHeads() {
		if seen[h.Nonce] {
			t.Fatalf("nonce %s sent twice", h.Nonce)
		}
		seen[h.Nonce] = true
	}
	if len(seen) != 5 { // hello, pull, pull (stale_run), hello, pull
		t.Fatalf("%d requests", len(seen))
	}
}

// An answer that arrives after its attempt was abandoned is discarded:
// the call fails, and the next call takes only its own answer.
//
// Requirements: N1
func TestILinkLateAnswerDiscarded(t *testing.T) {
	c, f, _ := linkPair(t)
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var slow atomic.Bool
	slow.Store(true)
	f.pull = func(_ string, q *node.PullRequest) fakeAnswer {
		if slow.Swap(false) {
			<-release
		}
		b, _ := json.Marshal(&node.PullResponse{V: node.PullVersion, Same: true, Log: node.PullLog{Heads: q.Log.Heads}})
		return fakeAnswer{st: 200, body: b}
	}
	ctx, cancel := context.WithTimeout(bgCtx, 300*time.Millisecond)
	_, err := c.Pull(ctx, f.node, f.url, opening())
	cancel()
	if err == nil {
		t.Fatal("an abandoned attempt gave an answer")
	}
	close(release) // the late answer is written now, to nobody
	resp, err := c.Pull(bgCtx, f.node, f.url, opening())
	if err != nil || !resp.Same {
		t.Fatalf("next call: %+v %v", resp, err)
	}
}

// The client reads no byte of BODY before the answer's signature
// verified: a head with a bad signature fails at once while the server
// still holds the body back.
//
// Requirements: N1, T2
func TestILinkNoBodyReadBeforeResponseSignature(t *testing.T) {
	c, f, _ := linkPair(t)
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	impostor := newID(t)
	hold := make(chan struct{})
	defer close(hold)
	f.before = func(w http.ResponseWriter, r *http.Request, route string) bool {
		if route != core.ILinkPull {
			return false
		}
		a, raw := readReqHead(t, r)
		ra := core.ILinkResponseAuth{Route: route, Node: f.node, Aud: a.Node, ReqHash: core.ILinkHash(raw),
			Time: core.ILinkTime(time.Now()), Run: f.run, BodyHash: core.ILinkHash([]byte(`{}`)), Status: 200}
		auth, _ := ra.Encode()
		sig, _ := core.SignILinkResponse(impostor.Key, auth)
		w.WriteHeader(200)
		_ = core.WriteILinkHead(w, auth, sig)
		w.(http.Flusher).Flush()
		<-hold // BODY never comes while the client could wait for it
		return true
	}
	start := time.Now()
	_, err := c.Pull(bgCtx, f.node, f.url, opening())
	mustLinkErr(t, "bad signature", err)
	if d := time.Since(start); d > 5*time.Second || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("took %v: %v", d, err)
	}
}

// A coded (compressed) answer is refused, and the client asks for none.
//
// Requirements: N1
func TestILinkCompressedResponseRefused(t *testing.T) {
	c, f, _ := linkPair(t)
	var ae atomic.Value
	ae.Store("")
	f.before = func(_ http.ResponseWriter, r *http.Request, _ string) bool {
		ae.Store(r.Header.Get("Accept-Encoding"))
		return false
	}
	f.after = func(_ string, h http.Header, env []byte) []byte { h.Set("Content-Encoding", "gzip"); return env }
	_, err := c.Pull(bgCtx, f.node, f.url, opening())
	mustLinkErr(t, "gzip", err)
	if ae.Load() != "" {
		t.Fatalf("Accept-Encoding %q sent", ae.Load())
	}
}

// Redirects are not followed.
//
// Requirements: N1
func TestILinkRedirectRefused(t *testing.T) {
	c, f, _ := linkPair(t)
	var hit atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit.Store(true) }))
	defer other.Close()
	f.before = func(w http.ResponseWriter, r *http.Request, _ string) bool {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
		return true
	}
	_, err := c.Pull(bgCtx, f.node, f.url, opening())
	mustLinkErr(t, "redirect", err)
	if hit.Load() {
		t.Fatal("the redirect was followed")
	}
}

// An answer without a length is capped while it streams: a signed head
// followed by more BODY than a pull answer may carry is refused.
//
// Requirements: N1
func TestILinkNoLengthResponseCappedWhileStreaming(t *testing.T) {
	c, f, _ := linkPair(t)
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	var wrote atomic.Int64
	f.before = func(w http.ResponseWriter, r *http.Request, route string) bool {
		if route != core.ILinkPull {
			return false
		}
		a, raw := readReqHead(t, r)
		big := bytes.Repeat([]byte(" "), 9<<20)
		ra := core.ILinkResponseAuth{Route: route, Node: f.node, Aud: a.Node, ReqHash: core.ILinkHash(raw),
			Time: core.ILinkTime(time.Now()), Run: f.run, BodyHash: core.ILinkHash(big), Status: 200}
		auth, _ := ra.Encode()
		sig, _ := core.SignILinkResponse(f.id.Key, auth)
		w.WriteHeader(200) // no Content-Length: chunked
		_ = core.WriteILinkHead(w, auth, sig)
		for i := 0; i < len(big); i += 64 << 10 {
			n, err := w.Write(big[i : i+64<<10])
			wrote.Add(int64(n))
			if err != nil {
				return true
			}
		}
		_, _ = w.Write([]byte("}"))
		return true
	}
	_, err := c.Pull(bgCtx, f.node, f.url, opening())
	mustLinkErr(t, "endless body", err)
	if !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v", err)
	}
}

// Run and clock offset are kept per (peer, URL): a hello to URL A does
// not change URL B, though both reach the same machine.
//
// Requirements: N1
func TestILinkRunAndOffsetPerURL(t *testing.T) {
	defer setVar(&ilinkHelloEvery, 0)()
	c, f, _ := linkPair(t)
	a := f.url
	b := strings.Replace(f.url, "127.0.0.1", "localhost", 1)
	for _, u := range []string{a, b} {
		if _, err := c.Pull(bgCtx, f.node, u, opening()); err != nil {
			t.Fatal(err)
		}
	}
	before := c.snap(c.state(f.node, b))
	f.skew.Store(int64(5 * time.Minute))
	if _, err := c.Hello(bgCtx, f.node, a); err != nil {
		t.Fatal(err)
	}
	after := c.snap(c.state(f.node, b))
	if after.offset != before.offset || after.gen != before.gen {
		t.Fatalf("B changed: %+v -> %+v", before, after)
	}
	if off := c.snap(c.state(f.node, a)).offset; off < 4*time.Minute {
		t.Fatalf("A's offset %v", off)
	}
}

// A hello carries the unadjusted clock, even after an offset was learned.
//
// Requirements: N1
func TestILinkBootstrapHelloUsesUnadjustedClock(t *testing.T) {
	defer setVar(&ilinkHelloEvery, 0)()
	c, f, _ := linkPair(t)
	f.skew.Store(int64(30 * time.Minute))
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err) // the hello learned the offset; the pull used it
	}
	f.run = strings.Repeat("c", 32)
	if _, err := c.Pull(bgCtx, f.node, f.url, opening()); err != nil {
		t.Fatal(err)
	}
	for _, h := range f.allHeads() {
		tm, _ := core.ParseILinkTime(h.Time)
		skewed := time.Until(tm) > 20*time.Minute
		if h.Route == core.ILinkHello && skewed || h.Route == core.ILinkPull && !skewed {
			t.Fatalf("%s sent t %v (now %v)", h.Route, tm, time.Now())
		}
	}
}

// fakeClock is a client wall clock that tests move.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (k *fakeClock) Now() time.Time { k.mu.Lock(); defer k.mu.Unlock(); return k.t }
func (k *fakeClock) Add(d time.Duration) {
	k.mu.Lock()
	k.t = k.t.Add(d)
	k.mu.Unlock()
}

// The clock offset is taken only from a hello whose round trip was short:
// one answered after 12 s is not adopted; one after 2 s is, against the
// midpoint of the round trip.
//
// Requirements: N1
func TestILinkClockOffsetOnlyFromQuickHello(t *testing.T) {
	c, f, _ := linkPair(t)
	clk := &fakeClock{t: time.Now().Add(-time.Hour).Truncate(time.Millisecond)}
	c.now = clk.Now
	var delay time.Duration
	var serverAt time.Time
	f.before = func(_ http.ResponseWriter, _ *http.Request, route string) bool {
		if route == core.ILinkHello {
			clk.Add(delay) // the round trip, as the client's clock sees it
			serverAt = f.now()
		}
		return false
	}
	delay = 12 * time.Second
	if _, err := c.Hello(bgCtx, f.node, f.url); err != nil {
		t.Fatal(err)
	}
	if off := c.snap(c.state(f.node, f.url)).offset; off != 0 {
		t.Fatalf("a 12 s hello set offset %v", off)
	}
	delay = 2 * time.Second
	sent := clk.Now()
	if _, err := c.Hello(bgCtx, f.node, f.url); err != nil {
		t.Fatal(err)
	}
	want := serverAt.Sub(sent.Add(time.Second))
	if off := c.snap(c.state(f.node, f.url)).offset; (off - want).Abs() > 50*time.Millisecond {
		t.Fatalf("offset %v, want %v (server time against the midpoint)", off, want)
	}
}

// The hold of waiting pulls is an estimate per link URL that two cuts in
// a row lower and that returns to 25 s an hour after the cut that
// lowered it.
//
// Requirements: N1
func TestILinkHoldEstimatePerURLExpires(t *testing.T) {
	c := NewILinkClient(newID(t))
	defer c.Close()
	clk := &fakeClock{t: time.Now()}
	c.now = clk.Now
	a, b := "https://a.example", "https://b.example"
	h := c.hold(a)
	h.observe(clk.Now(), 20*time.Second, false, 25*time.Second)
	if c.HoldFor(a) != 25*time.Second {
		t.Fatal("one cut lowered the hold")
	}
	h.observe(clk.Now(), 21*time.Second, false, 25*time.Second)
	if got := c.HoldFor(a); got != 16*time.Second {
		t.Fatalf("hold %v after two cuts, want 16s", got)
	}
	if c.HoldFor(b) != 25*time.Second {
		t.Fatal("URL B's hold changed")
	}
	clk.Add(59 * time.Minute)
	if c.HoldFor(a) != 16*time.Second {
		t.Fatal("expired early")
	}
	clk.Add(time.Minute)
	if c.HoldFor(a) != 25*time.Second {
		t.Fatal("did not expire after an hour")
	}
	// Repeated cuts never go below the floor; full holds raise it again.
	for range 6 {
		h.observe(clk.Now(), 3*time.Second, false, 25*time.Second)
	}
	if got := c.HoldFor(a); got != holdFloor {
		t.Fatalf("hold %v, floor %v", got, holdFloor)
	}
	for range holdFulls {
		h.observe(clk.Now(), holdFloor, true, holdFloor)
	}
	if got := c.HoldFor(a); got != holdFloor+holdStep {
		t.Fatalf("hold %v after %d full holds", got, holdFulls)
	}
}

// A proxy that cuts waiting pulls at a fixed time: after two cuts the
// hold settles below it, the next waiting pull asks for that and gets its
// signed answer, and a message still arrives at once.
//
// Requirements: N1
func TestWaitingPullHoldShrinksWhenCut(t *testing.T) {
	defer setVar(&holdStart, 1500*time.Millisecond)()
	defer setVar(&holdNear, 200*time.Millisecond)()
	defer setVar(&holdFloor, 300*time.Millisecond)()
	const cut = 800 * time.Millisecond
	c, f, _ := linkPair(t)
	var asked atomic.Int64
	var data atomic.Bool
	f.pull = func(_ string, q *node.PullRequest) fakeAnswer {
		asked.Store(q.WaitMS)
		r := &node.PullResponse{V: node.PullVersion, Same: true, Log: node.PullLog{Heads: q.Log.Heads}}
		if !data.Load() {
			wait := time.Duration(q.WaitMS) * time.Millisecond
			if wait > cut {
				time.Sleep(cut)
				panic(http.ErrAbortHandler) // the intermediary cuts the held request
			}
			time.Sleep(wait) // nothing new: held to the end
		}
		b, _ := json.Marshal(r)
		return fakeAnswer{st: 200, body: b}
	}
	waiting := func() *node.PullRequest { q := opening(); q.WaitMS = 60000; return q }
	for i := range 2 {
		_, err := c.Pull(bgCtx, f.node, f.url, waiting())
		mustLinkErr(t, "cut", err)
		if i == 0 && asked.Load() != 1500 {
			t.Fatalf("asked %d ms; want the hold, 1500", asked.Load())
		}
	}
	hold := c.HoldFor(f.url)
	if hold >= cut || hold < holdFloor {
		t.Fatalf("hold %v after two cuts at %v", hold, cut)
	}
	if _, err := c.Pull(bgCtx, f.node, f.url, waiting()); err != nil {
		t.Fatalf("a pull within the hold: %v", err)
	}
	if asked.Load() != hold.Milliseconds() {
		t.Fatalf("asked %d ms, hold %v", asked.Load(), hold)
	}
	data.Store(true)
	start := time.Now()
	if _, err := c.Pull(bgCtx, f.node, f.url, waiting()); err != nil || time.Since(start) > time.Second {
		t.Fatalf("a message took %v: %v", time.Since(start), err)
	}
}

// The link is ordinary HTTPS verified against the roots: a server whose
// certificate those roots do not vouch for is a transport failure, one
// they do is reached; an https URL that resolves only to loopback is not
// dialled.
//
// Requirements: N1
func TestILinkHTTPSUsesRootsAndRefusesLoopback(t *testing.T) {
	f := newFakeILink(t)
	me := newID(t)
	f.member(me)
	ts := httptest.NewTLSServer(f)
	defer ts.Close()
	u := ts.URL // https://127.0.0.1:port
	c := NewILinkClient(me)
	defer c.Close()
	_, err := c.Pull(bgCtx, f.node, u, opening())
	mustLinkErr(t, "loopback https", err)
	if !strings.Contains(err.Error(), "may be dialled") {
		t.Fatalf("err = %v", err)
	}
	c.anyIP = true
	_, err = c.Pull(bgCtx, f.node, u, opening())
	mustLinkErr(t, "unknown authority", err)
	pool := x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	c.setRoots(pool)
	if _, err := c.Pull(bgCtx, f.node, u, opening()); err != nil {
		t.Fatal(err)
	}
}

// A signed refusal after stored chunks stops the upload: the refusal
// reaches the caller and no further chunk is sent.
//
// Requirements: N1
func TestILinkUploadRefusalAfterAChunkStopsIt(t *testing.T) {
	c, f, _ := linkPair(t)
	fs := newFileStore(bytes.Repeat([]byte("r"), 3<<20))
	var n atomic.Int32
	f.file = func(from string, p core.ILinkFileParams, chunk []byte) fakeAnswer {
		if n.Add(1) == 2 {
			return fakeAnswer{st: 404, body: []byte(`{"error":"not_held"}`)}
		}
		return fs.serve(from, p, chunk)
	}
	st, have, err := c.PutFile(bgCtx, f.node, f.url, fs.put(), bytes.NewReader(fs.data))
	if err != nil || st != 404 || have != 0 || n.Load() != 2 {
		t.Fatalf("put: %d %d %v after %d requests", st, have, err, n.Load())
	}
}
