package fakes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Rooms and ids of the fake daemon.
const (
	Node   = "n0fake"
	Human  = "human@n0fake"
	Local  = "r_local"
	Shared = "r_team"
	Asker  = "builder@n0fake"
)

// Question is a message to the person held by the fake daemon.
type Question struct {
	ID, Room, From, Version, Text string
	To                            []string
	Choices                       []string
	Created                       time.Time
	Withdrawn, Closed             bool
}

// Sent is a send the fake daemon accepted.
type Sent struct {
	ID, Agent, Text, ReplyTo, ReplyVersion, ClientRef string
}

// A2P2 is a fake daemon's local API on a Unix socket. It implements the
// routes the bridge calls with the semantics the design gives them,
// send's client_ref (C1, D90) and the relay harness check (C3, D95)
// included; bridges/e2e-relay.sh runs the bridge against the real daemon.
type A2P2 struct {
	Home string

	mu        sync.Mutex
	srv       *http.Server
	features  []string
	agents    map[string]string // label to harness
	reserved  map[string]bool   // relay labels reserved at a terminal (C3)
	qs        map[string]*Question
	order     []string
	sends     []Sent
	refs      map[string][2]string // client_ref to id and digest
	extra     []map[string]any     // other alerts
	calls     map[string]int
	routes    []string
	down      bool
	loseSend  int
	sendGate  chan struct{}
	seq       int
	alertWait []int64
}

// NewA2P2 starts a fake daemon in a new home under /tmp (macOS limits
// socket paths), with C1 and C3 present.
func NewA2P2() (*A2P2, error) {
	home, err := os.MkdirTemp("/tmp", "a2p2")
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("unix", filepath.Join(home, "sock"))
	if err != nil {
		return nil, err
	}
	f := &A2P2{Home: home, agents: map[string]string{}, reserved: map[string]bool{"slack": true}, qs: map[string]*Question{}, refs: map[string][2]string{},
		calls: map[string]int{}, features: []string{"send_client_ref", "relay_label"}}
	f.srv = &http.Server{Handler: http.HandlerFunc(f.serve)}
	go f.srv.Serve(ln)
	return f, nil
}

func (f *A2P2) Close() {
	f.srv.Close()
	os.RemoveAll(f.Home)
}

// SetFeatures replaces status.features.
func (f *A2P2) SetFeatures(fs ...string) {
	f.mu.Lock()
	f.features = fs
	f.mu.Unlock()
}

// SetDown makes every call fail as unavailable, as a stopped daemon does.
func (f *A2P2) SetDown(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
}

// LoseSends makes the next n sends commit and then fail as unavailable,
// as a daemon that stopped before it answered.
func (f *A2P2) LoseSends(n int) {
	f.mu.Lock()
	f.loseSend = n
	f.mu.Unlock()
}

// HoldSends blocks every send until the returned function is called.
func (f *A2P2) HoldSends() (release func()) {
	g := make(chan struct{})
	f.mu.Lock()
	f.sendGate = g
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.sendGate = nil
		f.mu.Unlock()
		close(g)
	}
}

func (f *A2P2) id() string {
	f.seq++
	return fmt.Sprintf("%064x", f.seq)
}

// Ask adds a question from Asker.
func (f *A2P2) Ask(room string, to []string, text string, choices ...string) string {
	return f.AskAt(time.Now(), room, to, text, choices...)
}

// AskAt is Ask created at t.
func (f *A2P2) AskAt(t time.Time, room string, to []string, text string, choices ...string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.id()
	f.qs[id] = &Question{ID: id, Room: room, From: Asker, Version: id, Text: text, To: to, Choices: choices, Created: t}
	f.order = append(f.order, id)
	return id
}

// Replace gives question id new text and a new version.
func (f *A2P2) Replace(id, text string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := f.qs[id]
	q.Text, q.Version = text, f.id()
	return q.Version
}

// Withdraw withdraws question id.
func (f *A2P2) Withdraw(id string) {
	f.mu.Lock()
	f.qs[id].Withdrawn = true
	f.mu.Unlock()
}

// CloseAtTerminal is the person answering or dismissing id in a2p2 ui.
func (f *A2P2) CloseAtTerminal(id string) {
	f.mu.Lock()
	f.qs[id].Closed = true
	f.mu.Unlock()
}

// AddAlert adds a non-question alert.
func (f *A2P2) AddAlert(kind, id, room string) {
	f.mu.Lock()
	f.extra = append(f.extra, map[string]any{"kind": kind, "id": id, "room": room, "text": "secret text " + id,
		"since": time.Now().UTC().Format(time.RFC3339Nano)})
	f.mu.Unlock()
}

// ClearAlerts removes the non-question alerts.
func (f *A2P2) ClearAlerts() {
	f.mu.Lock()
	f.extra = nil
	f.mu.Unlock()
}

// Sends are the sends accepted, in order.
func (f *A2P2) Sends() []Sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Sent(nil), f.sends...)
}

// Calls counts calls of route.
func (f *A2P2) Calls(route string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[route]
}

// Routes are the routes called, in order.
func (f *A2P2) Routes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.routes...)
}

// AlertWaits are the wait_ms of each alerts call.
func (f *A2P2) AlertWaits() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.alertWait...)
}

