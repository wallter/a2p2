package core

import (
	"strconv"
	"time"
	"unicode/utf8"
)

// The file route's BODY (PROTOCOL 11.8) and the hello answer's BODY
// (11.7). Unlike the pull and join BODY, which are the pinned routes'
// objects and keep their rules, these are new: no unknown field is
// accepted, and `offset` is the one known field that may hold zero.

// The two file operations.
const (
	ILinkGet = "get"
	ILinkPut = "put"
)

// ILinkFileParams is a file request's BODY. Total is a put's only.
type ILinkFileParams struct {
	Op     string // get or put
	Room   string
	Msg    string // the record id
	SHA384 string // the file's hash
	Offset int64  // 0 allowed
	Total  int64  // put: the file's size
}

// ParseILinkFileParams checks a file request's BODY: strict JSON of at
// most ILinkFileParamsMax bytes, `op`, `room`, `msg`, `sha384` and
// `offset` required, `total` required on a put and forbidden on a get, no
// other field. A get's offset is below MaxFileSize; a put's is below its
// total, which is at most MaxFileSize.
func ParseILinkFileParams(b []byte) (ILinkFileParams, error) {
	v, err := authObject(b, ILinkFileParamsMax)
	if err != nil {
		return ILinkFileParams{}, err
	}
	var p ILinkFileParams
	present := map[string]bool{}
	for _, m := range v.obj {
		ok := true
		switch m.key {
		case "op":
			p.Op, ok = strOf(m.val, func(s string) bool { return s == ILinkGet || s == ILinkPut })
		case "room":
			p.Room, ok = strOf(m.val, isRoom)
		case "msg":
			p.Msg, ok = strOf(m.val, isID)
		case "sha384":
			p.SHA384, ok = strOf(m.val, isHash)
		case "offset":
			p.Offset, ok = intIn(m.val, 0, MaxFileSize-1)
		case "total":
			p.Total, ok = intIn(m.val, 1, MaxFileSize)
		default:
			return ILinkFileParams{}, ilinkBad("unknown field")
		}
		if !ok {
			return ILinkFileParams{}, ilinkBad("bad " + m.key)
		}
		present[m.key] = true
	}
	for _, f := range []string{"op", "room", "msg", "sha384", "offset"} {
		if !present[f] {
			return ILinkFileParams{}, ilinkBad("missing " + f)
		}
	}
	switch {
	case p.Op == ILinkGet && present["total"]:
		return ILinkFileParams{}, ilinkBad("forbidden total")
	case p.Op == ILinkPut && !present["total"]:
		return ILinkFileParams{}, ilinkBad("missing total")
	case p.Op == ILinkPut && p.Offset >= p.Total:
		return ILinkFileParams{}, ilinkBad("offset past total")
	}
	return p, nil
}

// Encode is the compact BODY of a file request; it refuses what
// ParseILinkFileParams would.
func (p ILinkFileParams) Encode() ([]byte, error) {
	var w jwriter
	w.str("op", p.Op)
	w.str("room", p.Room)
	w.str("msg", p.Msg)
	w.str("sha384", p.SHA384)
	w.zeroInt("offset", p.Offset)
	w.int("total", p.Total)
	out := w.end()
	if _, err := ParseILinkFileParams(out); err != nil {
		return nil, err
	}
	return out, nil
}

// ILinkFileAnswer is a file answer's BODY, by operation and status:
//   - get 200: Total and Offset 0 (the CHUNK is the whole file);
//   - get 206: Total and Offset below it;
//   - get 202: State, "not_yet" or "gave_up";
//   - put 200: Have;
//   - 400 to 599: Error and an optional Detail, except that `not_held` is
//     404 only and carries no detail.
type ILinkFileAnswer struct {
	Total, Offset, Have  int64
	State, Error, Detail string
}

