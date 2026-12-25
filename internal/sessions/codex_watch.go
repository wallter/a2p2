package sessions

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// codexLink follows one server. Every connection hears which threads wait for
// an approval, but only one that joined a thread gets its requests. Joining is
// thread/resume without any setting, and only of a thread that waits, so that
// nothing is loaded and nothing changes for the terminal; it is left soon after,
// because a followed thread is never unloaded.
type codexLink struct {
	of      *codexPrompts
	rpc     *codexCalls
	gone    chan struct{}
	threads map[string]*codexWatched // only for the goroutine that follows

	// Guarded by of.mu.
	asks     map[string]*codexAsk // by the ID of their prompts
	answered map[string]bool      // those that ended while we watched
}

type codexWatched struct {
	asks    bool // waits for an approval
	joined  bool
	skip    bool // not a session, or it refused; until it waits anew
	leave   time.Time
	silent  bool // its commands can ask for rights that we are not told of
	session codexThread
	changes map[string]codexChanges // of files, by item
}

type codexChanges struct {
	text  string
	whole bool
}

// follow returns when the connection ends.
func (s *codexLink) follow() error {
	loaded, err := s.rpc.loaded()
	if err != nil {
		return err
	}
	for _, id := range loaded {
		t, err := s.rpc.read(id)
		if errors.Is(err, errRefused) {
			continue
		}
		if err != nil {
			return err
		}
		if s.threads[id] == nil { // else the news was first
			s.status(id, t.Status)
		}
	}
	for {
		until, err := s.joinAndLeave()
		if err != nil {
			return err
		}
		if came, err := s.rpc.ws.wait(until); err != nil {
			return err
		} else if !came {
			continue
		}
		b, err := s.rpc.ws.receive()
		if err != nil {
			return err
		}
		if b == nil {
			continue
		}
		var m codexMessage
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		s.hear(m)
	}
}

// joinAndLeave says when it wants to be called again without news.
func (s *codexLink) joinAndLeave() (next time.Time, err error) {
	for again := true; again; { // a call can bring news
		again = false
		for id, t := range s.threads {
			switch {
			case t.asks && !t.joined && !t.skip:
				again = true
				if err := s.join(id, t); errors.Is(err, errRefused) {
					t.skip, t.joined = true, false
				} else if err != nil {
					return next, err
				}
			case t.asks:
			case !t.joined:
				delete(s.threads, id)
			case time.Until(t.leave) <= 0:
				again = true
				var status struct{}
				if err := s.rpc.call("thread/unsubscribe", map[string]any{"threadId": id}, &status); err != nil && !errors.Is(err, errRefused) {
					return next, err
				}
				t.joined = false
			case next.IsZero() || t.leave.Before(next):
				next = t.leave
			}
		}
	}
	return next, nil
}

func (s *codexLink) join(id string, t *codexWatched) error {
	now, err := s.rpc.read(id) // resuming one that is not loaded would load it
	if err != nil {
		return err
	}
	if now.ID != id || now.Ephemeral || !now.Status.asks() {
		t.skip = true
		return nil
	}
	if t.silent, err = s.rpc.silent(id); err != nil {
		return err
	}
	t.session, t.changes, t.joined = now, map[string]codexChanges{}, true
	var joined struct{}
	return s.rpc.call("thread/resume", map[string]any{"threadId": id, "excludeTurns": true}, &joined)
}

// silent is true if a command may come with more rights for its sandbox. Codex
// tells those only to who asked for its experimental API, but the feature is off
// unless somebody turned it on, and that can be read.
func (c *codexCalls) silent(thread string) (bool, error) {
	var all struct {
		Data []struct {
			Name    string
			Enabled bool
		}
	}
	if err := c.call("experimentalFeature/list", map[string]any{"threadId": thread, "limit": 1000}, &all); err != nil && !errors.Is(err, errRefused) {
		return true, err
	}
	for _, f := range all.Data {
		if f.Name == "exec_permission_approvals" {
			return f.Enabled, nil
		}
	}
	return true, nil
}

func (s *codexLink) status(id string, now codexStatus) {
	t := s.threads[id]
	if t == nil {
		if !now.asks() || len(s.threads) >= maxAsks {
			return
		}
		t = &codexWatched{}
		s.threads[id] = t
	}
	if t.asks && !now.asks() {
		t.leave, t.skip = time.Now().Add(s.of.stay), false
	}
	if t.asks = now.asks(); !t.asks {
		s.end(func(a *codexAsk) bool { return a.thread == id && !a.answering })
	}
}

