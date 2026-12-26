package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// The codes of a Reply without a result.
const (
	CodeNotAllowed = "not_allowed"
	CodeUnknownOp  = "unknown_op"
	CodeBadRequest = "bad_request"
	CodeTooBig     = "too_big"
	CodeFailed     = "failed"
)

const (
	// MaxArgs bounds the arguments of a request, as the page's bodies are.
	MaxArgs = 64 << 10
	// MaxResult bounds the result of an answer. A list of messages stops at
	// PageBytes and says that there is more.
	MaxResult = MaxReply - 1<<10 // the reply around it has its place too
	PageBytes = 256 << 10
	// MaxKey bounds the key of a write.
	MaxKey = 128
	// Timeout is how long one operation may take on the computer that does it.
	Timeout = 10 * time.Second
	// AskTimeout is how long a person waits for another computer: the way there and
	// back on a slow line, and the operation.
	AskTimeout = 30 * time.Second

	maxNoted = 4096 // lines remembered as written today
)

// What the log says beside a code.
const (
	ResultOK       = "ok"
	ResultRepeated = "repeated" // a write whose key was used before: nothing was written
	ResultAllowed  = "allowed once"
	ResultDenied   = "denied"
	ResultLate     = "too late" // the prompt was answered or gone
	// The session has the answer, but nothing says whether it was the first.
	ResultMaybeAllowed = "allowed once, effect not seen"
	ResultMaybeDenied  = "denied, effect not seen"
)

// Line is one line of the log: who did what, never a text.
type Line struct {
	Computer, Op, About, Result string // Computer is who asked: its full id, or the id of a device's grant
}

// Did reports whether the line is about something that was done, or may have been.
func (l Line) Did() bool {
	return slices.Contains([]string{ResultOK, ResultAllowed, ResultDenied, ResultMaybeAllowed, ResultMaybeDenied}, l.Result)
}

// Done is what a handler did.
type Done struct {
	Result any
	About  string // for the log: a room's id, or whom a message went to
	Again  bool   // the key was used before
	Became string // for the log, in place of ResultOK
}

// Ask is a request whose right and fields were checked.
type Ask struct {
	Args json.RawMessage // only the fields that the operation lists
	Key  string          // unique to the computer and the request of a write; empty for a read
	May  []Right         // all that the asker may do
}

// Handler does one operation as the person of this computer.
type Handler func(ctx context.Context, a Ask) (Done, error)

// Host is the computer that is seen and written to.
type Host struct {
	// Rights says what a computer may do here now. It is asked for each request.
	Rights func(ctx context.Context, computer string) ([]Right, error)
	// Handlers has one for each operation of Ops.
	Handlers map[string]Handler
	// Refusal is the text of an error that the asker can correct.
	Refusal func(error) (text string, ok bool)
	Note    func(ctx context.Context, l Line) error
	Now     func() time.Time
}

var (
	notAllowed = Reply{Error: "not allowed", Code: CodeNotAllowed}
	unknownOp  = Reply{Error: "that computer does not know this operation: its a2p2 is another version", Code: CodeUnknownOp}
	tooBig     = Reply{Error: "this is too much for one answer: ask for less", Code: CodeTooBig}
	failed     = Reply{Error: "a2p2 on that computer could not do this; its daemon.log says why", Code: CodeFailed}
)

// NewServe answers the requests of other computers. Nothing but Ops can be
// asked, and it has no way to a third computer.
func NewServe(h Host) Serve {
	sv := newServer(h)
	return func(ctx context.Context, from string, q Request) Reply {
		return sv.serve(ctx, from, q, Timeout, func(op Op) Handler { return h.Handlers[op.Name] })
	}
}

func newServer(h Host) *server { return &server{h: h, noted: map[Line]string{}} }

type server struct {
	h     Host
	mu    sync.Mutex
	noted map[Line]string // the day a line that repeats was written last
}

