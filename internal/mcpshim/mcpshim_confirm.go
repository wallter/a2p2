package mcpshim

// hold and confirm: the unconfirmed pages a session remembers, and the
// seen tokens that mark them read.

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"

	"github.com/wallter/a2p2/internal/localapi"
)

// maxPending is how many unconfirmed pages a session's server remembers;
// an older one is forgotten, and its messages, still unread, come again.
const maxPending = 8

// seenToken is the form of a seen token (hold).
var seenToken = regexp.MustCompile(`^[0-9a-f]{10}$`)

// hold remembers page, the keys and versions an inbox result listed, and
// returns the token that confirms it (localapi.ToolSeenLen characters).
func (sh *shim) hold(page []localapi.SeenEntry) string {
	sh.pendMu.Lock()
	defer sh.pendMu.Unlock()
	if sh.pending == nil {
		sh.pending = map[string][]localapi.SeenEntry{}
		var b [8]byte
		_, _ = rand.Read(b[:])
		sh.tokens = binary.BigEndian.Uint64(b[:])
	}
	// ToolSeenLen hex digits: a counter, so that no two pages of this
	// process share a token (it wraps only after 2^40 pages).
	sh.tokens++
	tok := fmt.Sprintf("%0*x", localapi.ToolSeenLen, sh.tokens&(1<<(4*localapi.ToolSeenLen)-1))
	sh.pending[tok] = page
	sh.order = append(sh.order, tok)
	for len(sh.order) > maxPending {
		delete(sh.pending, sh.order[0])
		sh.order = sh.order[1:]
	}
	return tok
}

// offeredBefore counts the entries of page, key and version, that an
// earlier result of this session listed and the model has not confirmed.
func (sh *shim) offeredBefore(page []localapi.SeenEntry) int {
	sh.pendMu.Lock()
	defer sh.pendMu.Unlock()
	held := map[localapi.SeenEntry]bool{}
	for _, p := range sh.pending {
		for _, e := range p {
			held[e] = true
		}
	}
	n := 0
	for _, e := range page {
		if held[e] {
			n++
		}
	}
	return n
}

// confirm marks seen the page tok stands for, and forgets it. n is how many
// of its messages the daemon confirmed. known is
// false when tok is not a page this server holds. What the daemon does
// not confirm (a version changed since, a room set aside) stays unread
// and comes again. When the confirmation fails the page is kept, so that
// the token can be passed again, and the error is returned.
func (sh *shim) confirm(ctx context.Context, tok string) (n int, known bool, err error) {
	sh.pendMu.Lock()
	page, ok := sh.pending[tok]
	sh.pendMu.Unlock()
	if !ok {
		return 0, false, nil
	}
	var res localapi.SeenResp
	err = sh.call(ctx, func(agent string) error {
		res = localapi.SeenResp{}
		return sh.c.Call(ctx, "seen", localapi.SeenReq{Agent: agent, Entries: page}, &res)
	})
	if err != nil {
		slog.Warn("marking messages seen failed", "err", err)
		return 0, true, err
	}
	sh.pendMu.Lock()
	defer sh.pendMu.Unlock()
	delete(sh.pending, tok)
	sh.order = slices.DeleteFunc(sh.order, func(t string) bool { return t == tok })
	for _, r := range res.Results {
		if r.OK {
			n++
		}
	}
	return n, true, nil
}

// roomArg names the room of a scoped inbox in the new-label note.
func roomArg(room string) string {
	if room == "" {
		return ", with room"
	}
	return ", room: " + strconv.Quote(room)
}