// hear takes one message that is not the answer to a call. It makes none.
func (s *codexLink) hear(m codexMessage) {
	var p struct {
		ThreadID, ItemID string
		Status           codexStatus
		RequestID        json.RawMessage
		Changes          []codexFile
		Item             struct {
			ID, Type string
			Status   any
			Changes  []codexFile
		}
	}
	if m.ID != nil {
		s.asked(m)
		return
	}
	switch m.Method {
	case "thread/status/changed", "thread/closed", "serverRequest/resolved", "item/started", "item/completed", "item/fileChange/patchUpdated":
	default:
		return
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	t := s.threads[p.ThreadID]
	switch m.Method {
	case "thread/status/changed":
		s.status(p.ThreadID, p.Status)
	case "thread/closed":
		s.status(p.ThreadID, codexStatus{})
	case "serverRequest/resolved":
		s.end(func(a *codexAsk) bool {
			return a.thread == p.ThreadID && string(a.request) == string(p.RequestID)
		})
	case "item/started":
		if t != nil && t.joined && p.Item.Type == "fileChange" && len(t.changes) < maxAsks {
			t.changes[p.Item.ID] = describe(p.Item.Changes)
		}
	case "item/fileChange/patchUpdated":
		if t != nil && t.joined && len(t.changes) < maxAsks {
			t.changes[p.ItemID] = describe(p.Changes)
			s.changed(p.ThreadID, p.ItemID, t.changes[p.ItemID])
		}
	case "item/completed":
		if t != nil {
			delete(t.changes, p.Item.ID)
		}
		status, _ := p.Item.Status.(string)
		s.completed(p.ThreadID, p.Item.ID, status)
	}
}

// end takes away the prompts that Codex has an answer for.
func (s *codexLink) end(which func(*codexAsk) bool) {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	any := false
	for id, a := range s.asks {
		if !which(a) {
			continue
		}
		select {
		case <-a.resolved:
			continue
		default:
			close(a.resolved)
		}
		if a.answering {
			continue // until its command ends or the thread is left
		}
		s.done(id)
		any = true
	}
	if any {
		s.of.show()
	}
}

// done is called with of.mu held.
func (s *codexLink) done(id string) {
	if len(s.answered) >= maxAsks {
		clear(s.answered)
	}
	s.answered[id] = true
	delete(s.asks, id)
}

func (s *codexLink) completed(thread, item, status string) {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	for id, a := range s.asks {
		if a.thread == thread && a.item == item && a.answering {
			a.ended <- status // has room for one, and a is taken away
			delete(s.asks, id)
		}
	}
}

// changed is for a prompt whose files are other ones than when it was shown.
func (s *codexLink) changed(thread, item string, to codexChanges) {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	for _, a := range s.asks {
		if a.thread == thread && a.item == item && a.prompt.Tool == codexFiles {
			a.prompt.Text, a.prompt.Whole = to.text, false
			s.of.show()
		}
	}
}

// asked takes a request. One of a kind that a2p2 does not know is for others:
// even an error would be an answer to it.
func (s *codexLink) asked(m codexMessage) {
	p, item, ok := codexPrompt(m, func(thread, item string) (codexChanges, bool) {
		t := s.threads[thread]
		if t == nil {
			return codexChanges{}, false
		}
		c, ok := t.changes[item]
		return c, ok
	})
	t := s.threads[p.Session]
	if !ok || t == nil || !t.joined {
		return
	}
	a := &codexAsk{thread: p.Session, item: item, request: slices.Clone(m.ID), resolved: make(chan struct{}), ended: make(chan string, 1)}
	p.ID = strings.Join([]string{p.Session, item, string(m.ID)}, "/")
	if t.session.ParentThreadID != "" {
		p.Session = t.session.ParentThreadID
	}
	p.Name = clip(t.session.session().Name, maxText)
	if t.silent && p.Tool != codexFiles {
		p.Whole = false
	}
	if p.Folder == "" && p.Tool == codexFiles {
		p.Folder = t.session.Cwd
	}
	a.prompt = p
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	if len(p.ID) > maxPath || len(s.asks) >= maxAsks || s.asks[p.ID] != nil || s.answered[p.ID] {
		return
	}
	s.asks[p.ID] = a
	s.of.show()
}
