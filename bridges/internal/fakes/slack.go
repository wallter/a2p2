// Package fakes holds the test doubles of the bridge: a Slack Web API and
// Socket Mode server, and an a2p2 local API on a Unix socket. Neither
// talks to anything real.
package fakes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Ids of the fake installation.
const (
	App   = "A0FAKEAPP"
	Team  = "T0FAKETEAM"
	Owner = "U0OWNER"
	Other = "U0OTHER"
	Bot   = "U0BOT"
	BotID = "B0BOT"
	DM    = "D0DM"
)

// Msg is a message as the fake holds it.
type Msg struct {
	TS, Channel, Text, ThreadTS, User, BotID string
	Blocks                                   json.RawMessage
	Meta                                     json.RawMessage
	LinkNames, UnfurlLinks, UnfurlMedia      string
	Deleted                                  bool
}

// Slack is a fake Slack: Web API methods under /api/ and a Socket Mode
// WebSocket at /ws.
type Slack struct {
	Srv *httptest.Server

	mu        sync.Mutex
	msgs      map[string]*Msg
	order     []string
	posts     []Msg // every chat.postMessage, as made
	updates   []Msg
	seq       int64
	conn      *websocket.Conn
	acks      map[string]time.Time
	pushed    map[string]time.Time
	connects  int
	losePosts int
	calls     map[string]int
	connected chan struct{}
	held      *heldUpdate // HoldUpdate
}

// NewSlack starts a fake Slack.
func NewSlack() *Slack {
	s := &Slack{msgs: map[string]*Msg{}, acks: map[string]time.Time{}, pushed: map[string]time.Time{},
		calls: map[string]int{}, connected: make(chan struct{}, 16), seq: time.Now().Unix()}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", s.api)
	mux.HandleFunc("/ws", s.ws)
	s.Srv = httptest.NewServer(mux)
	return s
}

// APIURL is the URL to give slack.OptionAPIURL.
func (s *Slack) APIURL() string { return s.Srv.URL + "/api/" }

func (s *Slack) Close() {
	s.Disconnect()
	s.Srv.Close()
}

