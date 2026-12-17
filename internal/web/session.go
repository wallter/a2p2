package web

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	CodeLife = 30 * time.Second

	maxCodes    = 1024
	maxSessions = 32
)

type Sessions struct {
	mu           sync.Mutex
	now          func() time.Time
	codes        map[string]time.Time
	codeAge      []string
	traded       map[string]string
	sessions     map[string]session
	sessAge      []string
	lastPeerWarn time.Time
}

type session struct{ code, run string }

func NewSessions() *Sessions {
	return &Sessions{now: time.Now, codes: map[string]time.Time{},
		traded: map[string]string{}, sessions: map[string]session{}}
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hashOf(s string) string {
	h := sha512.Sum384([]byte(s))
	return hex.EncodeToString(h[:])
}

func (ss *Sessions) Link(addr string) string { return "http://" + addr + "/#c=" + ss.Code() }

func (ss *Sessions) Code() string {
	c := random(16)
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.prune()
	for len(ss.codeAge) >= maxCodes {
		delete(ss.codes, ss.codeAge[0])
		ss.codeAge = ss.codeAge[1:]
	}
	h := hashOf(c)
	ss.codes[h] = ss.now().Add(CodeLife)
	ss.codeAge = append(ss.codeAge, h)
	return c
}

func (ss *Sessions) prune() {
	now := ss.now()
	for len(ss.codeAge) > 0 {
		if exp, ok := ss.codes[ss.codeAge[0]]; ok && now.Before(exp) {
			return
		}
		delete(ss.codes, ss.codeAge[0])
		ss.codeAge = ss.codeAge[1:]
	}
}

const (
	tradeUnknown = iota + 1
	tradeReused
)

func (ss *Sessions) trade(code string) (tok, run string, why int) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.prune()
	ch := hashOf(code)
	if sh, ok := ss.traded[ch]; ok {
		ss.end(sh)
		return "", "", tradeReused
	}
	if _, ok := ss.codes[ch]; !ok {
		return "", "", tradeUnknown
	}
	delete(ss.codes, ch)
	for i, x := range ss.codeAge {
		if x == ch {
			ss.codeAge = append(ss.codeAge[:i], ss.codeAge[i+1:]...)
			break
		}
	}
	tok, run = random(24), random(16)
	sh := hashOf(tok)
	ss.add(sh, session{code: ch, run: run})
	ss.traded[ch] = sh
	return tok, run, 0
}

func (ss *Sessions) add(h string, s session) {
	for len(ss.sessAge) >= maxSessions {
		ss.end(ss.sessAge[0])
	}
	ss.sessions[h] = s
	ss.sessAge = append(ss.sessAge, h)
}

func (ss *Sessions) end(h string) {
	if s, ok := ss.sessions[h]; ok && s.code != "" {
		delete(ss.traded, s.code)
	}
	delete(ss.sessions, h)
	for i, x := range ss.sessAge {
		if x == h {
			ss.sessAge = append(ss.sessAge[:i], ss.sessAge[i+1:]...)
			break
		}
	}
}

func (ss *Sessions) valid(tok string) bool {
	_, ok := ss.runOf(tok)
	return ok
}

func (ss *Sessions) runOf(tok string) (string, bool) {
	if tok == "" {
		return "", false
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	s, ok := ss.sessions[hashOf(tok)]
	return s.run, ok
}

func (sv *server) session(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+r.Host {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "a link must be opened by the page itself (its exact Origin)"})
		return
	}
	if mt, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(strings.ToLower(mt)) != "application/json" {
		writeJSON(w, 415, map[string]string{"error": "content-type must be application/json"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}

	if uid, ok := peerOf(r); ok && uid != os.Getuid() && uid != 0 {
		if sv.ss.allowPeerWarn() {
			slog.Warn("another user of this computer tried to open the page with a link; refused", "uid", uid)
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this link was opened by another user of this computer; " +
			"only the user that runs this a2p2 daemon can open its page"})
		return
	}
	tok, run, why := sv.ss.trade(in.Code)
	switch why {
	case tradeUnknown:
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "this link has expired or was never valid; run `a2p2 ui` for a new one (a link works once, within " + CodeLife.String() + ")"})
		return
	case tradeReused:
		slog.Warn("a page link was used twice; the session its first use opened is ended")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "this link was used already, so the page that used it is signed out; run `a2p2 ui` for a new one. " +
			"If you did not open it twice, another program or user may have read the link"})
		return
	}
	writeJSON(w, 200, map[string]string{"session": tok, "run": run})
}

const peerWarnInterval = 10 * time.Second

func (ss *Sessions) allowPeerWarn() bool {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	now := ss.now()
	if !ss.lastPeerWarn.IsZero() && now.Sub(ss.lastPeerWarn) < peerWarnInterval {
		return false
	}
	ss.lastPeerWarn = now
	return true
}
