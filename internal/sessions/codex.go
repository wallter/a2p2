package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// codex asks the server that the sessions of a terminal share, over its control
// socket, with documented stable methods only (tried with 0.178.0). A session
// started with --no-daemon and codex exec are not on that server.
type codex struct{ p places }

func (codex) name() string { return "codex" }

func (c codex) list(ctx context.Context) ([]node.LiveSession, error) {
	return each(ctx, c.p.configs(".codex", "CODEX_HOME", "codex.json"), func(ctx context.Context, dir string) ([]node.LiveSession, error) {
		conn, err := dialCodex(ctx, dir)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		defer context.AfterFunc(ctx, func() { conn.Close() })()
		return codexSessions(conn)
	})
}

// dialCodex reaches the server of a configuration folder, if one runs.
func dialCodex(ctx context.Context, dir string) (net.Conn, error) {
	// The socket is a link: its own path would be too long for an address.
	path, err := filepath.EvalSymlinks(filepath.Join(dir, "app-server-control", "app-server-control.sock"))
	if err != nil {
		return nil, errNotRunning
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, errNotRunning
	}
	return conn, nil
}

type codexThread struct {
	ID, Cwd, Name, Preview, Model, ParentThreadID string
	Ephemeral                                     bool
	CreatedAt                                     float64
	Status                                        codexStatus
}

type codexStatus struct {
	Type        string
	ActiveFlags []string
}

func (s codexStatus) asks() bool {
	return s.Type == "active" && slices.Contains(s.ActiveFlags, "waitingOnApproval")
}

var codexVersion = regexp.MustCompile(`/([0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5})\b`)

// openCodex greets the server. unreadable is the error for an answer that a2p2
// cannot read, which names the version.
func openCodex(conn net.Conn) (rpc *codexCalls, unreadable error, err error) {
	ws, err := openWebSocket(conn)
	if err != nil {
		return nil, nil, errUnreadable
	}
	rpc = &codexCalls{ws: ws}
	var server struct{ UserAgent string }
	if err := rpc.call("initialize", map[string]any{"clientInfo": map[string]string{"name": "a2p2", "title": "a2p2", "version": "1"}}, &server); err != nil {
		return nil, nil, errUnreadable
	}
	if err := ws.send(map[string]string{"method": "initialized"}); err != nil {
		return nil, nil, errUnreadable
	}
	unreadable = errUnreadable
	if v := codexVersion.FindStringSubmatch(server.UserAgent); v != nil {
		unreadable = errors.New("its server " + v[1] + " " + errUnreadable.Error())
	}
	return rpc, unreadable, nil
}

// loaded are the threads that the server has in memory.
func (c *codexCalls) loaded() ([]string, error) {
	var loaded struct{ Data []string }
	err := c.call("thread/loaded/list", map[string]any{"limit": maxOpen + 1}, &loaded)
	return loaded.Data[:min(len(loaded.Data), maxOpen+1)], err
}

func (c *codexCalls) read(id string) (codexThread, error) {
	var got struct{ Thread codexThread }
	err := c.call("thread/read", map[string]any{"threadId": id}, &got)
	return got.Thread, err
}

func codexSessions(conn net.Conn) ([]node.LiveSession, error) {
	rpc, unreadable, err := openCodex(conn)
	if err != nil {
		return nil, err
	}
	loaded, err := rpc.loaded()
	if err != nil {
		return nil, unreadable
	}
	var out []node.LiveSession
	for _, id := range loaded {
		t, err := rpc.read(id)
		if errors.Is(err, errRefused) { // it ended meanwhile
			continue
		}
		if err != nil {
			return out, unreadable
		}
		// Threads of its own: one that finds a title, and sub-agents.
		if t.ID != "" && !t.Ephemeral && t.ParentThreadID == "" && t.Status.Type != "notLoaded" {
			out = append(out, t.session())
		}
	}
	return out, nil
}

func (t codexThread) session() node.LiveSession {
	s := node.LiveSession{ID: t.ID, Folder: t.Cwd, Name: t.Name, Model: t.Model, Started: fromMillis(t.CreatedAt * 1000), State: node.SessionUnknown}
	if s.Name == "" {
		s.Name = t.Preview
	}
	switch {
	case t.Status.Type == "idle":
		s.State = node.SessionIdle
	case t.Status.Type != "active":
	case t.Status.asks():
		s.State = node.SessionPermission
	case slices.Contains(t.Status.ActiveFlags, "waitingOnUserInput"):
		s.State = node.SessionQuestion
	default:
		s.State = node.SessionWorking
	}
	return s
}

var errRefused = errors.New("refused")

// codexCalls makes one call after the other.
type codexCalls struct {
	ws   *webSocket
	last int
	news func(codexMessage) // what comes unasked; not needed for a short visit
}

type codexMessage struct {
	ID                    json.RawMessage
	Method                string
	Params, Result, Error json.RawMessage
}

func (c *codexCalls) call(method string, params, result any) error {
	c.last++
	if err := c.ws.send(map[string]any{"id": c.last, "method": method, "params": params}); err != nil {
		return err
	}
	if c.news != nil { // the connection stays, so nobody else limits the call
		if err := c.ws.conn.SetReadDeadline(time.Now().Add(askFor)); err != nil {
			return err
		}
	}
	for {
		if c.news != nil {
			c.ws.left.N = maxSkipped
		}
		b, err := c.ws.receive()
		if err != nil {
			return err
		}
		if b == nil && c.news != nil {
			continue
		}
		var m codexMessage
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		switch {
		case m.Method != "":
			if c.news != nil {
				c.news(m)
			}
		case string(m.ID) != strconv.Itoa(c.last):
		case m.Error != nil:
			return errRefused
		default:
			return json.Unmarshal(m.Result, result)
		}
	}
}
