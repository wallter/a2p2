package mcpshim

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log/slog"
	"regexp"
	"slices"

	"github.com/wallter/a2p2/internal/localapi"
)

const maxPending = 8

type pendingPage struct {
	token   string
	entries []localapi.SeenEntry
}

var seenToken = regexp.MustCompile(`^[0-9a-f]{10}$`)

func (sh *shim) hold(page []localapi.SeenEntry) (string, int) {
	sh.pendMu.Lock()
	defer sh.pendMu.Unlock()
	if sh.pending == nil {
		sh.pending = make([]pendingPage, 0, maxPending)
		var b [8]byte
		_, _ = rand.Read(b[:])
		sh.tokens = binary.BigEndian.Uint64(b[:])
	}

	sh.tokens++
	tok := fmt.Sprintf("%0*x", localapi.ToolSeenLen, sh.tokens&(1<<(4*localapi.ToolSeenLen)-1))
	var again int
	if n := len(sh.pending); n > 0 {
		last := sh.pending[n-1].entries
		if slices.Equal(last, page) {
			page, again = last, len(last)
		} else {
			again = sh.offeredBefore(page)
		}
	}
	if len(sh.pending) == maxPending {
		sh.pending = slices.Delete(sh.pending, 0, 1)
	}
	sh.pending = append(sh.pending, pendingPage{tok, page})
	return tok, again
}

func (sh *shim) offeredBefore(page []localapi.SeenEntry) int {
	if len(page) == 0 {
		return 0
	}
	remaining := make(map[localapi.SeenEntry]int, len(page))
	for _, e := range page {
		remaining[e]++
	}
	n := 0
	for _, p := range sh.pending {
		for _, e := range p.entries {
			if count := remaining[e]; count > 0 {
				n += count
				delete(remaining, e)
				if len(remaining) == 0 {
					return n
				}
			}
		}
	}
	return n
}

func (sh *shim) confirm(ctx context.Context, tok string, next *localapi.InboxReq) (res localapi.SeenResp, known bool, err error) {
	sh.pendMu.Lock()
	i := slices.IndexFunc(sh.pending, func(p pendingPage) bool { return p.token == tok })
	var page []localapi.SeenEntry
	if i >= 0 {
		page = sh.pending[i].entries
	}
	sh.pendMu.Unlock()
	if i < 0 {
		return res, false, nil
	}
	err = sh.call(ctx, func(agent string) error {
		res = localapi.SeenResp{}
		if next != nil {
			next.Agent = agent
		}
		return sh.c.Call(ctx, "seen", localapi.SeenReq{Agent: agent, Entries: page, Next: next}, &res)
	})
	if err != nil {
		slog.Warn("inbox receipt request failed", "code", localapi.RefusalOf(err).Code)
		return localapi.SeenResp{}, true, err
	}
	sh.pendMu.Lock()
	sh.pending = slices.DeleteFunc(sh.pending, func(p pendingPage) bool { return p.token == tok })
	sh.pendMu.Unlock()
	if res.Next == nil {
		res.Confirmed = 0
		for _, r := range res.Results {
			if r.OK {
				res.Confirmed++
			}
		}
	}
	return res, true, nil
}
