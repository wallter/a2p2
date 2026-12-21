package peer

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

type connKey struct{}

func strangerRequest(r *http.Request) bool {
	lc, ok := r.Context().Value(connKey{}).(*limitConn)
	return ok && lc.stranger()
}

func requestKey(r *http.Request) *core.PublicKey {
	lc, ok := r.Context().Value(connKey{}).(*limitConn)
	if !ok {
		return nil
	}
	lc.mu.Lock()
	defer lc.mu.Unlock()
	return lc.proven
}

func requestNode(r *http.Request) string {
	if k := requestKey(r); k != nil {
		return k.NodeID()
	}
	return ""
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.code == 0 && code >= 200 {
		s.code = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(p []byte) (int, error) {
	if s.code == 0 {
		s.code = http.StatusOK
	}
	return s.ResponseWriter.Write(p)
}

type InboundHandler interface {
	Inbound(from, local string)
}

func routineStatus(code int) bool {
	return code == http.StatusOK || code == http.StatusNoContent || code == http.StatusPartialContent
}

func guard(lims limiters, next http.Handler, in func(from, local string)) http.Handler {
	said := newPullLimiter(logRatePerSec, logBurst)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, from := time.Now(), requestNode(r)
		strange, busy := false, false
		if lc, ok := r.Context().Value(connKey{}).(*limitConn); ok {
			strange = lc.classify()
			if busy = !lc.begin(strange); !busy {
				defer lc.end()
			}
		}
		if strange {
			w.Header().Set("Connection", "close")
		}
		lim := lims.of(strange)
		if in != nil && from != "" && !strange {
			local := ""
			if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
				local = a.String()
			}
			in(from, local)
		}
		sw := &statusWriter{ResponseWriter: w}
		switch {
		case from == "" && r.URL.Path == pathPullV3:
			pullRefuse(sw, &node.PullError{Status: http.StatusForbidden, Code: node.CodeNotMember})
		case from == "":
			http.Error(sw, "no client identity", http.StatusForbidden)
		case busy:
			if r.URL.Path == pathPullV3 {
				pullRefuse(sw, &node.PullError{Status: http.StatusTooManyRequests, Code: node.CodeRateLimited,
					Detail: "concurrent", RetryAfter: time.Second})
			} else {
				w.Header().Set("Retry-After", "1")
				http.Error(sw, "one request at a time", http.StatusTooManyRequests)
			}
		case r.URL.Path != pathJoinV3 && !isFileRoute(r.URL.Path) && !isSecretRoute(r.URL.Path) && !lim.allow(from):
			if r.URL.Path == pathPullV3 {
				pullRefuse(sw, &node.PullError{Status: http.StatusTooManyRequests, Code: node.CodeRateLimited,
					RetryAfter: time.Second})
			} else {
				http.Error(sw, "slow down", http.StatusTooManyRequests)
			}
		default:
			next.ServeHTTP(sw, r)
		}
		lvl := slog.LevelDebug
		var outcome slog.Attr
		if sw.code == 0 {
			if r.Context().Err() != nil {

				outcome = slog.String("outcome", "canceled")
			} else {
				sw.code = http.StatusOK
			}
		} else if !routineStatus(sw.code) && !strange {
			if ok, _ := said.take(from); ok {
				lvl = slog.LevelInfo
			}
		}
		path := r.URL.Path
		if isSecretRoute(path) {
			path = pathSecretV3
		}
		if len(path) > 64 {
			path = path[:64]
		}
		slog.LogAttrs(r.Context(), lvl, "peer request", slog.String("from", core.ShortNode(from)),
			slog.String("route", path), slog.Int("status", sw.code),
			slog.Int64("ms", time.Since(start).Milliseconds()), outcome)
	})
}
