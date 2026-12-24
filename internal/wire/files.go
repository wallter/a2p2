package wire

import (
	"context"
	"io"
	"time"
)

const (
	FileNotYet = "not_yet"
	FileGaveUp = "gave_up"
)

const (
	CodeNotHeld  = "not_held"
	CodeBadRange = "bad_range"
)

type FileGet struct {
	Room, Msg, SHA384 string
	Offset            int64
}

type FileReply struct {
	Status int

	Total, Offset, Length int64
	Body                  io.ReadCloser
	State                 string
	RetryAfter            time.Duration
}

type FilePut struct {
	Room, Msg, SHA384     string
	Offset, Length, Total int64
}

type FileTransport interface {
	GetFile(ctx context.Context, peer string, q FileGet) (*FileReply, error)
	PutFile(ctx context.Context, peer string, q FilePut, body io.Reader) (status int, have int64, err error)
	CanDial(peer string) bool
}

type FileServe struct {
	Status                int
	Total, Offset, Length int64
	Body                  io.ReadCloser
	State                 string
	RetryAfter            time.Duration

	Done   <-chan struct{}
	Limits RateLimits
}

var ErrNotHeldFile = &PullError{Status: 404, Code: CodeNotHeld}
