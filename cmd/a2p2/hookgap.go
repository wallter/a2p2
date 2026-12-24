package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
)

const (
	hookCallFor  = 3 * time.Second // one hook's call of the daemon
	hookInputMax = 1 << 20
)

// hookAgent asks the daemon for the agent whose mail the wake hook is to wait
// for, if any. A turn may end while the daemon is replaced, so it asks again
// for as long as a restart may take, in all, and never starts one itself. Longer would
// keep a hook waiting for a session that never used a2p2.
func (c *cmd) hookAgent(cl *localapi.Client, name string, wake daemon.Wake, stdin *json.Decoder) (agent string, call harness.WakeCall) {
	pace := c.pace.filled()
	within, done := context.WithTimeout(c.ctx, pace.gone)
	defer done()
	in, ok := readInput(within, stdin, hookCallFor)
	if !ok {
		return "", call
	}
	call = harness.ReadWakeCall(in)
	for {
		var out strings.Builder
		ctx, cancel := context.WithTimeout(within, hookCallFor)
		err := harness.HookWith(ctx, cl, name, harness.WakeEvent, *c.as, wake, bytes.NewReader(in), &out)
		cancel()
		if err == nil || !unreachable(err) || within.Err() != nil {
			return out.String(), call
		}
		select {
		case <-within.Done():
			return "", call
		case <-time.After(min(pace.retry, time.Second)):
		}
	}
}

// hookInput decodes what a harness writes to a hook: one JSON value, and from a
// plugin one more for each wake.
func (c *cmd) hookInput() *json.Decoder {
	return json.NewDecoder(io.LimitReader(c.stdin(), hookInputMax))
}

// readInput reads a hook's JSON input. A harness may leave the pipe open.
func readInput(ctx context.Context, stdin *json.Decoder, within time.Duration) ([]byte, bool) {
	read := make(chan json.RawMessage, 1)
	go func() {
		var in json.RawMessage
		_ = stdin.Decode(&in)
		read <- in
	}()
	select {
	case in := <-read:
		return in, len(in) > 0
	case <-time.After(within):
	case <-ctx.Done():
	}
	return nil, false
}