func (s *Slack) nextTS() string {
	s.seq++
	return fmt.Sprintf("%d.%06d", s.seq, s.seq%1000000)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *Slack) api(w http.ResponseWriter, r *http.Request) {
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	r.ParseForm()
	auth := r.Header.Get("Authorization")
	if auth == "" {
		auth = "Bearer " + r.Form.Get("token")
	}
	s.mu.Lock()
	s.calls[method]++
	s.mu.Unlock()
	f := r.Form
	switch method {
	case "apps.connections.open":
		if !strings.HasPrefix(auth, "Bearer xapp-") {
			writeJSON(w, map[string]any{"ok": false, "error": "invalid_auth"})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "url": "ws" + strings.TrimPrefix(s.Srv.URL, "http") + "/ws"})
		return
	}
	if !strings.HasPrefix(auth, "Bearer xoxb-") {
		writeJSON(w, map[string]any{"ok": false, "error": "not_authed"})
		return
	}
	switch method {
	case "auth.test":
		writeJSON(w, map[string]any{"ok": true, "user_id": Bot, "team_id": Team, "bot_id": BotID, "user": "a2p2"})
	case "conversations.open":
		if !strings.Contains(f.Get("users"), Owner) {
			writeJSON(w, map[string]any{"ok": false, "error": "user_not_found"})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "channel": map[string]any{"id": DM}})
	case "chat.postMessage":
		s.mu.Lock()
		m := &Msg{TS: s.nextTS(), Channel: f.Get("channel"), Text: f.Get("text"), ThreadTS: f.Get("thread_ts"), User: Bot, BotID: BotID,
			Blocks: raw(f.Get("blocks")), Meta: raw(f.Get("metadata")), LinkNames: f.Get("link_names"),
			UnfurlLinks: f.Get("unfurl_links"), UnfurlMedia: f.Get("unfurl_media")}
		s.msgs[m.TS] = m
		s.order = append(s.order, m.TS)
		s.posts = append(s.posts, *m)
		lose := s.losePosts > 0
		if lose {
			s.losePosts--
		}
		s.mu.Unlock()
		if lose { // posted, but the answer is lost on the way
			if hj, ok := w.(http.Hijacker); ok {
				c, _, _ := hj.Hijack()
				c.Close()
				return
			}
		}
		writeJSON(w, map[string]any{"ok": true, "channel": m.Channel, "ts": m.TS})
	case "chat.update":
		s.mu.Lock()
		if h := s.held; h != nil && strings.Contains(f.Get("blocks"), h.text) {
			s.held = nil // this one only
			s.mu.Unlock()
			close(h.arrived)
			<-h.release
			s.mu.Lock()
		}
		m, ok := s.msgs[f.Get("ts")]
		if ok {
			m.Text, m.Blocks = f.Get("text"), raw(f.Get("blocks"))
			s.updates = append(s.updates, *m)
		}
		s.mu.Unlock()
		if !ok {
			writeJSON(w, map[string]any{"ok": false, "error": "message_not_found"})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "channel": m.Channel, "ts": m.TS})
	case "conversations.history":
		oldest := f.Get("oldest")
		s.mu.Lock()
		var out []map[string]any
		for i := len(s.order) - 1; i >= 0; i-- {
			m := s.msgs[s.order[i]]
			if m.Channel != f.Get("channel") || m.ThreadTS != "" || m.TS < oldest {
				continue
			}
			out = append(out, msgJSON(m, f.Get("include_all_metadata") == "1" || f.Get("include_all_metadata") == "true"))
		}
		s.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true, "messages": out, "has_more": false})
	case "conversations.replies":
		parent, oldest := f.Get("ts"), f.Get("oldest")
		s.mu.Lock()
		var out []map[string]any
		if p, ok := s.msgs[parent]; ok {
			out = append(out, msgJSON(p, false))
		}
		var ts []string
		for _, k := range s.order {
			m := s.msgs[k]
			if m.ThreadTS == parent && m.TS >= oldest {
				ts = append(ts, k)
			}
		}
		sort.Strings(ts)
		for _, k := range ts {
			out = append(out, msgJSON(s.msgs[k], false))
		}
		s.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true, "messages": out, "has_more": false})
	default:
		writeJSON(w, map[string]any{"ok": false, "error": "unknown_method"})
	}
}

func raw(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	return json.RawMessage(s)
}

func msgJSON(m *Msg, meta bool) map[string]any {
	out := map[string]any{"type": "message", "ts": m.TS, "user": m.User, "text": m.Text}
	if m.ThreadTS != "" {
		out["thread_ts"] = m.ThreadTS
	}
	if m.BotID != "" {
		out["bot_id"] = m.BotID
	}
	if meta && m.Meta != nil {
		out["metadata"] = m.Meta
	}
	return out
}

func (s *Slack) ws(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	c, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	if s.conn != nil {
		s.conn.Close()
	}
	s.conn = c
	s.connects++
	s.mu.Unlock()
	c.WriteJSON(map[string]any{"type": "hello", "num_connections": 1,
		"connection_info": map[string]any{"app_id": App}, "debug_info": map[string]any{"host": "fake"}})
	select {
	case s.connected <- struct{}{}:
	default:
	}
	for {
		var ack struct {
			EnvelopeID string `json:"envelope_id"`
		}
		if err := c.ReadJSON(&ack); err != nil {
			return
		}
		s.mu.Lock()
		if _, ok := s.acks[ack.EnvelopeID]; !ok {
			s.acks[ack.EnvelopeID] = time.Now()
		}
		s.mu.Unlock()
	}
}

