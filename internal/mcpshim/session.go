package mcpshim

// Who the tools act as (D208): the agent of the harness session that calls, so
// that they, its shell commands and its hooks share one name and one inbox.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type sessionKey struct{}

// withSession notes the session that Codex puts into each call.
func withSession(ctx context.Context, meta mcp.Meta) context.Context {
	id, _ := meta["sessionId"].(string)
	return context.WithValue(ctx, sessionKey{}, id)
}

// sessionOf is the session of this call. shared reports that a shell command
// or a hook may know it too, and so may have given it another name. In other
// harnesses it is this server's own.
func (sh *shim) sessionOf(ctx context.Context) (at localapi.Session, shared bool) {
	if sh.session.ID != "" {
		return sh.session, true
	}
	if id, _ := ctx.Value(sessionKey{}).(string); id != "" && sh.harness == "codex" {
		return localapi.Session{ID: "codex:" + id, Server: os.Getpid(), Shared: true}, true
	}
	return localapi.Session{ID: sh.harness + ":mcp-" + sh.own}, false
}

func ownSession() string { return strings.ToLower(rand.Text()) }

// instructions adds the name of a session that has not the one of its folder,
// such as a further session open there, or that another open session has its name.
func (sh *shim) instructions() string {
	name, _, _ := strings.Cut(sh.agentID(), "@")
	if sh.shares {
		return Instructions + " Another open session shares your name and inbox: call whoami."
	}
	if name == "" || sh.pinned || sh.session.ID == "" || name == node.LabelOf(sh.harness, "", sh.cwd) {
		return Instructions
	}
	return Instructions + " Your name is " + name + "."
}

// agent is the ID the caller acts as. force registers it again.
func (sh *shim) agent(ctx context.Context, force bool) (string, error) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	at, shared := sh.sessionOf(ctx)
	if at.ID == sh.in && !force {
		var now localapi.SessionName
		if !shared || sh.c.Call(ctx, "session", at, &now) != nil || strings.HasPrefix(sh.id, now.Label+"@") {
			return sh.id, nil
		}
	}
	req := localapi.RegisterReq{Session: at}
	if sh.pinned && at.ID != sh.in { // the name given at the start wins
		req.Label, req.NameSession = sh.label, true
	}
	a, err := sh.register(ctx, req)
	return a.ID, err
}

// sharesName asks anew whether another open session has the automatic name of
// this one, which may have begun after it. It returns what to do then, or "".
func (sh *shim) sharesName(ctx context.Context) string {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	at, shared := sh.sessionOf(ctx)
	if !shared || sh.pinned {
		return ""
	}
	a, _ := sh.register(ctx, localapi.RegisterReq{Session: at}) // an error comes again with the next call
	return a.AlsoUsed
}

func (sh *shim) agentID() string {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.id
}

func (sh *shim) register(ctx context.Context, req localapi.RegisterReq) (a localapi.RegisterResp, err error) {
	if err := personHarness(sh.harness); err != nil {
		return a, err
	}
	req.Harness, req.Cwd = sh.harness, sh.cwd
	if err := sh.c.Call(ctx, "register", req, &a); err != nil {
		return a, err
	}
	sh.id, sh.in, sh.shares = a.ID, req.Session.ID, a.AlsoUsed != "" && !req.NameSession
	sh.session.Stale = true // Claude Code does not tell a running server its new ID
	return a, nil
}

func (sh *shim) call(ctx context.Context, fn func(agent string) error) error {
	id, err := sh.agent(ctx, false)
	if err == nil {
		if err = fn(id); err == nil {
			return nil
		}
	}
	var ue *localapi.Error

	if errors.As(err, &ue) && (ue.Code == node.ErrorTooLarge || ue.User && ue.Code != node.ErrorNotRegistered) {
		return err
	}
	for until := time.Now().Add(sh.patience); ; {
		id, rerr := sh.agent(ctx, true)
		switch {
		case rerr == nil:
			err = fn(id)
		case localapi.IsVersion(rerr):
			return rerr
		}
		if err == nil || !localapi.IsUnavailable(err) || !time.Now().Before(until) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(awayPause):
		}
	}
}

const (
	daemonAway = 8 * time.Second // more than a restart takes, and less than a call's margin
	awayPause  = 200 * time.Millisecond
)

// rename gives the session a name. It says what mail its former one still has,
// and whether another session goes by the new one.
func (sh *shim) rename(ctx context.Context, name string) (before, alsoUsed string, err error) {
	name = strings.TrimSpace(name)
	clean := core.CleanLabel(name)
	if node.IsPerson(name) || node.IsPerson(clean) {
		return "", "", inputError("the label \"human\" is reserved for the person on this machine")
	}
	if !core.ValidLabel(name) || clean != name {
		return "", "", inputError("name must be a valid label (1-56 chars: letters, digits, . _ -; starting and ending with a letter or digit)")
	}
	if sh.pinned {
		return "", "", inputError("label is fixed by --name or A2P2_NAME for this session")
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	at, _ := sh.sessionOf(ctx)
	a, err := sh.register(ctx, localapi.RegisterReq{Label: name, Session: at, NameSession: true})
	if err != nil || a.Before == "" {
		return "", a.AlsoUsed, err
	}
	return fmt.Sprintf("mail for %s, your name before, stays there (%d unread): a2p2 inbox --as %[1]s", a.Before, a.BeforeUnread), a.AlsoUsed, nil
}