// serve checks the request, has the handler that do names for it carry it out,
// and notes it, within limit.
func (sv *server) serve(ctx context.Context, from string, q Request, limit time.Duration, do func(Op) Handler) Reply {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	op, known := Find(q.Op)
	name := op.Name
	if !known {
		name = "unknown"
	}
	reply, done := sv.answer(ctx, from, op, q, do)
	l := Line{Computer: from, Op: name, About: done.About, Result: ResultOK}
	switch {
	case reply.Code != "":
		l.Result = reply.Code
	case done.Again:
		l.Result = ResultRepeated
	case done.Became != "":
		l.Result = done.Became
	}
	// A refused status is how a computer finds out that it may ask nothing here.
	if !(op.Name == "status" && l.Result == CodeNotAllowed) {
		sv.note(ctx, l, op.Acts && l.Did())
	}
	return reply
}

func (sv *server) answer(ctx context.Context, from string, op Op, q Request, do func(Op) Handler) (Reply, Done) {
	rights, err := sv.h.Rights(ctx, from)
	switch {
	case err != nil:
		slog.Error("remote control: reading the rights", "err", err)
		return failed, Done{}
	case len(rights) == 0:
		return notAllowed, Done{}
	case op.Name == "":
		return unknownOp, Done{}
	case !slices.Contains(rights, op.Needs):
		return notAllowed, Done{}
	case len(q.Args) > MaxArgs:
		return tooBig, Done{}
	}
	args, bad := fieldsOf(op, q)
	if bad != "" {
		return Reply{Error: bad, Code: CodeBadRequest}, Done{}
	}
	key := ""
	if op.Needs == Write {
		key = from + " " + q.Key
	}
	done, err := do(op)(ctx, Ask{Args: args, Key: key, May: rights})
	if err != nil {
		var other *Refused // of the computer behind this one
		if errors.As(err, &other) {
			return Reply{Error: other.Msg, Code: other.Code}, Done{About: done.About}
		}
		if text, ok := sv.h.Refusal(err); ok {
			return Reply{Error: text, Code: CodeBadRequest}, Done{}
		}
		slog.Error("remote control", "op", op.Name, "err", err)
		return failed, Done{}
	}
	b, err := json.Marshal(done.Result)
	switch {
	case err != nil:
		slog.Error("remote control", "op", op.Name, "err", err)
		return failed, Done{}
	case len(b) > MaxResult && !op.Acts: // what is done must not look refused
		return tooBig, Done{}
	}
	return Reply{Result: b}, done
}

// fieldsOf checks a request against its operation. Names count as written:
// encoding/json would take "Text" for text.
func fieldsOf(op Op, q Request) (args json.RawMessage, bad string) {
	if op.Needs == Write && (q.Key == "" || len(q.Key) > MaxKey) {
		return nil, "a write needs a key, so that a repeated one is done once"
	}
	in := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(q.Args)) > 0 {
		if err := json.Unmarshal(q.Args, &in); err != nil {
			return nil, "the arguments are not a JSON object"
		}
	}
	listed := strings.Fields(op.Fields)
	for name := range in {
		if !slices.Contains(listed, name) {
			return nil, fmt.Sprintf("%s takes no %.40q from another computer", op.Name, name)
		}
	}
	args, err := json.Marshal(in)
	if err != nil {
		return nil, "the arguments are not a JSON object"
	}
	return args, ""
}

// note writes a line of the log: each write that was done, and anything else
// once a day. A page that asks every few seconds must neither wear the disk
// nor push the writes out of the log.
func (sv *server) note(ctx context.Context, l Line, always bool) {
	if day := sv.h.Now().UTC().Format(time.DateOnly); !always {
		sv.mu.Lock()
		said := sv.noted[l] == day
		if !said {
			maps.DeleteFunc(sv.noted, func(_ Line, on string) bool { return on != day })
			if len(sv.noted) >= maxNoted {
				clear(sv.noted)
			}
			sv.noted[l] = day
		}
		sv.mu.Unlock()
		if said {
			return
		}
	}
	// The asker may be gone; what it did is noted all the same.
	if err := sv.h.Note(context.WithoutCancel(ctx), l); err != nil {
		slog.Error("remote control: writing the log", "op", l.Op, "err", err)
	}
}
