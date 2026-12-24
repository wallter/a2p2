package mcpshim

// A server that outlived an upgrade gives its MCP session to the installed
// version, which goes on in the same process (D221).

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// HandoverFormat numbers what Handover means. A program goes over only to
	// one that names the same number in a2p2 version --json.
	HandoverFormat = 1

	envHandover = "A2P2_MCP_HANDOVER" // the number of the inherited file

	// codeAgain is the answer to a call that the next program is to take. It
	// gets as far as stdio, never to the harness.
	codeAgain = -32941
	metaAgain = "a2p2/again" // what a call that is made again carries
)

// Daemon is what the server needs of the program around it.
type Daemon struct {
	Home string
	Out  io.Writer // to the harness
	// Ensure is called before each tool call and starts the daemon if it is
	// stopped. It writes nothing to stdout.
	Ensure func(context.Context) error
	// Successor reports whether the installed a2p2 is the version of the running
	// daemon, not this one, and can take the session over.
	Successor func(context.Context) bool
	// Replace starts the installed a2p2 in this process and returns only if that
	// failed. It is nil where the system cannot do that.
	Replace func() error
}

// Handover is what the next program needs to go on with a session.
type Handover struct {
	Session agreed `json:"session"`
	Own     string `json:"own"`
	Agent   string `json:"agent"`
	In      string `json:"in"`
	Local   string `json:"local"`
	Node    string `json:"node"`
	Tools   string `json:"tools"` // the hash of the list the harness may know
	Rest    []byte `json:"rest"`  // of stdin, read but not answered
}

// Resume reads what the program before this one handed over; nil if this one
// was started by a harness. Call it before anything starts another process.
func Resume() (*Handover, error) {
	v := os.Getenv(envHandover)
	if v == "" {
		return nil, nil
	}
	os.Unsetenv(envHandover)
	fd, err := strconv.Atoi(v)
	if err != nil || fd <= 2 {
		return nil, fmt.Errorf("%s is for a2p2 alone", envHandover)
	}
	f := os.NewFile(uintptr(fd), "handover")
	defer f.Close()
	b, err := io.ReadAll(f)
	h := new(Handover)
	if err = errors.Join(err, json.Unmarshal(b, h)); err != nil {
		return nil, fmt.Errorf("cannot go on with the MCP session, start the agent session again: %w", err)
	}
	return h, nil
}

func (sh *shim) handOver(ctx context.Context, s *mcp.Server, d Daemon, at agreed, rest []byte) error {
	h := Handover{Session: at, Own: sh.own, Tools: toolsHash(ctx, s), Rest: rest}
	sh.mu.Lock()
	h.Agent, h.In = sh.id, sh.in
	sh.mu.Unlock()
	sh.selfMu.Lock()
	h.Local, h.Node = sh.local, sh.node
	sh.selfMu.Unlock()
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	fd, done, err := inherit(d.Home, b)
	if err != nil {
		return err
	}
	defer done()
	os.Setenv(envHandover, fd)
	defer os.Unsetenv(envHandover)
	return d.Replace()
}

func (sh *shim) goOnFrom(h *Handover) {
	sh.own, sh.id, sh.in = h.Own, h.Agent, h.In
	sh.local, sh.node = h.Local, h.Node
	sh.session.Stale = h.In != "" // the harness may have begun another since
}

// state is nil for a harness that puts what it agreed on into each request.
func (at agreed) state() (*mcp.ServerSessionState, error) {
	if at.Initialize == nil {
		return nil, nil
	}
	st := &mcp.ServerSessionState{InitializeParams: new(mcp.InitializeParams), NegotiatedProtocolVersion: at.Protocol}
	if at.Initialized {
		st.InitializedParams = new(mcp.InitializedParams)
	}
	return st, json.Unmarshal(at.Initialize, st.InitializeParams)
}

const toolsChanged = `{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}` + "\n"

// toolsHash is the same for two servers with the same tools.
func toolsHash(ctx context.Context, s *mcp.Server) string {
	ours, theirs := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, ours, nil)
	if err != nil {
		return ""
	}
	defer ss.Wait()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "a2p2"}, nil).Connect(ctx, theirs, nil)
	if err != nil {
		ss.Close()
		return ""
	}
	defer cs.Close()
	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		return ""
	}
	b, _ := json.Marshal(list.Tools)
	sum := sha512.Sum384(b)
	return hex.EncodeToString(sum[:])
}

type callKey struct{}

// callState is of one tool call.
type callState struct {
	carried
	refused bool // a daemon of another version refused it, and it can be made again
}

// carried goes with a call that is made again after an upgrade.
type carried struct {
	// Ref and Agent are of a send that may have arrived: the daemon knows it by
	// both.
	Ref   string `json:"ref,omitempty"`
	Agent string `json:"agent,omitempty"`
	Until int64  `json:"until,omitempty"` // when a wait ends, in Unix milliseconds
}

func callOf(ctx context.Context) *callState {
	if st, ok := ctx.Value(callKey{}).(*callState); ok {
		return st
	}
	return new(callState)
}

func newCall(meta mcp.Meta) *callState {
	st := new(callState)
	if v, ok := meta[metaAgain]; ok {
		b, _ := json.Marshal(v)
		_ = json.Unmarshal(b, &st.carried)
	}
	return st
}

// takenBack is what stdio learns of a call that the next program is to answer.
type takenBack struct {
	Carried json.RawMessage `json:"carried,omitempty"`
	Answer  json.RawMessage `json:"answer,omitempty"` // if there is no next program after all
}

func again(st *callState, answer mcp.Result) error {
	var t takenBack
	if st != nil {
		t.Carried, _ = json.Marshal(st.carried)
		t.Answer, _ = json.Marshal(answer)
	}
	data, _ := json.Marshal(t)
	return &jsonrpc.Error{Code: codeAgain, Message: "a2p2 is going over to its new version", Data: data}
}

// carry puts what a call carries into the request.
func carry(line []byte, carried json.RawMessage) []byte {
	var m, params, meta map[string]json.RawMessage
	if carried == nil || json.Unmarshal(line, &m) != nil || json.Unmarshal(m["params"], &params) != nil {
		return line
	}
	_ = json.Unmarshal(params["_meta"], &meta)
	if meta == nil {
		meta = map[string]json.RawMessage{}
	}
	meta[metaAgain] = carried
	params["_meta"], _ = json.Marshal(meta)
	m["params"], _ = json.Marshal(params)
	out, err := json.Marshal(m)
	if err != nil {
		return line
	}
	return out
}
