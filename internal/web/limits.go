package web

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/remote"
)

// The limits of a server that a browser talks to: the page's and the door's.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 30 * time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 16 << 10

	// WriteTimeout covers a whole request: reading it, the longest call and, for at
	// least 20 s, a reader that is slow to take the answer. A file being downloaded
	// has a deadline of its own.
	WriteTimeout = readTimeout + remote.AskTimeout + 20*time.Second
)

// NewServer makes the server for a listener that browsers reach.
func NewServer(h http.Handler, writeTimeout time.Duration, base func(net.Listener) context.Context) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: readHeaderTimeout, ReadTimeout: readTimeout, WriteTimeout: writeTimeout,
		IdleTimeout: idleTimeout, MaxHeaderBytes: maxHeaderBytes, BaseContext: base}
}

// AskLimit is how long a call to another computer may take. The page asks the
// small status first and gives up on it after 15 s (session.js), so that a line
// that is dead shows soon: here it ends before that.
func AskLimit(op string) time.Duration {
	if op == "status" {
		return remote.Timeout
	}
	return remote.AskTimeout
}
