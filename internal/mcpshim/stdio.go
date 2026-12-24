package mcpshim

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// stdio stands between the harness and the SDK on stdin and stdout. It hands
// over whole lines and knows which requests are unanswered, so that the program
// can be replaced between two of them. A request it takes back is given to the
// next program as if it had never been read here.
type stdio struct {
	ready func() error // waits until read would not block, and takes nothing
	read  func([]byte) (int, error)
	out   io.Writer
	// swap replaces the program. It returns only if that failed.
	swap func(agreed, []byte) error

	writing sync.Mutex // taken before mu
	mu      sync.Mutex
	opened  *sync.Cond

	rest, line []byte // read but not handed over; what is left of the line being handed over
	end        error
	session    agreed
	requests   map[string]request // unanswered
	back       []request          // to be asked again
	count      int
	closed     bool // no further line is handed over: the swap is near
	fixed      bool // this session stays with this program
}

// agreed is what an MCP session has agreed on.
type agreed struct {
	Initialize  json.RawMessage `json:"initialize,omitempty"` // its parameters
	Initialized bool            `json:"initialized,omitempty"`
	Protocol    string          `json:"protocol,omitempty"`
}

type request struct {
	at     int
	method string
	id     json.RawMessage
	line   []byte
	answer json.RawMessage // of a call taken back
}

const (
	methodListen = "subscriptions/listen" // is answered only at its end
	readChunk    = 64 << 10
)

func newStdio(ready func() error, read func([]byte) (int, error), out io.Writer, swap func(agreed, []byte) error) *stdio {
	s := &stdio{ready: ready, read: read, out: out, swap: swap, requests: map[string]request{}}
	s.opened = sync.NewCond(&s.mu)
	return s
}

func (s *stdio) Close() error { return nil }

func (s *stdio) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		if len(s.line) > 0 {
			n := copy(p, s.line)
			s.line = s.line[n:]
			return n, nil
		}
		if s.closed {
			s.opened.Wait()
			continue
		}
		if s.nextLine() {
			continue
		}
		if s.end != nil {
			return 0, s.end
		}
		s.mu.Unlock()
		err := s.ready()
		s.mu.Lock()
		if err != nil {
			s.end = err
		} else if !s.closed {
			s.fill()
		}
	}
}

// fill reads under the lock: a swap finds each byte in rest or still unread.
func (s *stdio) fill() {
	s.rest = slices.Grow(s.rest, readChunk)
	n, err := s.read(s.rest[len(s.rest):cap(s.rest)])
	s.rest = s.rest[:len(s.rest)+n]
	s.end = err
}

func (s *stdio) nextLine() bool {
	n := bytes.IndexByte(s.rest, '\n') + 1
	if n == 0 && (s.end != nil || len(s.rest) > mcp.DefaultMaxLineLength) { // the SDK refuses one so long
		n = len(s.rest)
	}
	if n == 0 {
		return false
	}
	s.line, s.rest = s.rest[:n:n], s.rest[n:]
	s.note(s.line)
	return true
}

func (s *stdio) note(line []byte) {
	if bytes.HasPrefix(bytes.TrimSpace(line), []byte("[")) {
		s.fixed = true // a batch has one answer for several requests
		return
	}
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(line, &m) != nil || m.Method == "" {
		return
	}
	switch m.Method {
	case "initialize":
		s.session.Initialize = m.Params
	case "notifications/initialized":
		s.session.Initialized = true
	case "notifications/cancelled": // its answer may never come, and nobody waits for it
		var p struct {
			ID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			delete(s.requests, idKey(p.ID))
		}
	}
	if key := idKey(m.ID); key != "" {
		s.count++
		s.requests[key] = request{at: s.count, method: m.Method, id: m.ID, line: bytes.Clone(line)}
	}
}

// idKey is the same for an ID in a request and in its answer, however written.
func idKey(raw json.RawMessage) string {
	var s string
	var n json.Number
	switch {
	case len(raw) == 0 || string(raw) == "null":
		return ""
	case json.Unmarshal(raw, &s) == nil:
		return "s" + s
	case json.Unmarshal(raw, &n) != nil:
		return ""
	}
	if _, err := n.Int64(); err != nil { // the SDK cuts 1.0 to 1
		f, _ := n.Float64()
		return "n" + strconv.FormatInt(int64(f), 10)
	}
	return "n" + n.String()
}

// Write gets one message at a time from the SDK.
func (s *stdio) Write(p []byte) (int, error) {
	s.writing.Lock()
	defer s.writing.Unlock()
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Error  *struct {
			Code int64           `json:"code"`
			Data json.RawMessage `json:"data"`
		} `json:"error"`
	}
	answer := json.Unmarshal(p, &m) == nil && m.Method == ""
	again := answer && m.Error != nil && m.Error.Code == codeAgain
	if !again {
		if n, err := s.out.Write(p); err != nil {
			return n, err
		}
	}
	if !answer {
		return len(p), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := idKey(m.ID)
	r, open := s.requests[key]
	delete(s.requests, key)
	switch {
	case open && again:
		var t takenBack
		_ = json.Unmarshal(m.Error.Data, &t)
		r.line, r.answer = carry(r.line, t.Carried), t.Answer
		s.back = append(s.back, r)
	case r.method == "initialize":
		var a struct {
			Result struct {
				Protocol string `json:"protocolVersion"`
			} `json:"result"`
		}
		if json.Unmarshal(p, &a) == nil {
			s.session.Protocol = a.Result.Protocol
		}
	}
	s.swapIfIdle()
	return len(p), nil
}

// closeFor stops handing over lines before a swap, for a call that will be taken
// back. Unless it must, it does so only when no other call is being answered.
func (s *stdio) closeFor(must bool) bool {
	s.writing.Lock()
	defer s.writing.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fixed || !must && (s.closed || s.working() != 1) {
		return false
	}
	s.closed = true
	s.swapIfIdle()
	return true
}

func (s *stdio) working() (n int) {
	for _, r := range s.requests {
		if r.method != methodListen {
			n++
		}
	}
	return n
}

// swapIfIdle is called with both locks held, so nothing is read or written
// meanwhile.
func (s *stdio) swapIfIdle() {
	if !s.closed || s.working() > 0 {
		return
	}
	back := slices.Clone(s.back)
	for _, r := range s.requests { // what only listens starts anew there
		back = append(back, r)
	}
	err := s.swap(s.session, append(linesOf(back), s.rest...))
	slog.Error("a2p2 mcp could not start its new version", "err", err)
	var anew []request
	for _, r := range s.back {
		if r.answer == nil {
			anew = append(anew, r)
			continue
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": r.id, "result": r.answer})
		if _, err := s.out.Write(append(b, '\n')); err != nil {
			s.end = err
		}
	}
	s.rest, s.back = append(linesOf(anew), s.rest...), nil
	s.closed, s.fixed = false, true
	s.opened.Broadcast()
}

// linesOf are the requests in the order they came.
func linesOf(rs []request) (out []byte) {
	slices.SortFunc(rs, func(a, b request) int { return cmp.Compare(a.at, b.at) })
	for _, r := range rs {
		out = append(append(out, bytes.TrimRight(r.line, "\r\n")...), '\n')
	}
	return out
}
