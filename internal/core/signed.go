package core

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"time"
	"unicode/utf8"
)

const WireVersion = 3

const (
	CodeBadWire           = "bad_wire"
	CodeBadBase64         = "bad_base64"
	CodeTooLarge          = "too_large"
	CodeBadUTF8           = "bad_utf8"
	CodeBadJSON           = "bad_json"
	CodeBadField          = "bad_field"
	CodeBadBody           = "bad_body"
	CodeBadVersion        = "bad_version"
	CodeWrongRoom         = "wrong_room"
	CodeAuthorNotAdmitted = "author_not_admitted"
	CodeBadSignature      = "bad_signature"
	CodeSecondCreate      = "second_create"
	CodeUnknownKey        = "unknown_key"
	CodeTooManyHeads      = "too_many_heads"
)

type Refusal struct {
	Code  string
	Check string
	Field string
}

func (r *Refusal) Error() string {
	s := r.Code
	if r.Check != "" {
		s += " (" + r.Check + ")"
	}
	if r.Field != "" {
		s += ": " + r.Field
	}
	return s
}

func RefusalCode(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

var checkCode = map[string]string{
	"S1": CodeBadWire, "S2": CodeBadBase64, "S3": CodeTooLarge, "S4": CodeBadUTF8, "S5": CodeBadJSON,
	"S6": CodeBadField, "S7": CodeBadField, "S8": CodeBadBody, "S9": CodeBadBody,
	"V1": CodeBadVersion, "G1": CodeBadSignature,
}

var reasons = map[string]bool{
	"": true, "h": true, "s": true, "b": true, "json": true, "unknown key": true, "missing key": true,
	"signature": true, "header": true, "header size": true, "body": true, "not empty": true,
	"size": true, "hash": true, "content": true, "empty": true, "text": true, "choices": true,
	"key": true, "key hash": true,
}

func refuse(check, field string) *Refusal {
	return &Refusal{Code: checkCode[check], Check: check, Field: fieldName(field)}
}

func refuseWrite(code, field string) *Refusal {
	return &Refusal{Code: code, Field: fieldName(field)}
}

func fieldName(k string) string {
	switch k {
	case "v", "room", "author", "epoch", "seq", "prev", "links", "version", "kind", "agent",
		"to", "ask_handled", "ref", "parent", "thread", "created", "size",
		"parents", "target", "label", "name", "history", "from", "files", "key":
		return k
	}
	if reasons[k] {
		return k
	}
	return "unknown field"
}

const MaxTo = 32

const (
	maxHeader      = 4608
	maxFirstHeader = 12288
	maxBody        = 16384
	maxEntry       = 81920
	sigSize        = SignatureSize
	maxTo          = MaxTo
	maxLinks       = 100
	maxParents     = 64
	maxFromAuthors = 64
	maxFromHeads   = 16
	maxChoices     = 8
	maxChoiceBytes = 200
	maxRoomLabel   = 64
)

const (
	recordDomain = "a2p2 record v3"
	entryDomain  = "a2p2 entry v3"
	timeLayout   = "2006-01-02T15:04:05.000Z"
)

const emptyHash = "38b060a751ac96384cd9327eb1b1e36a21fdb71114be07434c0cc7bf63f6e1da274edebfe76f65fbd51ad2f14898b95b"

const (
	HashHexLen = 96
	IDHexLen   = 64

	SecretIDHexLen = 32
)

func RecordID(header []byte) string { return signedID(recordDomain, header) }
func EntryID(header []byte) string  { return signedID(entryDomain, header) }

func signedID(domain string, signed []byte) string {
	h := sha512.New384()
	h.Write([]byte(domain))
	h.Write([]byte{0})
	h.Write(signed)
	return hex.EncodeToString(h.Sum(nil)[:32])
}

func HashHex(b []byte) string {
	s := sha512.Sum384(b)
	return hex.EncodeToString(s[:])
}

func verifySig(domain, author string, pub *PublicKey, keys Keys, signed, sig []byte) error {
	if pub == nil && keys != nil {
		pub = keys(author)
	}
	if pub == nil {
		return &Refusal{Code: CodeUnknownKey, Check: "G1", Field: "key"}
	}
	if !KeyMatchesNode(pub, author) || !pub.verify(domain, signed, sig) {
		return refuse("G1", "")
	}
	return nil
}

func wireParts(wire []byte, allowBody bool, maxH int) (h, s, b []byte, hasB bool, err *Refusal) {
	hs, ss, bs, hasB, ok := scanWire(wire, allowBody)
	if !ok {
		return nil, nil, nil, false, refuse("S1", "")
	}
	hn, okH := base64Len(hs)
	sn, okS := base64Len(ss)
	bn, okB := base64Len(bs)
	switch {
	case !okH:
		return nil, nil, nil, false, refuse("S2", "h")
	case !okS:
		return nil, nil, nil, false, refuse("S2", "s")
	case !okB:
		return nil, nil, nil, false, refuse("S2", "b")
	case sn != sigSize:
		return nil, nil, nil, false, refuse("S3", "signature")
	case hn > maxH:
		return nil, nil, nil, false, refuse("S3", "header")
	case bn > maxBody:
		return nil, nil, nil, false, refuse("S3", "body")
	}
	h, _ = decodeBase64(hs)
	s, _ = decodeBase64(ss)
	if bn > 0 {
		b, _ = decodeBase64(bs)
	}
	return h, s, b, hasB, nil
}

func scanWire(wire []byte, allowBody bool) (h, s, b []byte, hasB, ok bool) {
	if !utf8.Valid(wire) {
		return
	}
	p := jparser{b: wire}
	p.ws()
	if p.i >= len(wire) || wire[p.i] != '{' {
		return
	}
	p.i++
	var hasH, hasS bool
	for first := true; ; first = false {
		p.ws()
		if first && p.i < len(wire) && wire[p.i] == '}' {
			break
		}
		if p.i >= len(wire) || wire[p.i] != '"' {
			return
		}
		k, err := p.rawString()
		if err != nil {
			return
		}
		p.ws()
		if p.i >= len(wire) || wire[p.i] != ':' {
			return
		}
		p.i++
		p.ws()
		if p.i >= len(wire) || wire[p.i] != '"' {
			return
		}
		v, err := p.rawString()
		if err != nil {
			return
		}
		switch {
		case string(k) == "h" && !hasH:
			h, hasH = v, true
		case string(k) == "s" && !hasS:
			s, hasS = v, true
		case string(k) == "b" && allowBody && !hasB:
			b, hasB = v, true
		default:
			return
		}
		p.ws()
		if p.i < len(wire) && wire[p.i] == ',' {
			p.i++
			continue
		}
		if p.i >= len(wire) || wire[p.i] != '}' {
			return
		}
		p.i++
		break
	}
	p.ws()
	return h, s, b, hasB, p.i == len(wire) && len(h) > 0 && len(s) > 0
}

type headerBuffer struct {
	members [16]jmember
	keys    map[string]bool
}

func (buf *headerBuffer) headerObject(h []byte) (jvalue, *Refusal) {
	if buf.keys == nil {
		buf.keys = make(map[string]bool, len(buf.members))
	} else {
		clear(buf.keys)
		clear(buf.members[:])
	}
	v, err := (&jparser{b: h, root: buf}).parse()
	if err == errJSONUTF8 {
		return jvalue{}, refuse("S4", "")
	}
	if err != nil || v.kind != jObject {
		return jvalue{}, refuse("S5", "")
	}
	return v, nil
}

func encodeWire(h, s, b []byte) []byte {
	out := []byte(`{"h":"`)
	out = base64.StdEncoding.AppendEncode(out, h)
	out = append(out, `","s":"`...)
	out = base64.StdEncoding.AppendEncode(out, s)
	if len(b) > 0 {
		out = append(out, `","b":"`...)
		out = base64.StdEncoding.AppendEncode(out, b)
	}
	return append(out, `"}`...)
}

func IsLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func isHex(s string, n int) bool { return len(s) == n && IsLowerHex(s) }

func isNode(s string) bool     { return isHex(s, IDHexLen) }
func isID(s string) bool       { return isHex(s, IDHexLen) }
func isHash(s string) bool     { return isHex(s, HashHexLen) }
func isSecretID(s string) bool { return isHex(s, SecretIDHexLen) }
func IsRoomID(s string) bool   { return len(s) == 34 && s[:2] == "r_" && isHex(s[2:], 32) }
func isEpoch(s string) bool {
	return isHex(s, 16) && s != "0000000000000000"
}

func parseTime(s string) (time.Time, bool) {
	if len(s) != len(timeLayout) {
		return time.Time{}, false
	}
	t, err := time.Parse(timeLayout, s)
	if err != nil || t.Format(timeLayout) != s {
		return time.Time{}, false
	}
	return t, true
}

func strOf(v jvalue, ok func(string) bool) (string, bool) {
	if v.kind != jString || !ok(v.str) {
		return "", false
	}
	return v.str, true
}

func posInt(v jvalue) (int64, bool) {
	n, ok := v.integer()
	return n, ok && n >= 1
}

func strictlySorted(ids []string) bool {
	for i := 1; i < len(ids); i++ {
		if ids[i-1] >= ids[i] {
			return false
		}
	}
	return true
}

type jwriter struct{ b []byte }

func (w *jwriter) key(k string) {
	if len(w.b) == 0 {
		w.b = append(w.b, '{')
	} else {
		w.b = append(w.b, ',')
	}
	w.b = appendJSONString(w.b, k)
	w.b = append(w.b, ':')
}

func (w *jwriter) str(k, v string) {
	if v != "" {
		w.key(k)
		w.b = appendJSONString(w.b, v)
	}
}

func (w *jwriter) int(k string, v int64) {
	if v != 0 {
		w.key(k)
		w.b = strconv.AppendInt(w.b, v, 10)
	}
}

func (w *jwriter) bool(k string, v bool) {
	if v {
		w.key(k)
		w.b = append(w.b, "true"...)
	}
}

func (w *jwriter) strs(k string, vs []string) {
	if len(vs) == 0 {
		return
	}
	w.key(k)
	w.b = appendStrings(w.b, vs)
}

func (w *jwriter) raw(k string, v []byte) {
	w.key(k)
	w.b = append(w.b, v...)
}

func (w *jwriter) end() []byte {
	if len(w.b) == 0 {
		return []byte("{}")
	}
	return append(w.b, '}')
}

func appendStrings(b []byte, vs []string) []byte {
	b = append(b, '[')
	for i, v := range vs {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendJSONString(b, v)
	}
	return append(b, ']')
}

func appendJSONString(b []byte, s string) []byte {
	var buf bytes.Buffer
	_ = NewJSONEncoder(&buf).Encode(s)
	return append(b, bytes.TrimSuffix(buf.Bytes(), []byte("\n"))...)
}

func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }
