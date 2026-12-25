package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/prompts"
)

// openCodeQuiet is how long the event stream may say nothing: the service sends
// a sign of life every 15 seconds.
const openCodeQuiet = 45 * time.Second

// Prompts that end with their session's turn are not reported one by one.
const openCodeEvents = "/api/event?types=permission.asked&types=permission.replied&types=session.execution.succeeded" +
	"&types=session.execution.failed&types=session.execution.interrupted&types=session.deleted"

// opencodePrompts watches the background service. An event only says which
// session to ask about, so that a missed one costs nothing that lasts.
type opencodePrompts struct {
	opencode

	mu       sync.Mutex
	api      *openCodeAPI // while it is watched
	asks     map[string]*openCodeAsk
	answered map[string]bool
}

type openCodeAsk struct {
	prompt    prompts.Prompt
	session   string // the one that asks, which can be a sub-agent's
	answering bool   // by us: no longer shown
}

func (o *opencodePrompts) Harness() string { return o.name() }

func (o *opencodePrompts) Run(ctx context.Context, set func([]prompts.Prompt)) error {
	api, err := o.service()
	if err != nil {
		return err
	}
	o.mu.Lock()
	o.api, o.asks, o.answered = api, map[string]*openCodeAsk{}, map[string]bool{}
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		o.api, o.asks, o.answered = nil, nil, nil
		o.mu.Unlock()
		api.hc.CloseIdleConnections()
	}()

	listening, stop := context.WithCancel(ctx)
	defer stop()
	quiet := time.AfterFunc(openCodeQuiet, stop)
	defer quiet.Stop()
	res, err := api.do(listening, http.MethodGet, openCodeEvents, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return errUnreadable
	}
	lines := bufio.NewReader(res.Body)
	for {
		line, whole, err := nextLine(lines)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case listening.Err() != nil:
			return errSlow
		case err != nil:
			return errNotRunning
		}
		quiet.Reset(openCodeQuiet)
		data, isData := strings.CutPrefix(line, "data:")
		if whole && !isData {
			continue
		}
		var event struct {
			Type string
			Data struct{ SessionID string }
		}
		if whole && json.Unmarshal([]byte(data), &event) != nil {
			return errUnreadable
		}
		if event.Data.SessionID != "" {
			err = o.refresh(listening, api, event.Data.SessionID)
		} else if event.Type == "server.connected" || !whole {
			err = o.refreshAll(listening, api)
		}
		if err != nil {
			return err
		}
		o.show(set)
	}
}

// nextLine cuts a line that is longer than maxBytes and says so.
func nextLine(r *bufio.Reader) (line string, whole bool, err error) {
	var b []byte
	whole = true
	for {
		part, more, err := r.ReadLine()
		if err != nil {
			return "", false, err
		}
		if len(b)+len(part) > maxBytes {
			b, whole = b[:0], false
		} else if whole {
			b = append(b, part...)
		}
		if !more {
			return string(b), whole, nil
		}
	}
}

func (o *opencodePrompts) show(set func([]prompts.Prompt)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var open []prompts.Prompt
	for _, a := range o.asks {
		if !a.answering {
			open = append(open, a.prompt)
		}
	}
	set(open)
}

// refreshAll asks about the sessions that work: one that waits for an answer does.
func (o *opencodePrompts) refreshAll(ctx context.Context, api *openCodeAPI) error {
	var active map[string]struct{}
	if err := api.get(ctx, "/api/session/active", &active); err != nil {
		return o.refusal(err)
	}
	o.mu.Lock()
	for _, a := range o.asks {
		active[a.session] = struct{}{}
	}
	o.mu.Unlock()
	asked := 0
	for session := range active {
		if asked++; asked > maxOpen {
			break
		}
		if err := o.refresh(ctx, api, session); err != nil {
			return err
		}
	}
	return nil
}

func (*opencodePrompts) refusal(err error) error {
	if err == errMissing {
		return errUnreadable
	}
	return err
}

func (o *opencodePrompts) refresh(ctx context.Context, api *openCodeAPI, session string) error {
	var found []json.RawMessage
	switch err := api.get(ctx, "/api/session/"+url.PathEscape(session)+"/permission", &found); err {
	case nil, errMissing: // a session that is gone asks for nothing
	case errUnreadable: // too long, or of another shape: no card, and none that is old
		found = nil
	default:
		return err
	}
	var still []string
	for _, raw := range found[:min(len(found), maxAsks)] {
		var r openCodeRequest
		known, err := decode(raw, &r, openCodeFields...)
		if err != nil || r.ID == "" || len(r.ID) > maxText || r.SessionID != session {
			continue
		}
		still = append(still, r.ID)
		o.mu.Lock()
		old := o.asks[r.ID] != nil || o.answered[r.ID] || len(o.asks) >= maxAsks
		o.mu.Unlock()
		if old {
			continue
		}
		p, err := api.prompt(ctx, r, known)
		if err != nil {
			return err
		}
		o.mu.Lock()
		o.asks[r.ID] = &openCodeAsk{prompt: p, session: session}
		o.mu.Unlock()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for id, a := range o.asks {
		if a.session == session && !a.answering && !slices.Contains(still, id) {
			o.done(id)
		}
	}
	return nil
}

// done is called with o.mu held.
func (o *opencodePrompts) done(id string) {
	delete(o.asks, id)
	if len(o.answered) >= maxAsks {
		clear(o.answered)
	}
	if o.answered != nil {
		o.answered[id] = true
	}
}

func (o *opencodePrompts) Answer(ctx context.Context, id string, v prompts.Verdict) (prompts.Outcome, error) {
	decision := map[prompts.Verdict]string{prompts.Once: "once", prompts.Deny: "reject"}[v]
	o.mu.Lock()
	a, api, as := o.asks[id], o.api, prompts.Gone
	if o.answered[id] {
		as = prompts.Already
	}
	if a == nil || a.answering {
		o.mu.Unlock()
		return as, nil
	}
	if decision == "" || v == prompts.Once && !a.prompt.Whole {
		o.mu.Unlock()
		return "", prompts.ErrNotWhole
	}
	a.answering = true
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.done(id)
	}()

	res, err := api.do(ctx, http.MethodPost, "/api/session/"+url.PathEscape(a.session)+"/permission/"+url.PathEscape(id)+"/reply",
		strings.NewReader(`{"decision":"`+decision+`"}`))
	if err != nil {
		return "", errNoAnswer
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNoContent:
		return prompts.Done, nil
	case http.StatusNotFound:
		return prompts.Already, nil
	}
	return "", errNoAnswer
}
