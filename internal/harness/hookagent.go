package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
)

const (
	hookCallFor  = 3 * time.Second // one hook's call of the daemon
	hookInputMax = 1 << 20
)

// hookAgent asks the daemon for the agent whose mail the wake hook is to wait
// for, if any. A turn may end while the daemon is replaced, so it asks again
// for as long as a restart may take, in all, and never starts one itself. Longer would
// keep a hook waiting for a session that never used a2p2.
func (r HookRun) hookAgent(ctx context.Context, cl *localapi.Client, wake daemon.Wake, stdin *json.Decoder) (agent, session string) {
	pace := r.Pace.Filled()
	within, done := context.WithTimeout(ctx, pace.Gone)
	defer done()
	in, ok := readInput(within, stdin, hookCallFor)
	if !ok {
		return "", ""
	}
	session = wakeSession(in)
	for {
		var out strings.Builder
		ctx, cancel := context.WithTimeout(within, hookCallFor)
		err := hookWith(ctx, cl, r.Harness, wakeEvent, r.Label, wake, bytes.NewReader(in), &out)
		cancel()
		if err == nil || !mailwait.Away(err) || within.Err() != nil {
			return out.String(), session
		}
		select {
		case <-within.Done():
			return "", session
		case <-time.After(min(pace.Retry, time.Second)):
		}
	}
}

// hookInput decodes what a harness writes to a hook: one JSON value, and from a
// plugin one more for each wake.
func (r HookRun) hookInput() *json.Decoder {
	return json.NewDecoder(io.LimitReader(r.Stdin, hookInputMax))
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
