package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

const tok = "test-token-123"

type joinNet struct {
	from  string
	key   *core.PublicKey
	admin **node.JoinServer
	id    *string
}

func (n joinNet) Join(ctx context.Context, _ []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	if *n.admin == nil {
		return wire.JoinReply{}, errors.New("unreachable")
	}
	if err := check(*n.id); err != nil {
		return wire.JoinReply{}, err
	}
	return (*n.admin).Handle(ctx, n.key, "127.0.0.1", body), nil
}

type env struct {
	web  *server
	srv  *httptest.Server
	s    *node.Surface
	js   *node.JoinServer
	id   string
	ctx  context.Context
	peer *env
	st   *store.Store
	seed byte
	ss   *Sessions
	// rooms makes a room whose name is taken, which the surface refuses.
	rooms *node.Rooms
}

func testSessions() *Sessions {
	ss := NewSessions()
	ss.add(HashOf(tok), session{run: Random(16)})
	return ss
}

func open(t testing.TB, seed byte, peer *env) *env {
	t.Helper()
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return openOn(t, st, seed, peer)
}

func (e *env) restart(t *testing.T) *env { return openOn(t, e.st, e.seed, e.peer) }

func openOn(t testing.TB, st *store.Store, seed byte, peer *env) *env {
	t.Helper()
	e := surfaceEnv(t, st, seed, peer)
	e.web = &server{s: e.s, ss: e.ss}
	e.srv = httptest.NewServer(e.web.handler())
	t.Cleanup(e.srv.Close)
	return e
}

func surfaceEnv(t testing.TB, st *store.Store, seed byte, peer *env) *env {
	t.Helper()
	ctx := context.Background()
	k := core.DeriveKey(append([]byte{seed}, make([]byte, 31)...))
	m := node.NewMachine(st, k, node.MachineOpts{})
	rooms, err := node.OpenRooms(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{ctx: ctx, id: m.ID, js: node.NewJoinServer(rooms), peer: peer, st: st, seed: seed, rooms: rooms}
	var j *node.Joiner
	if peer != nil {
		j = node.NewJoiner(rooms, joinNet{from: m.ID, key: k.Public(), admin: &peer.js, id: &peer.id}, node.JoinerOpts{Name: "joiner"})
	}
	e.s, err = node.OpenSurface(ctx, m, rooms, node.SurfaceOpts{Name: "box", Joiner: j,
		Addrs: func() []string { return []string{"127.0.0.1:7443"} }, Network: node.Network{State: node.NetworkOn, Listen: "127.0.0.1:7443"}})
	if err != nil {
		t.Fatal(err)
	}
	e.ss = testSessions()
	return e
}

func setup(t *testing.T) *env { return open(t, 1, nil) }

func setupFiles(t *testing.T) (*env, string) {
	t.Helper()
	e, alice := fileSurface(t, node.MachineOpts{})
	e.web = &server{s: e.s, ss: e.ss}
	e.srv = httptest.NewServer(e.web.handler())
	t.Cleanup(e.srv.Close)
	return e, alice
}

func fileSurface(t *testing.T, opts node.MachineOpts) (*env, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := node.NewMachine(st, core.DeriveKey(append([]byte{9}, make([]byte, 31)...)), opts)
	rooms, err := node.OpenRooms(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	files := node.NewFiles(rooms, nil, node.FilesOpts{})
	if err := files.Start(ctx); err != nil {
		t.Fatal(err)
	}
	e := &env{ctx: ctx, id: m.ID, st: st, seed: 9}
	if e.s, err = node.OpenSurface(ctx, m, rooms, node.SurfaceOpts{Name: "box"}); err != nil {
		t.Fatal(err)
	}
	e.ss = testSessions()
	if _, err := e.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	return e, e.agent(t, "alice")
}

func (e *env) sendFile(t *testing.T, alice, name, body string) localapi.Request {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AskBeforeFiles(e.ctx, "team", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "the log\nmore", Files: []string{p}}); err != nil {
		t.Fatal(err)
	}
	st := e.state(t)
	if len(st.Requests) != 1 {
		t.Fatalf("requests on the page: %+v", st.Requests)
	}
	return st.Requests[0]
}

func (e *env) approve(t *testing.T, q localapi.Request) string {
	t.Helper()
	c, b := e.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": q.Text, "terms": q.Terms}, origin)
	var cf localapi.ConfirmResp
	if c != 200 || json.Unmarshal(b, &cf) != nil || cf.State != store.RequestApproved || cf.Effect == "" {
		t.Fatalf("approve: %d %s", c, b)
	}
	return cf.Effect
}

func (e *env) shown(t *testing.T) {
	t.Helper()
	if c, b := e.do(t, "GET", "/api/history?room=team", nil, nil); c != 200 {
		t.Fatalf("history: %d %s", c, b)
	}
}

func shaOf(body string) string {
	return core.SHA384Hex([]byte(body))
}

func (e *env) do(t *testing.T, method, path string, body any, mod func(*http.Request)) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if mod != nil {
		mod(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e *env) agent(t testing.TB, label string) string {
	t.Helper()
	a, err := e.s.Register(e.ctx, "test", label, "")
	if err != nil {
		t.Fatal(err)
	}
	return a.ID
}

type pageState struct {
	HistoryVersion string             `json:"history_version"`
	Counts         map[string]int     `json:"unread_counts"`
	Questions      []localapi.Entry   `json:"questions"`
	Replies        []localapi.Entry   `json:"replies"`
	Status         localapi.Status    `json:"status"`
	Unread         []localapi.Entry   `json:"unread"`
	Alerts         []localapi.Alert   `json:"alerts"`
	Requests       []localapi.Request `json:"requests"`
}

func (e *env) state(t *testing.T) pageState {
	t.Helper()
	return e.roomState(t, "")
}

func (e *env) roomState(t *testing.T, room string) pageState {
	t.Helper()
	path := "/api/state"
	if room != "" {
		path += "?room=" + room
	}
	c, b := e.do(t, "GET", path, nil, nil)
	var st pageState
	if c != 200 || json.Unmarshal(b, &st) != nil {
		t.Fatalf("state: %d %s", c, b)
	}
	return st
}

func (e *env) get(t *testing.T, path string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func fileURL(room, msg, sha string) string {
	return "/api/file?" + url.Values{"room": {room}, "msg": {msg}, "sha": {sha}}.Encode()
}

func joinRequest(t *testing.T, admin, joiner *env, room, role string) {
	t.Helper()
	inv, err := admin.s.Invite(admin.ctx, room, role, false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := joiner.s.JoinPreview(joiner.ctx, inv.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := joiner.s.JoinAccept(joiner.ctx, inv.Token, p.ID, 0); err != nil {
		t.Fatal(err)
	}
}

func origin(r *http.Request) { r.Header.Set("Origin", "http://"+r.Host) }