func refuse(w http.ResponseWriter, status int, code, msg string, retry bool) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": msg, "code": code, "retryable": retry})
}

func (f *A2P2) serve(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimPrefix(r.URL.Path, "/v2/")
	var req map[string]any
	json.NewDecoder(r.Body).Decode(&req)
	str := func(k string) string { s, _ := req[k].(string); return s }
	f.mu.Lock()
	f.calls[route]++
	f.routes = append(f.routes, route)
	down := f.down
	gate := f.sendGate
	f.mu.Unlock()
	if down {
		refuse(w, 503, "unavailable", "the a2p2 daemon stopped", true)
		return
	}
	switch route {
	case "status":
		f.mu.Lock()
		writeJSON(w, map[string]any{"node": Node, "human": Human, "local": Local, "version": "fake",
			"rooms": []map[string]any{{"id": Local, "label": "local"}, {"id": Shared, "label": "team-auth"}}, "features": f.features})
		f.mu.Unlock()
	case "register":
		label, harness := str("label"), str("harness")
		f.mu.Lock()
		// C3 as specified: harness relay only for a reserved label, and a
		// reserved label only for harness relay.
		if (harness == "relay") != f.reserved[label] {
			f.mu.Unlock()
			refuse(w, 400, "not_allowed", "label "+label+" is not reserved as a relay for this harness", false)
			return
		}
		f.agents[label] = harness
		f.mu.Unlock()
		writeJSON(w, map[string]any{"id": label + "@" + Node, "label": label, "harness": harness})
	case "alerts":
		wait, _ := req["wait_ms"].(float64)
		f.mu.Lock()
		f.alertWait = append(f.alertWait, int64(wait))
		out := []map[string]any{}
		for _, id := range f.order {
			q := f.qs[id]
			if q.Withdrawn || q.Closed {
				continue
			}
			out = append(out, map[string]any{"kind": "question", "id": q.ID, "room": q.Room,
				"text": q.From + " asks: " + q.Text, "since": q.Created.UTC().Format(time.RFC3339Nano)})
		}
		out = append(out, f.extra...)
		f.mu.Unlock()
		writeJSON(w, map[string]any{"alerts": out})
	case "thread":
		f.mu.Lock()
		q, ok := f.qs[str("id")]
		var es []map[string]any
		if ok {
			e := map[string]any{"key": q.ID, "version": q.Version, "kind": "message", "id": q.ID, "room": q.Room,
				"room_label": "local", "from": q.From, "from_this_machine": true, "to": q.To, "text": q.Text,
				"choices": q.Choices, "created": q.Created.UTC().Format(time.RFC3339Nano)}
			if q.Withdrawn {
				e["kind"], e["text"], e["choices"] = "withdrawn", "", nil
			}
			es = append(es, e)
		}
		f.mu.Unlock()
		if !ok {
			refuse(w, 400, "not_found", "no such message", false)
			return
		}
		writeJSON(w, map[string]any{"entries": es})
	case "send":
		if gate != nil {
			<-gate
		}
		f.send(w, req)
	default:
		refuse(w, 404, "invalid_request", "no such route in the fake", false)
	}
}

// send applies C1 as the design specifies it: the same client_ref and
// request return the first result with already; the same ref with another
// request is refused.
func (f *A2P2) send(w http.ResponseWriter, req map[string]any) {
	str := func(k string) string { s, _ := req[k].(string); return s }
	for k := range req {
		switch k {
		case "agent", "text", "reply_to", "reply_version", "client_ref":
		default:
			refuse(w, 400, "invalid_request", "the fake bridge daemon takes no "+k, false)
			return
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	agent := strings.TrimSuffix(str("agent"), "@"+Node)
	if f.agents[agent] != "relay" {
		refuse(w, 400, "not_allowed", "agent is not a registered relay", false)
		return
	}
	ref := str("client_ref")
	sum := sha256.Sum256([]byte(str("text") + "\x00" + str("reply_to") + "\x00" + str("reply_version")))
	digest := hex.EncodeToString(sum[:])
	if prev, ok := f.refs[ref]; ok && ref != "" {
		if prev[1] != digest {
			refuse(w, 400, "invalid_request", "client_ref already used for a different message", false)
			return
		}
		writeJSON(w, map[string]any{"id": prev[0], "already": true})
		return
	}
	q, ok := f.qs[str("reply_to")]
	switch {
	case !ok:
		refuse(w, 400, "not_found", "no such message", false)
		return
	case q.Withdrawn:
		refuse(w, 400, "not_found", "the message was withdrawn", false)
		return
	case str("reply_version") != "" && str("reply_version") != q.Version:
		refuse(w, 400, "not_shown", "the message you reply to has new text since you were shown it", false)
		return
	}
	id := f.id()
	f.sends = append(f.sends, Sent{ID: id, Agent: str("agent"), Text: str("text"), ReplyTo: str("reply_to"),
		ReplyVersion: str("reply_version"), ClientRef: ref})
	if ref != "" {
		f.refs[ref] = [2]string{id, digest}
	}
	if f.loseSend > 0 {
		f.loseSend--
		refuse(w, 503, "unavailable", "the a2p2 daemon stopped while answering", true)
		return
	}
	writeJSON(w, map[string]any{"id": id, "room": q.Room})
}
