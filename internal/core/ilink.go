package core

import (
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

// The inspectable link (DESIGN section C, PROTOCOL section 11): plain HTTPS
// that an intermediary may read, with every request and response signed by
// the sender's composite machine key over the exact AUTH octets it sends.
// This file holds the AUTH objects, their field rules, the signatures and
// the limits; ilink_envelope.go reads and writes the envelope and
// ilink_file.go the file route's parameters. Nothing here does I/O beyond
// the readers and writers its callers pass in.

const (
	ILinkRequestDomain  = "a2p2 link request v3"  // 20 bytes
	ILinkResponseDomain = "a2p2 link response v3" // 21 bytes
	ILinkAuthMax        = 6144                    // bytes of AUTH in every message
	ILinkSigChars       = 6300                    // Base64 characters of SIG (SignatureSize bytes)
	ILinkHeadMax        = 12500                   // prefix + AUTH + SIG + separators
	ILinkWindow         = 120 * time.Second       // freshness of t, either way
	ILinkChunkMax       = 1 << 20                 // bytes of one CHUNK
	ILinkEnvelopeSlack  = 12500                   // added to a message's BODY (+CHUNK) limit: the entity limit
	ILinkHintMax        = 256                     // bytes of an unsigned error a client reads
	ILinkErrorMax       = 1024                    // bytes of an unsigned error in all
	ILinkFileParamsMax  = 1024                    // bytes of a file route's BODY, either direction
	ILinkHelloAnswerMax = 256                     // bytes of a hello answer's BODY
	ILinkDetailMax      = 200                     // bytes of an error BODY's detail
	ILinkRetryAfterMax  = 60                      // seconds of ra, at most
	ILinkRequestHeaders = 8 << 10                 // request header bytes a server reads
	ILinkAnswerHeaders  = 16 << 10                // response header bytes a client reads
	ILinkNonceHexLen    = 32                      // hex digits of n
	ILinkRunHexLen      = 32                      // hex digits of run
)

// The four routes, as `r` names them and as `<prefix>/l/v3/<route>` serves
// them.
const (
	ILinkHello = "hello"
	ILinkPull  = "pull"
	ILinkJoin  = "join"
	ILinkFile  = "file"
)

// ILinkHelloRequestBody is the one BODY a hello request carries.
const ILinkHelloRequestBody = "{}"

// Why a link message is refused. A refusal never quotes the input.
// ErrILinkMalformed is a server's 400 `bad_request` before BODY and a
// client's unsigned or unusable answer; ErrILinkTooLarge is a BODY, file
// parameters or CHUNK past its limit (413 `too_large` at step 9);
// ErrILinkTruncated is a message that ended early.
var (
	ErrILinkMalformed = errors.New("core: link message malformed")
	ErrILinkTooLarge  = errors.New("core: link message too large")
	ErrILinkTruncated = errors.New("core: link message cut short")
)

func ilinkBad(what string) error { return fmt.Errorf("%w: %s", ErrILinkMalformed, what) }

// ILinkRequestAuth is a request's AUTH (PROTOCOL 11.4). V is always 3.
// A zero string or ChunkLen is an absent field.
type ILinkRequestAuth struct {
	Route     string // r
	Aud       string // aud: the server's node id
	Nonce     string // n: 32 lowercase hex
	Time      string // t: PROTOCOL 0 time
	Node      string // node: the requester; absent on hello
	Run       string // run: the server's run; absent on hello
	BodyHash  string // h; absent on hello
	ChunkHash string // ch: file upload only
	Key       string // key: Base64 composite public key hashing to Node
	ChunkLen  int64  // cl: file upload only, 1 to ILinkChunkMax
}

// ILinkResponseAuth is a response's AUTH (PROTOCOL 11.7). V is always 3.
// A zero string or number is an absent field.
type ILinkResponseAuth struct {
	Route      string // r: the route served
	Node       string // node: the server
	Aud        string // aud: the requester; absent on hello
	ReqHash    string // rh: ILinkHash of the request's AUTH octets
	Time       string // t: the server's acceptance clock
	Run        string // run: the server's run
	BodyHash   string // h
	ChunkHash  string // ch: a fetched chunk only
	Key        string // key: hello only, the server's public key
	Status     int    // st: the HTTP status sent, 200 to 599
	ChunkLen   int64  // cl: a fetched chunk only
	RetryAfter int    // ra: seconds, 1 to 60
}

// The field rules. R required, O optional, F forbidden.
type ilinkRule uint8

const (
	ilinkF ilinkRule = iota
	ilinkO
	ilinkR
)

// requestRule is PROTOCOL 11.4's matrix. On `file`, `ch` and `cl` are
// optional here and must come together; the server pairs them with the
// parameters' op at step 9, since AUTH cannot see BODY.
func requestRule(route, field string) ilinkRule {
	switch field {
	case "v", "r", "aud", "n", "t":
		return ilinkR
	case "node", "run", "h":
		if route == ILinkHello {
			return ilinkF
		}
		return ilinkR
	case "ch", "cl":
		if route == ILinkFile {
			return ilinkO
		}
		return ilinkF
	case "key":
		switch route {
		case ILinkHello:
			return ilinkF
		case ILinkJoin:
			return ilinkR
		}
		return ilinkO
	}
	return ilinkF
}

// responseRule is PROTOCOL 11.7's matrix, with the status it depends on.
func responseRule(route string, st int, field string) ilinkRule {
	hello := route == ILinkHello
	switch field {
	case "v", "r", "node", "rh", "st", "t", "run", "h":
		return ilinkR
	case "aud":
		if hello {
			return ilinkF
		}
		return ilinkR
	case "key":
		if hello {
			return ilinkR
		}
		return ilinkF
	case "ch", "cl":
		// A chunk comes only with a file answer of 200 or 206. AUTH cannot
		// see the operation: a get's 200 needs one and a put's 200 has
		// none, which CheckILinkFileAnswer enforces with the BODY.
		switch {
		case route == ILinkFile && st == 206:
			return ilinkR
		case route == ILinkFile && st == 200:
			return ilinkO
		}
		return ilinkF
	case "ra":
		switch {
		case hello:
			return ilinkF
		case st == 429 || st == 503 || route == ILinkFile && st == 202:
			return ilinkR
		}
		return ilinkF
	}
	return ilinkF
}

var (
	ilinkRequestFields  = []string{"v", "r", "aud", "n", "t", "node", "run", "h", "ch", "cl", "key"}
	ilinkResponseFields = []string{"v", "r", "node", "aud", "rh", "st", "t", "run", "h", "ch", "cl", "ra", "key"}
)

func isILinkRoute(s string) bool {
	return s == ILinkHello || s == ILinkPull || s == ILinkJoin || s == ILinkFile
}

func isTime(s string) bool       { _, ok := parseTime(s); return ok }
func isILinkNonce(s string) bool { return isHex(s, ILinkNonceHexLen) }
func isILinkRun(s string) bool   { return isHex(s, ILinkRunHexLen) }
func isILinkKeyText(s string) bool {
	if len(s) != base64.StdEncoding.EncodedLen(PublicKeySize) {
		return false
	}
	raw, ok := decodeBase64([]byte(s))
	return ok && len(raw) == PublicKeySize
}

// intIn reads an Integer (PROTOCOL 0) within lo..hi.
func intIn(v jvalue, lo, hi int64) (int64, bool) {
	n, ok := v.integer()
	return n, ok && n >= lo && n <= hi
}

// authObject is the strict parse every AUTH, parameters and answer object
// goes through: at most max bytes, one strict-JSON object (PROTOCOL 0, as
// CheckStrictObject checks it).
func authObject(b []byte, max int) (jvalue, error) {
	if len(b) > max {
		return jvalue{}, ilinkBad("size")
	}
	v, err := parseStrict(b)
	if err != nil || v.kind != jObject {
		return jvalue{}, ilinkBad("json")
	}
	return v, nil
}

// checkMatrix applies rule to every field of fields, given which are
// present.
func checkMatrix(fields []string, present map[string]bool, rule func(string) ilinkRule) error {
	for _, f := range fields {
		switch rule(f) {
		case ilinkR:
			if !present[f] {
				return ilinkBad("missing " + f)
			}
		case ilinkF:
			if present[f] {
				return ilinkBad("forbidden " + f)
			}
		}
	}
	return nil
}

// ParseILinkRequestAuth checks a request's AUTH octets: strict JSON of at
// most ILinkAuthMax bytes, no unknown field, every value in its format and
// the matrix of PROTOCOL 11.4 for its route. A `key` is checked only for
// its Base64 form and length; ILinkRequestKey parses it.
// The caller still checks `r` against the route served and everything
// that needs state (aud, run, t, nonce).
func ParseILinkRequestAuth(b []byte) (ILinkRequestAuth, error) {
	v, err := authObject(b, ILinkAuthMax)
	if err != nil {
		return ILinkRequestAuth{}, err
	}
	var a ILinkRequestAuth
	present := map[string]bool{}
	for _, m := range v.obj {
		ok := true
		switch m.key {
		case "v":
			_, ok = intIn(m.val, WireVersion, WireVersion)
		case "r":
			a.Route, ok = strOf(m.val, isILinkRoute)
		case "aud":
			a.Aud, ok = strOf(m.val, isNode)
		case "n":
			a.Nonce, ok = strOf(m.val, isILinkNonce)
		case "t":
			a.Time, ok = strOf(m.val, isTime)
		case "node":
			a.Node, ok = strOf(m.val, isNode)
		case "run":
			a.Run, ok = strOf(m.val, isILinkRun)
		case "h":
			a.BodyHash, ok = strOf(m.val, isHash)
		case "ch":
			a.ChunkHash, ok = strOf(m.val, isHash)
		case "cl":
			a.ChunkLen, ok = intIn(m.val, 1, ILinkChunkMax)
		case "key":
			a.Key, ok = strOf(m.val, isILinkKeyText)
		default:
			return ILinkRequestAuth{}, ilinkBad("unknown field")
		}
		if !ok {
			return ILinkRequestAuth{}, ilinkBad("bad " + m.key)
		}
		present[m.key] = true
	}
	if !present["r"] {
		return ILinkRequestAuth{}, ilinkBad("missing r")
	}
	if err := checkMatrix(ilinkRequestFields, present, func(f string) ilinkRule { return requestRule(a.Route, f) }); err != nil {
		return ILinkRequestAuth{}, err
	}
	if present["ch"] != present["cl"] {
		return ILinkRequestAuth{}, ilinkBad("ch without cl")
	}
	return a, nil
}

// ILinkRequestKey parses a request's `key` and checks that it hashes to
// its `node`. ParseILinkRequestAuth checks only the key's Base64 form and
// length, so that a server parses the key once, after its cheap checks
// (PROTOCOL 11.5, step 4), and only when it does not hold node's key.
func ILinkRequestKey(a ILinkRequestAuth) (*PublicKey, error) {
	if a.Key == "" {
		return nil, ilinkBad("missing key")
	}
	p, err := ParseILinkKey(a.Key)
	if err != nil || !KeyMatchesNode(p, a.Node) {
		return nil, ilinkBad("key not node")
	}
	return p, nil
}

// ParseILinkResponseAuth checks a response's AUTH octets: strict JSON of
// at most ILinkAuthMax bytes, no unknown field, every value in its format
// and the matrix of PROTOCOL 11.7 for its route and status. A hello
// answer's `key` must hash to its `node`. The caller still checks `r`,
// `rh` (Answers), `node`, `aud`, `st` and `run` against its attempt.
func ParseILinkResponseAuth(b []byte) (ILinkResponseAuth, error) {
	v, err := authObject(b, ILinkAuthMax)
	if err != nil {
		return ILinkResponseAuth{}, err
	}
	var a ILinkResponseAuth
	present := map[string]bool{}
	for _, m := range v.obj {
		ok := true
		var n int64
		switch m.key {
		case "v":
			_, ok = intIn(m.val, WireVersion, WireVersion)
		case "r":
			a.Route, ok = strOf(m.val, isILinkRoute)
		case "node":
			a.Node, ok = strOf(m.val, isNode)
		case "aud":
			a.Aud, ok = strOf(m.val, isNode)
		case "rh":
			a.ReqHash, ok = strOf(m.val, isHash)
		case "st":
			n, ok = intIn(m.val, 200, 599)
			a.Status = int(n)
		case "t":
			a.Time, ok = strOf(m.val, isTime)
		case "run":
			a.Run, ok = strOf(m.val, isILinkRun)
		case "h":
			a.BodyHash, ok = strOf(m.val, isHash)
		case "ch":
			a.ChunkHash, ok = strOf(m.val, isHash)
		case "cl":
			a.ChunkLen, ok = intIn(m.val, 1, ILinkChunkMax)
		case "ra":
			n, ok = intIn(m.val, 1, ILinkRetryAfterMax)
			a.RetryAfter = int(n)
		case "key":
			a.Key, ok = strOf(m.val, isILinkKeyText)
		default:
			return ILinkResponseAuth{}, ilinkBad("unknown field")
		}
		if !ok {
			return ILinkResponseAuth{}, ilinkBad("bad " + m.key)
		}
		present[m.key] = true
	}
	if !present["r"] || !present["st"] {
		return ILinkResponseAuth{}, ilinkBad("missing r or st")
	}
	if err := checkMatrix(ilinkResponseFields, present, func(f string) ilinkRule { return responseRule(a.Route, a.Status, f) }); err != nil {
		return ILinkResponseAuth{}, err
	}
	if present["ch"] != present["cl"] {
		return ILinkResponseAuth{}, ilinkBad("ch without cl")
	}
	if a.Key != "" {
		if p, err := ParseILinkKey(a.Key); err != nil || !KeyMatchesNode(p, a.Node) {
			return ILinkResponseAuth{}, ilinkBad("key not node")
		}
	}
	return a, nil
}

// Encode is the compact AUTH a requester signs and sends, fields in the
// order of PROTOCOL 11.4. It refuses what ParseILinkRequestAuth would,
// and a key that ILinkRequestKey refuses.
func (a ILinkRequestAuth) Encode() ([]byte, error) {
	var w jwriter
	w.int("v", WireVersion)
	w.str("r", a.Route)
	w.str("aud", a.Aud)
	w.str("n", a.Nonce)
	w.str("t", a.Time)
	w.str("node", a.Node)
	w.str("run", a.Run)
	w.str("h", a.BodyHash)
	w.str("ch", a.ChunkHash)
	w.int("cl", a.ChunkLen)
	w.str("key", a.Key)
	out := w.end()
	if _, err := ParseILinkRequestAuth(out); err != nil {
		return nil, err
	}
	if a.Key != "" {
		if _, err := ILinkRequestKey(a); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Encode is the compact AUTH a server signs and sends, fields in the order
// of PROTOCOL 11.7. It refuses what ParseILinkResponseAuth would.
func (a ILinkResponseAuth) Encode() ([]byte, error) {
	var w jwriter
	w.int("v", WireVersion)
	w.str("r", a.Route)
	w.str("node", a.Node)
	w.str("aud", a.Aud)
	w.str("rh", a.ReqHash)
	w.int("st", int64(a.Status))
	w.str("t", a.Time)
	w.str("run", a.Run)
	w.str("h", a.BodyHash)
	w.str("ch", a.ChunkHash)
	w.int("cl", a.ChunkLen)
	w.int("ra", int64(a.RetryAfter))
	w.str("key", a.Key)
	out := w.end()
	if _, err := ParseILinkResponseAuth(out); err != nil {
		return nil, err
	}
	return out, nil
}

// Answers reports, in constant time, whether a's `rh` is the hash of the
// request AUTH octets reqAuth: the response answers that request.
func (a ILinkResponseAuth) Answers(reqAuth []byte) bool {
	return len(a.ReqHash) == HashHexLen &&
		subtle.ConstantTimeCompare([]byte(a.ReqHash), []byte(ILinkHash(reqAuth))) == 1
}

// SignILinkRequest signs a request's AUTH octets under ILinkRequestDomain:
// SignatureSize (4,723) bytes.
func SignILinkRequest(k *PrivateKey, auth []byte) ([]byte, error) {
	return signILink(k, ILinkRequestDomain, auth)
}

// VerifyILinkRequest reports whether sig is k's signature of a request's
// AUTH octets, both halves.
func VerifyILinkRequest(k *PublicKey, auth, sig []byte) bool {
	return len(auth) <= ILinkAuthMax && k.Verify(ILinkRequestDomain, auth, sig)
}

// SignILinkResponse signs a response's AUTH octets under
// ILinkResponseDomain.
func SignILinkResponse(k *PrivateKey, auth []byte) ([]byte, error) {
	return signILink(k, ILinkResponseDomain, auth)
}

// VerifyILinkResponse reports whether sig is k's signature of a response's
// AUTH octets, both halves.
func VerifyILinkResponse(k *PublicKey, auth, sig []byte) bool {
	return len(auth) <= ILinkAuthMax && k.Verify(ILinkResponseDomain, auth, sig)
}

func signILink(k *PrivateKey, domain string, auth []byte) ([]byte, error) {
	if k == nil || len(auth) == 0 || len(auth) > ILinkAuthMax {
		return nil, ilinkBad("auth to sign")
	}
	return k.Sign(domain, auth)
}

// ILinkHash is SHA-384 as 96 lowercase hex: `h` of BODY, `ch` of CHUNK and
// `rh` of a request's AUTH, each over the exact octets.
func ILinkHash(b []byte) string { return HashHex(b) }

// ILinkKey is p as AUTH's `key` carries it: Base64 of the composite key
// ("" for nil, an absent key).
func ILinkKey(p *PublicKey) string {
	if p == nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(p.raw)
}

// ParseILinkKey reads AUTH's `key`: strict Base64 (PROTOCOL 0) of a
// composite public key.
func ParseILinkKey(s string) (*PublicKey, error) {
	if len(s) != base64.StdEncoding.EncodedLen(PublicKeySize) {
		return nil, ErrBadKey
	}
	raw, ok := decodeBase64([]byte(s))
	if !ok || len(raw) != PublicKeySize {
		return nil, ErrBadKey
	}
	return ParsePublicKey(raw)
}

// ILinkTime is t as AUTH's `t` carries it (PROTOCOL 0).
func ILinkTime(t time.Time) string { return formatTime(t) }

// ParseILinkTime reads AUTH's `t`.
func ParseILinkTime(s string) (time.Time, bool) { return parseTime(s) }

// ILinkBodyMax is the most bytes of BODY a message may carry (PROTOCOL
// 11.3), by route and direction; 0 for an unknown route. A file message's
// CHUNK has its own limit, ILinkChunkMax.
func ILinkBodyMax(route string, answer bool) int64 {
	switch route {
	case ILinkHello:
		if answer {
			return ILinkHelloAnswerMax
		}
		return int64(len(ILinkHelloRequestBody))
	case ILinkPull:
		if answer {
			return 8 << 20 // PROTOCOL 4.2
		}
		return 4 << 20 // PROTOCOL 4.1
	case ILinkJoin:
		if answer {
			return 12 << 20 // what the pinned join client reads
		}
		return 16 << 10 // PROTOCOL 5.3
	case ILinkFile:
		return ILinkFileParamsMax
	}
	return 0
}

// ILinkEntityMax is the most bytes of a whole signed HTTP body (PROTOCOL
// 11.3), by route and direction; 0 for an unknown route.
func ILinkEntityMax(route string, answer bool) int64 {
	switch route {
	case ILinkHello:
		if answer {
			return 16 << 10
		}
		return 7 << 10
	case ILinkFile:
		return ILinkFileParamsMax + ILinkChunkMax + ILinkEnvelopeSlack
	}
	if n := ILinkBodyMax(route, answer); n > 0 {
		return n + ILinkEnvelopeSlack
	}
	return 0
}
