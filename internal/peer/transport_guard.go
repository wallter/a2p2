package peer

// The request guard: the identity a request proved, and the rate limit
// and access log every request passes.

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

// strangerRequest says whether r came on a connection whose key shares no
// room here.
func strangerRequest(r *http.Request) bool {
	lc, ok := r.Context().Value(connKey{}).(*limitConn)
	return ok && lc.stranger()
}

// requestKey is the identity r's connection proved in its session proof,
// kept with the connection (Serve's ConnContext); nil on a connection that
// proved none. Nothing in the request can change it.
func requestKey(r *http.Request) *core.PublicKey {
	lc, ok := r.Context().Value(connKey{}).(*limitConn)
	if !ok {
		return nil
	}
	lc.mu.Lock()
	defer lc.mu.Unlock()
	return lc.proven
}

// requestNode is the authenticated node id: requestKey's, "" if none.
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

// statusWriter remembers the status code for the access log.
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

// InboundHandler, if the handler has it, is told of every request whose
// TLS client key is known: the key and the local address it arrived on.
type InboundHandler interface {
	Inbound(from, local string)
}

// guard rate-limits per authenticated node and logs every request (never
// bodies). A key that shares no room here has its own buckets, so strangers can
// never fill the members' table; a stranger's connection serves one
// request at a time, and every response to one closes it. Refusals are logged at Info only for members, a few a
// minute each; the rest at Debug, so that a flood cannot fill the log.
func guard(lims limiters, next http.Handler, in func(from, local string)) http.Handler {
	said := newPullLimiter(logRatePerSec, logBurst)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, from := time.Now(), requestNode(r)
		strange, busy := false, false
		if lc, ok := r.Context().Value(connKey{}).(*limitConn); ok {
			strange = lc.classify() // the rooms now, not at the handshake
			if busy = !lc.begin(strange); !busy {
				defer lc.end()
			}
		}
		if strange {
			w.Header().Set("Connection", "close") // HTTP/2: a GOAWAY, then the connection ends when idle
		}
		lim := lims.of(strange)
		if in != nil && from != "" && !strange { // a stranger's keys never push a member out of the record (F25)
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
		case from == "": // unreachable with RequireAnyClientCert; refuse rather than trust
			http.Error(sw, "no client identity", http.StatusForbidden)
		case busy: // a second request at once on a stranger's connection, refused before its body is read
			if r.URL.Path == pathPullV3 {
				pullRefuse(sw, &node.PullError{Status: http.StatusTooManyRequests, Code: node.CodeRateLimited,
					Detail: "concurrent", RetryAfter: time.Second})
			} else {
				w.Header().Set("Retry-After", "1")
				http.Error(sw, "one request at a time", http.StatusTooManyRequests)
			}
		case r.URL.Path != pathJoinV3 && !isFileRoute(r.URL.Path) && !lim.allow(from): // join: by source address; files: their own bucket
			if r.URL.Path == pathPullV3 { // the pull exchange's refusals are its own (PROTOCOL 4.5)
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
				// No response started. Zero is only an access-log marker.
				outcome = slog.String("outcome", "canceled")
			} else {
				sw.code = http.StatusOK // implicit empty response
			}
		} else if sw.code != http.StatusOK && !strange {
			if ok, _ := said.take(from); ok {
				lvl = slog.LevelInfo
			}
		}
		path := r.URL.Path
		if len(path) > 64 {
			path = path[:64]
		}
		slog.LogAttrs(r.Context(), lvl, "peer request", slog.String("from", core.ShortNode(from)),
			slog.String("route", path), slog.Int("status", sw.code),
			slog.Int64("ms", time.Since(start).Milliseconds()), outcome)
	})
}
