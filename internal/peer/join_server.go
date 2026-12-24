package peer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

const pathJoinV3 = "/p/v3/join"

var (
	maxJoinV2Body int64 = wire.MaxJoinRequestSize
	maxJoinV3Resp int64 = 12 << 20
)

type JoinHandler interface {
	Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) wire.JoinReply
}

type sourceLimit struct {
	mu            sync.Mutex
	now           func() time.Time
	addrs, groups *addrbook.Recent[sourceUse]
}

type sourceUse struct {
	read, admit, poll []time.Time
}

const (
	joinRead = iota
	joinAdmit
	joinPoll
)

var (
	maxJoinSources = 4096
	joinAdmits     = wire.OpensPerMinute
	joinPolls      = 30
	joinReads      = 2 * (wire.OpensPerMinute + 30)
	joinGroupShare = 4
)

func newSourceLimit() *sourceLimit {
	return &sourceLimit{now: time.Now, addrs: addrbook.NewRecent[sourceUse](maxJoinSources),
		groups: addrbook.NewRecent[sourceUse](maxJoinSources)}
}

func (u *sourceUse) of(kind int) (*[]time.Time, int) {
	switch kind {
	case joinRead:
		return &u.read, joinReads
	case joinAdmit:
		return &u.admit, joinAdmits
	}
	return &u.poll, joinPolls
}

func (l *sourceLimit) take(src string, kind int) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	group := addrbook.SourceGroup(src)
	type level struct {
		ts   *[]time.Time
		most int
	}
	var levels []level
	if a, err := netip.ParseAddr(src); err == nil && a.WithZone("").Unmap().String() != group {
		ts, most := l.addrs.Use(a.WithZone("").Unmap().String()).of(kind)
		levels = append(levels, level{ts, most})
	}
	ts, most := l.groups.Use(group).of(kind)
	if len(levels) > 0 {
		most *= joinGroupShare
	}
	levels = append(levels, level{ts, most})
	var wait time.Duration
	for _, v := range levels {
		*v.ts = slices.DeleteFunc(*v.ts, func(t time.Time) bool { return !now.Before(t.Add(time.Minute)) })
		if len(*v.ts) >= v.most {
			wait = max(wait, (*v.ts)[len(*v.ts)-v.most].Add(time.Minute).Sub(now))
		}
	}
	if wait > 0 {
		return false, wait
	}
	for _, v := range levels {
		*v.ts = append(*v.ts, now)
	}
	return true, 0
}

func (l *sourceLimit) allow(src string, poll bool) (bool, time.Duration) {
	if poll {
		return l.take(src, joinPoll)
	}
	return l.take(src, joinAdmit)
}

func joinOp(body []byte) string {
	var q struct {
		Op string `json:"op"`
	}
	_ = json.Unmarshal(body, &q)
	return q.Op
}

func joinV3Route(j JoinHandler) http.Handler {
	return strangerRoute(j.Handle, maxJoinV2Body, func(body []byte) bool { return joinOp(body) == wire.JoinPoll })
}

func strangerRoute(handle func(ctx context.Context, key *core.PublicKey, source string, body []byte) wire.JoinReply,
	maxBody int64, poll func(body []byte) bool) http.Handler {
	lim := newSourceLimit()
	limited := func(w http.ResponseWriter, wait time.Duration) {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": wire.CodeRateLimited})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		source, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			source = r.RemoteAddr
		}
		if ok, wait := lim.take(source, joinRead); !ok {
			limited(w, wait)
			return
		}
		if r.ContentLength > maxBody {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": wire.CodeTooLarge})
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": wire.CodeTooLarge})
			} else {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": wire.CodeBadRequest})
			}
			return
		}
		if ok, wait := lim.allow(source, poll(body)); !ok {
			limited(w, wait)
			return
		}

		rp := handle(r.Context(), requestKey(r), source, body)
		w.Header().Set("Content-Type", "application/json")
		if rp.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int((rp.RetryAfter+time.Second-1)/time.Second)))
		}
		w.WriteHeader(rp.Status)
		_, _ = w.Write(rp.Body)
	})
}