// fileAnswerFields lists, for an operation and status, the fields that
// are required and those that may also appear; ok is false when the
// status is not a file answer's.
func fileAnswerFields(op string, st int) (required, optional []string, ok bool) {
	switch {
	case st >= 400 && st <= 599:
		return []string{"error"}, []string{"detail"}, op == ILinkGet || op == ILinkPut
	case op == ILinkGet && (st == 200 || st == 206):
		return []string{"total", "offset"}, nil, true
	case op == ILinkGet && st == 202:
		return []string{"state"}, nil, true
	case op == ILinkPut && st == 200:
		return []string{"have"}, nil, true
	}
	return nil, nil, false
}

func isErrorCode(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= 'a' && c <= 'z' || c == '_') {
			return false
		}
	}
	return true
}

// ParseILinkFileAnswer checks a file answer's BODY for the operation asked
// and the status signed in AUTH (`st`): strict JSON of at most
// ILinkFileParamsMax bytes with exactly the fields of ILinkFileAnswer's
// table. The requester still checks the answer against its request
// (offset asked, total of the manifest, offset + cl ≤ total, have =
// offset + cl).
func ParseILinkFileAnswer(op string, st int, b []byte) (ILinkFileAnswer, error) {
	required, optional, ok := fileAnswerFields(op, st)
	if !ok {
		return ILinkFileAnswer{}, ilinkBad("status")
	}
	v, err := authObject(b, ILinkFileParamsMax)
	if err != nil {
		return ILinkFileAnswer{}, err
	}
	allowed := map[string]bool{}
	for _, f := range append(required, optional...) {
		allowed[f] = true
	}
	var a ILinkFileAnswer
	present := map[string]bool{}
	for _, m := range v.obj {
		if !allowed[m.key] {
			return ILinkFileAnswer{}, ilinkBad("unexpected field")
		}
		ok := true
		switch m.key {
		case "total":
			a.Total, ok = intIn(m.val, 1, MaxFileSize)
		case "offset":
			a.Offset, ok = intIn(m.val, 0, MaxFileSize-1)
		case "have":
			a.Have, ok = intIn(m.val, 1, MaxFileSize)
		case "state":
			a.State, ok = strOf(m.val, func(s string) bool { return s == "not_yet" || s == "gave_up" })
		case "error":
			a.Error, ok = strOf(m.val, isErrorCode)
		case "detail":
			a.Detail, ok = strOf(m.val, func(s string) bool { return s != "" && len(s) <= ILinkDetailMax && utf8.ValidString(s) })
		}
		if !ok {
			return ILinkFileAnswer{}, ilinkBad("bad " + m.key)
		}
		present[m.key] = true
	}
	for _, f := range required {
		if !present[f] {
			return ILinkFileAnswer{}, ilinkBad("missing " + f)
		}
	}
	switch {
	case present["total"] && a.Offset >= a.Total:
		return ILinkFileAnswer{}, ilinkBad("offset past total")
	case st == 200 && op == ILinkGet && a.Offset != 0:
		return ILinkFileAnswer{}, ilinkBad("whole file not at 0")
	case a.Error == "not_held" && (st != 404 || present["detail"]):
		return ILinkFileAnswer{}, ilinkBad("not_held")
	}
	return a, nil
}

// Encode is the compact BODY of a file answer for op and status st; it
// refuses what ParseILinkFileAnswer would.
func (a ILinkFileAnswer) Encode(op string, st int) ([]byte, error) {
	var w jwriter
	required, _, ok := fileAnswerFields(op, st)
	if !ok {
		return nil, ilinkBad("status")
	}
	if !utf8.ValidString(a.Detail) {
		return nil, ilinkBad("bad detail")
	}
	// Total and a non-zero Offset are written whatever the status, so
	// that the parse below refuses them where they are forbidden.
	w.int("total", a.Total)
	if len(required) == 2 { // total and offset: offset 0 is written too
		w.zeroInt("offset", a.Offset)
	} else {
		w.int("offset", a.Offset)
	}
	w.int("have", a.Have)
	w.str("state", a.State)
	w.str("error", a.Error)
	w.str("detail", a.Detail)
	out := w.end()
	if _, err := ParseILinkFileAnswer(op, st, out); err != nil {
		return nil, err
	}
	return out, nil
}