// WaitConnected waits for the next Socket Mode connection.
func (s *Slack) WaitConnected(d time.Duration) bool {
	select {
	case <-s.connected:
		return true
	case <-time.After(d):
		return false
	}
}

// Disconnect drops the Socket Mode connection, as a network change does.
func (s *Slack) Disconnect() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		s.conn.Close()
		s.conn = nil
	}
}

func (s *Slack) push(env map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return fmt.Errorf("no socket mode connection")
	}
	s.pushed[env["envelope_id"].(string)] = time.Now()
	return s.conn.WriteJSON(env)
}

// Tap pushes a button tap on message ts with value, by user, from the given
// app and team.
func (s *Slack) Tap(envelope, app, team, user, ts, value string) error {
	return s.push(map[string]any{"envelope_id": envelope, "type": "interactive", "accepts_response_payload": false,
		"payload": map[string]any{"type": "block_actions", "api_app_id": app, "team": map[string]any{"id": team},
			"user": map[string]any{"id": user}, "channel": map[string]any{"id": DM},
			"container": map[string]any{"type": "message", "message_ts": ts, "channel_id": DM},
			"message":   map[string]any{"ts": ts},
			"actions":   []map[string]any{{"action_id": "a2p2_choice", "block_id": "a2p2_choices", "type": "button", "value": value}}}})
}

// Say stores a message by user in the DM (in thread when threadTS is set)
// and returns its ts; with live, it also pushes the event.
func (s *Slack) Say(envelope, user, text, threadTS string, live bool) (string, error) {
	return s.SayAs(envelope, App, Team, user, text, threadTS, live)
}

// SayAs is Say from the given app and team.
func (s *Slack) SayAs(envelope, app, team, user, text, threadTS string, live bool) (string, error) {
	s.mu.Lock()
	m := &Msg{TS: s.nextTS(), Channel: DM, Text: text, ThreadTS: threadTS, User: user}
	s.msgs[m.TS] = m
	s.order = append(s.order, m.TS)
	s.mu.Unlock()
	if !live {
		return m.TS, nil
	}
	ev := map[string]any{"type": "message", "channel": DM, "user": user, "text": text, "ts": m.TS, "channel_type": "im"}
	if threadTS != "" {
		ev["thread_ts"] = threadTS
	}
	return m.TS, s.push(map[string]any{"envelope_id": envelope, "type": "events_api", "accepts_response_payload": false,
		"payload": map[string]any{"token": "x", "team_id": team, "api_app_id": app, "type": "event_callback",
			"event": ev, "event_id": "Ev" + envelope, "event_time": time.Now().Unix()}})
}

// AckDelay is how long envelope waited for its ack; false if not acked.
func (s *Slack) AckDelay(envelope string) (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.acks[envelope]
	if !ok {
		return 0, false
	}
	return a.Sub(s.pushed[envelope]), true
}

type heldUpdate struct {
	text             string
	arrived, release chan struct{}
}

// HoldUpdate makes the next update whose blocks hold text take effect only
// once release is closed; arrived is closed when it comes in.
func (s *Slack) HoldUpdate(text string) (arrived <-chan struct{}, release chan<- struct{}) {
	h := &heldUpdate{text: text, arrived: make(chan struct{}), release: make(chan struct{})}
	s.mu.Lock()
	s.held = h
	s.mu.Unlock()
	return h.arrived, h.release
}

// LosePosts makes the next n chat.postMessage calls post but lose their
// answers.
func (s *Slack) LosePosts(n int) {
	s.mu.Lock()
	s.losePosts = n
	s.mu.Unlock()
}

// Posts are the bridge's chat.postMessage calls, top-level and replies.
func (s *Slack) Posts() []Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Msg(nil), s.posts...)
}

// Current is the message ts as it is now.
func (s *Slack) Current(ts string) Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.msgs[ts]; ok {
		return *m
	}
	return Msg{}
}

// Calls counts calls of a Web API method.
func (s *Slack) Calls(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[method]
}