// EncodeILinkHelloAnswer is a hello answer's BODY, `{"v":3,"time":"<t>"}`.
func EncodeILinkHelloAnswer(t time.Time) []byte {
	var w jwriter
	w.int("v", WireVersion)
	w.str("time", formatTime(t))
	return w.end()
}

// ParseILinkHelloAnswer checks a hello answer's BODY: strict JSON of at
// most ILinkHelloAnswerMax bytes holding `v` 3 and `time` and nothing
// else. It returns the time.
func ParseILinkHelloAnswer(b []byte) (time.Time, error) {
	v, err := authObject(b, ILinkHelloAnswerMax)
	if err != nil {
		return time.Time{}, err
	}
	var t time.Time
	hasV, hasT := false, false
	for _, m := range v.obj {
		switch m.key {
		case "v":
			_, hasV = intIn(m.val, WireVersion, WireVersion)
			if !hasV {
				return time.Time{}, ilinkBad("bad v")
			}
		case "time":
			s, ok := strOf(m.val, isTime)
			if !ok {
				return time.Time{}, ilinkBad("bad time")
			}
			t, hasT = parseTime(s)
		default:
			return time.Time{}, ilinkBad("unknown field")
		}
	}
	if !hasV || !hasT {
		return time.Time{}, ilinkBad("missing field")
	}
	return t, nil
}

// zeroInt writes k even when v is 0: `offset`, the one zero allowed.
func (w *jwriter) zeroInt(k string, v int64) {
	w.key(k)
	w.b = strconv.AppendInt(w.b, v, 10)
}

// CheckILinkFileRequest pairs a file request's AUTH with its parameters,
// which AUTH parsing cannot see (PROTOCOL 11.5 step 9): `ch` and `cl`
// present exactly when op is put, and a put's chunk inside its total.
// The caller still compares CHUNK with `cl` and `ch`.
func CheckILinkFileRequest(a ILinkRequestAuth, p ILinkFileParams) error {
	chunk := a.ChunkLen != 0 || a.ChunkHash != ""
	switch {
	case a.Route != ILinkFile:
		return ilinkBad("not a file request")
	case p.Op != ILinkGet && p.Op != ILinkPut:
		return ilinkBad("bad op")
	case p.Op == ILinkPut && (a.ChunkLen == 0 || a.ChunkHash == ""):
		return ilinkBad("missing ch")
	case p.Op != ILinkPut && chunk:
		return ilinkBad("forbidden ch")
	case p.Op == ILinkPut && p.Offset+a.ChunkLen > p.Total:
		return ilinkBad("chunk past total")
	}
	return nil
}

// CheckILinkFileAnswer pairs a file answer's AUTH with the operation asked
// and its parsed BODY, which response AUTH parsing cannot see (PROTOCOL
// 11.8): a get's 200 and 206 carry `ch` and `cl`, every other file answer
// (a put's included) carries neither; a 200 is the whole file (`cl` =
// total), a 206 any other chunk, inside the total. The requester still
// checks the offset it asked, the manifest's total and `have`.
func CheckILinkFileAnswer(op string, a ILinkResponseAuth, ans ILinkFileAnswer) error {
	chunk := a.ChunkLen != 0 || a.ChunkHash != ""
	get := op == ILinkGet && (a.Status == 200 || a.Status == 206)
	_, _, known := fileAnswerFields(op, a.Status)
	switch {
	case a.Route != ILinkFile:
		return ilinkBad("not a file answer")
	case op != ILinkGet && op != ILinkPut, !known:
		return ilinkBad("bad op or status")
	case get && (a.ChunkLen == 0 || a.ChunkHash == ""):
		return ilinkBad("missing ch")
	case !get && chunk:
		return ilinkBad("forbidden ch")
	case !get:
		return nil
	case ans.Offset+a.ChunkLen > ans.Total:
		return ilinkBad("chunk past total")
	case a.Status == 200 && a.ChunkLen != ans.Total:
		return ilinkBad("200 not the whole file")
	case a.Status == 206 && ans.Offset == 0 && a.ChunkLen == ans.Total:
		return ilinkBad("206 of the whole file")
	}
	return nil
}
