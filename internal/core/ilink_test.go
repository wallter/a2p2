package core

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

// jfield is one AUTH member as JSON text, for building octets by hand.
type jfield struct{ k, v string }

func jobj(fs []jfield) []byte {
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range fs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Quote(f.k) + ":" + f.v)
	}
	b.WriteByte('}')
	return []byte(b.String())
}

func jq(s string) string { return `"` + s + `"` }

func without(fs []jfield, ks ...string) []jfield {
	var out []jfield
	for _, f := range fs {
		drop := false
		for _, k := range ks {
			drop = drop || f.k == k
		}
		if !drop {
			out = append(out, f)
		}
	}
	return out
}

// A valid value for every AUTH field: a request from A to B, a response
// from B to A.
func ilReqValue(route, k string) string {
	switch k {
	case "v":
		return "3"
	case "r":
		return jq(route)
	case "aud":
		return jq(ilServer.NodeID())
	case "n":
		return jq(ilNonce(9))
	case "t":
		return jq(ilTime)
	case "node":
		return jq(ilClient.NodeID())
	case "run":
		return jq(ilRun)
	case "h", "ch":
		return jq(emptyHash)
	case "cl":
		return "5"
	case "key":
		return jq(ILinkKey(ilClient.Public()))
	}
	panic(k)
}

func ilRespValue(route string, st int, k string) string {
	switch k {
	case "node":
		return jq(ilServer.NodeID())
	case "aud":
		return jq(ilClient.NodeID())
	case "rh":
		return jq(emptyHash)
	case "st":
		return strconv.Itoa(st)
	case "ra":
		return "5"
	case "key":
		return jq(ILinkKey(ilServer.Public()))
	}
	return ilReqValue(route, k)
}

// The matrices of PROTOCOL 11.4 and 11.7, written out again from the text
// rather than taken from the code. Request columns: hello, pull, join,
// file get, file put. At the AUTH level a file request's ch and cl are
// optional together; CheckILinkFileRequest pairs them with op.
var ilReqFields = []string{"v", "r", "aud", "n", "t", "node", "run", "h", "ch", "cl", "key"}

var ilReqMatrix = map[string]string{
	"v": "RRRRR", "r": "RRRRR", "aud": "RRRRR", "n": "RRRRR", "t": "RRRRR",
	"node": "FRRRR", "run": "FRRRR", "h": "FRRRR",
	"ch": "FFFFR", "cl": "FFFFR",
	"key": "FOROO",
}

var ilRespFields = []string{"v", "r", "node", "aud", "rh", "st", "t", "run", "h", "ch", "cl", "ra", "key"}

// By route and status, the rule of each of ilRespFields in order.
var ilRespMatrix = []struct {
	route string
	st    int
	rules string
}{
	{"hello", 200, "RRRFRRRRRFFFR"},
	{"hello", 503, "RRRFRRRRRFFFR"},
	{"pull", 200, "RRRRRRRRRFFFF"},
	{"pull", 413, "RRRRRRRRRFFFF"},
	{"pull", 429, "RRRRRRRRRFFRF"},
	{"pull", 503, "RRRRRRRRRFFRF"},
	{"join", 200, "RRRRRRRRRFFFF"},
	{"join", 403, "RRRRRRRRRFFFF"},
	{"join", 503, "RRRRRRRRRFFRF"},
	{"file", 200, "RRRRRRRRROOFF"},
	{"file", 206, "RRRRRRRRRRRFF"},
	{"file", 202, "RRRRRRRRRFFRF"},
	{"file", 404, "RRRRRRRRRFFFF"},
	{"file", 429, "RRRRRRRRRFFRF"},
	{"file", 503, "RRRRRRRRRFFRF"},
}

func ilRuleAt(rules string, i int) byte { return rules[i] }

// checkRow applies the rule of each field: R removed is refused, F added
// is refused, O removed (with its partner, for ch and cl) is accepted.
func checkRow(t *testing.T, name string, fields []string, rule func(i int) byte, value func(k string) string, parse func([]byte) error) {
	t.Helper()
	var base []jfield
	for i, k := range fields {
		if rule(i) != 'F' {
			base = append(base, jfield{k, value(k)})
		}
	}
	if err := parse(jobj(base)); err != nil {
		t.Fatalf("%s: every required and optional field: %v", name, err)
	}
	partner := map[string]string{"ch": "cl", "cl": "ch"}
	for i, k := range fields {
		var err error
		switch rule(i) {
		case 'R':
			if err = parse(jobj(without(base, k))); err == nil {
				t.Errorf("%s: %s is required, accepted without it", name, k)
			}
		case 'F':
			added := append(append([]jfield{}, base...), jfield{k, value(k)})
			if p := partner[k]; p != "" && !slices.ContainsFunc(added, func(f jfield) bool { return f.k == p }) {
				added = append(added, jfield{p, value(p)}) // ch and cl come together
			}
			if err = parse(jobj(added)); err == nil {
				t.Errorf("%s: %s is forbidden, accepted with it", name, k)
			}
		case 'O':
			if err = parse(jobj(without(base, k, partner[k]))); err != nil {
				t.Errorf("%s: %s is optional, refused without it: %v", name, k, err)
			}
			if p := partner[k]; p != "" {
				if err := parse(jobj(without(base, k))); err == nil {
					t.Errorf("%s: %s without %s accepted", name, p, k)
				}
			}
		}
		if err != nil && !errors.Is(err, ErrILinkMalformed) {
			t.Errorf("%s: %s: refusal %v is not ErrILinkMalformed", name, k, err)
		}
	}
}

// TestILinkFieldMatrix: every required, optional and forbidden field by
// direction, route, op and status (PROTOCOL 11.4, 11.7, 11.8); `offset` 0
// accepted; `ra` only where allowed.
func TestILinkFieldMatrix(t *testing.T) {
	cols := []string{"hello", "pull", "join", "file", "file"}
	for c, route := range cols {
		name := route
		if c >= 3 {
			name = []string{"file get", "file put"}[c-3]
		}
		checkRow(t, "request "+name, ilReqFields,
			func(i int) byte {
				// AUTH cannot see op: on file, ch and cl are optional
				// together here and CheckILinkFileRequest (below) pairs
				// them with op as the matrix says.
				if c >= 3 && (ilReqFields[i] == "ch" || ilReqFields[i] == "cl") {
					return 'O'
				}
				return ilRuleAt(ilReqMatrix[ilReqFields[i]], c)
			},
			func(k string) string { return ilReqValue(route, k) },
			func(b []byte) error { _, err := ParseILinkRequestAuth(b); return err })
	}
	for _, row := range ilRespMatrix {
		checkRow(t, fmt.Sprintf("response %s %d", row.route, row.st), ilRespFields,
			func(i int) byte { return ilRuleAt(row.rules, i) },
			func(k string) string { return ilRespValue(row.route, row.st, k) },
			func(b []byte) error { _, err := ParseILinkResponseAuth(b); return err })
	}

	// The op decides ch and cl on file: a get with them, a put without
	// them, and a put whose chunk passes its total are refused.
	get := ILinkFileParams{Op: ILinkGet, Room: vRoom, Msg: fakeID("m"), SHA384: emptyHash, Offset: 0}
	put := ILinkFileParams{Op: ILinkPut, Room: vRoom, Msg: fakeID("m"), SHA384: emptyHash, Offset: 0, Total: 5}
	plain := ILinkRequestAuth{Route: ILinkFile}
	withChunk := ILinkRequestAuth{Route: ILinkFile, ChunkHash: emptyHash, ChunkLen: 5}
	for _, c := range []struct {
		a  ILinkRequestAuth
		p  ILinkFileParams
		ok bool
	}{{plain, get, true}, {withChunk, get, false}, {plain, put, false}, {withChunk, put, true},
		{ILinkRequestAuth{Route: ILinkFile, ChunkHash: emptyHash, ChunkLen: 6}, put, false},
		{ILinkRequestAuth{Route: ILinkPull}, get, false}} {
		if err := CheckILinkFileRequest(c.a, c.p); (err == nil) != c.ok {
			t.Errorf("file pairing %+v %+v: %v, want ok %v", c.a, c.p, err, c.ok)
		}
	}

	// And on answers (ruling on L2 question 1): a get's 200 and 206 carry
	// ch and cl, a put's 200 and every other status none; 200 is the whole
	// file and 206 any other chunk inside the total.
	fileResp := func(st int, cl int64) ILinkResponseAuth {
		a := ILinkResponseAuth{Route: ILinkFile, Status: st, ChunkLen: cl}
		if cl > 0 {
			a.ChunkHash = emptyHash
		}
		return a
	}
	for _, c := range []struct {
		op  string
		a   ILinkResponseAuth
		ans ILinkFileAnswer
		ok  bool
	}{
		{"get", fileResp(200, 10), ILinkFileAnswer{Total: 10}, true},
		{"get", fileResp(200, 0), ILinkFileAnswer{Total: 10}, false},
		{"get", fileResp(200, 9), ILinkFileAnswer{Total: 10}, false},
		{"get", fileResp(206, 4), ILinkFileAnswer{Total: 10, Offset: 6}, true},
		{"get", fileResp(206, 5), ILinkFileAnswer{Total: 10, Offset: 6}, false},
		{"get", fileResp(206, 4), ILinkFileAnswer{Total: 10, Offset: 0}, true},
		{"get", fileResp(206, 10), ILinkFileAnswer{Total: 10, Offset: 0}, false},
		{"get", fileResp(206, 0), ILinkFileAnswer{Total: 10, Offset: 0}, false},
		{"get", fileResp(202, 0), ILinkFileAnswer{State: "not_yet"}, true},
		{"get", fileResp(404, 0), ILinkFileAnswer{Error: "not_held"}, true},
		{"put", fileResp(200, 0), ILinkFileAnswer{Have: 5}, true},
		{"put", fileResp(200, 5), ILinkFileAnswer{Have: 5}, false},
		{"put", fileResp(503, 0), ILinkFileAnswer{Error: "unavailable"}, true},
		{"get", ILinkResponseAuth{Route: ILinkPull, Status: 200}, ILinkFileAnswer{}, false},
	} {
		if err := CheckILinkFileAnswer(c.op, c.a, c.ans); (err == nil) != c.ok {
			t.Errorf("file answer pairing %s %d cl %d %+v: %v, want ok %v", c.op, c.a.Status, c.a.ChunkLen, c.ans, err, c.ok)
		}
	}

	// File parameters: op, room, msg, sha384, offset required; total only
	// on put; offset 0 the one zero; nothing else.
	pf := []jfield{{"op", jq("get")}, {"room", jq(vRoom)}, {"msg", jq(fakeID("m"))}, {"sha384", jq(emptyHash)}, {"offset", "0"}}
	parseP := func(b []byte) error { _, err := ParseILinkFileParams(b); return err }
	checkRow(t, "params get", []string{"op", "room", "msg", "sha384", "offset", "total"},
		func(i int) byte { return "RRRRRF"[i] },
		func(k string) string {
			for _, f := range pf {
				if f.k == k {
					return f.v
				}
			}
			return "10"
		}, parseP)
	putF := append(without(pf, "op"), jfield{"op", jq("put")}, jfield{"total", "10"})
	checkRow(t, "params put", []string{"op", "room", "msg", "sha384", "offset", "total"},
		func(i int) byte { return 'R' },
		func(k string) string {
			for _, f := range putF {
				if f.k == k {
					return f.v
				}
			}
			panic(k)
		}, parseP)
	for _, bad := range []string{`{"op":"put","room":"` + vRoom + `","msg":"` + fakeID("m") + `","sha384":"` + emptyHash + `","offset":0,"total":0}`,
		`{"op":"get","room":"` + vRoom + `","msg":"` + fakeID("m") + `","sha384":"` + emptyHash + `","offset":0,"x":1}`,
		`{"op":"get","room":"` + vRoom + `","msg":"` + fakeID("m") + `","sha384":"` + emptyHash + `","offset":-1}`,
		`{"op":"put","room":"` + vRoom + `","msg":"` + fakeID("m") + `","sha384":"` + emptyHash + `","offset":10,"total":10}`,
		`{"op":"del","room":"` + vRoom + `","msg":"` + fakeID("m") + `","sha384":"` + emptyHash + `","offset":0}`} {
		if parseP([]byte(bad)) == nil {
			t.Errorf("params accepted: %s", bad)
		}
	}

	// File answers by op and status.
	for _, c := range []struct {
		op   string
		st   int
		body string
		ok   bool
	}{
		{"get", 200, `{"total":5,"offset":0}`, true},
		{"get", 200, `{"total":5,"offset":1}`, false},
		{"get", 200, `{"total":5}`, false},
		{"get", 206, `{"total":5,"offset":0}`, true},
		{"get", 206, `{"total":5,"offset":4}`, true},
		{"get", 206, `{"total":5,"offset":5}`, false},
		{"get", 202, `{"state":"not_yet"}`, true},
		{"get", 202, `{"state":"gave_up"}`, true},
		{"get", 202, `{"state":"later"}`, false},
		{"get", 404, `{"error":"not_held"}`, true},
		{"get", 404, `{"error":"not_held","detail":"x"}`, false},
		{"get", 400, `{"error":"not_held"}`, false},
		{"get", 429, `{"error":"rate_limited","detail":"busy"}`, true},
		{"put", 200, `{"have":5}`, true},
		{"put", 200, `{"have":0}`, false},
		{"put", 200, `{"total":5,"offset":0}`, false},
		{"put", 206, `{"total":5,"offset":0}`, false},
		{"get", 204, `{}`, false},
		{"get", 200, `{"total":5,"offset":0,"x":1}`, false},
	} {
		if _, err := ParseILinkFileAnswer(c.op, c.st, []byte(c.body)); (err == nil) != c.ok {
			t.Errorf("file answer %s %d %s: %v, want ok %v", c.op, c.st, c.body, err, c.ok)
		}
	}
}

// TestILinkAuthStrict: duplicate key, unknown route, a field forbidden on
// the route, key not hashing to node, AUTH over 6,144 bytes, SIG not 6,300
// characters, and the other strict-JSON refusals: each refused, without
// quoting the input.
func TestILinkAuthStrict(t *testing.T) {
	good := jobj([]jfield{{"v", "3"}, {"r", jq("pull")}, {"aud", jq(ilServer.NodeID())}, {"n", jq(ilNonce(1))},
		{"t", jq(ilTime)}, {"node", jq(ilClient.NodeID())}, {"run", jq(ilRun)}, {"h", jq(emptyHash)}})
	if _, err := ParseILinkRequestAuth(good); err != nil {
		t.Fatal(err)
	}
	s := string(good)
	repl := func(old, new string) string { return strings.Replace(s, old, new, 1) }
	cases := map[string]string{
		"duplicate key":           s[:len(s)-1] + `,"n":"` + ilNonce(2) + `"}`,
		"duplicate after escape":  s[:len(s)-1] + `,"\u006e":"` + ilNonce(2) + `"}`,
		"unknown route":           repl(`"pull"`, `"push"`),
		"route in capitals":       repl(`"pull"`, `"PULL"`),
		"forbidden ch on pull":    s[:len(s)-1] + `,"ch":"` + emptyHash + `","cl":1}`,
		"key not base64":          s[:len(s)-1] + `,"key":"AAA"}`,
		"key one character short": s[:len(s)-1] + `,"key":"` + ILinkKey(ilClient.Public())[1:] + `"}`,
		"key with a newline":      s[:len(s)-1] + `,"key":"` + "\\n" + ILinkKey(ilClient.Public())[2:] + `"}`,
		"too long":                s[:len(s)-1] + strings.Repeat(" ", ILinkAuthMax-len(s)+1) + "}",
		"unknown field":           s[:len(s)-1] + `,"x":"y"}`,
		"field in another case":   s[:len(s)-1] + `,"N":"y"}`,
		"null":                    repl(`"v":3`, `"v":null`),
		"version 2":               repl(`"v":3`, `"v":2`),
		"version 3.0":             repl(`"v":3`, `"v":3.0`),
		"version string":          repl(`"v":3`, `"v":"3"`),
		"uppercase hex":           repl(ilRun, strings.ToUpper(ilRun)),
		"short nonce":             repl(ilNonce(1), ilNonce(1)[1:]),
		"time without millis":     repl(ilTime, strings.Replace(ilTime, ".000", "", 1)),
		"empty h":                 repl(`"h":"`+emptyHash+`"`, `"h":""`),
		"nested object":           repl(`"v":3`, `"v":{"x":3}`),
		"invalid utf-8":           repl(`"pull"`, "\"pu\xffl\""),
		"lone surrogate":          repl(ilRun, `\ud800`+ilRun[6:]),
		"trailing data":           s + "x",
		"not an object":           `[` + s + `]`,
		"empty object":            `{}`,
	}
	for name, in := range cases {
		_, err := ParseILinkRequestAuth([]byte(in))
		if !errors.Is(err, ErrILinkMalformed) {
			t.Errorf("%s: %v, want a refusal", name, err)
			continue
		}
		for _, secret := range []string{ilNonce(1), ilRun, ilClient.NodeID()} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: the refusal quotes the input", name)
			}
		}
	}

	// A key of the right Base64 form passes the parse, which never parses
	// it; ILinkRequestKey parses it once and refuses one not hashing to
	// node, or bytes that are not a key.
	withKey := func(k string) ILinkRequestAuth {
		a, err := ParseILinkRequestAuth([]byte(s[:len(s)-1] + `,"key":"` + k + `"}`))
		if err != nil {
			t.Fatalf("key of the right form refused by the parse: %v", err)
		}
		return a
	}
	if k, err := ILinkRequestKey(withKey(ILinkKey(ilClient.Public()))); err != nil || !k.Equal(ilClient.Public()) {
		t.Fatalf("the node's own key: %v", err)
	}
	for name, k := range map[string]string{
		"key not hashing to node": ILinkKey(ilOther.Public()),
		"bytes that are no key":   base64.StdEncoding.EncodeToString(make([]byte, PublicKeySize)),
	} {
		if _, err := ILinkRequestKey(withKey(k)); !errors.Is(err, ErrILinkMalformed) || !strings.Contains(err.Error(), "key not node") {
			t.Errorf("%s: %v, want key not node", name, err)
		}
	}
	if _, err := ILinkRequestKey(ILinkRequestAuth{Node: ilClient.NodeID()}); !errors.Is(err, ErrILinkMalformed) {
		t.Errorf("no key: %v, want a refusal", err)
	}

	// SIG of 6,299 and 6,301 characters, and 6,300 that decode to another
	// length or carry non-zero pad bits, are refused by the head reader.
	sig := base64.StdEncoding.EncodeToString(make([]byte, SignatureSize))
	for name, c := range map[string]string{
		"6299":     sig[:ILinkSigChars-1],
		"6301":     sig + "A",
		"pad bits": sig[:ILinkSigChars-4] + "AB==",
		"no pad":   sig[:ILinkSigChars-2] + "AA",
		"newline":  sig[:100] + "\n" + sig[101:],
	} {
		env := `{"auth":` + s + `,"sig":"` + c + `","body":{}}`
		if _, err := ReadILinkHead(bufio.NewReader(strings.NewReader(env))); !errors.Is(err, ErrILinkMalformed) {
			t.Errorf("sig %s: %v, want a refusal", name, err)
		}
	}
	if _, err := ReadILinkHead(bufio.NewReader(strings.NewReader(`{"auth":` + s + `,"sig":"` + sig + `","body":{}}`))); err != nil {
		t.Errorf("6300 characters: %v", err)
	}

	// The same strict-JSON refusals on a response AUTH, and its own fields.
	hk := ILinkKey(ilServer.Public())
	rgood := `{"v":3,"r":"hello","node":"` + ilServer.NodeID() + `","rh":"` + emptyHash + `","st":200,"t":"` + ilTime + `","run":"` + ilRun + `","h":"` + emptyHash + `","key":"` + hk + `"}`
	if _, err := ParseILinkResponseAuth([]byte(rgood)); err != nil {
		t.Fatal(err)
	}
	rrepl := func(old, new string) string { return strings.Replace(rgood, old, new, 1) }
	pull503 := `{"v":3,"r":"pull","node":"` + ilServer.NodeID() + `","aud":"` + ilClient.NodeID() + `","rh":"` + emptyHash + `","st":503,"t":"` + ilTime + `","run":"` + ilRun + `","h":"` + emptyHash + `","ra":5}`
	if _, err := ParseILinkResponseAuth([]byte(pull503)); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]string{
		"duplicate key":          rgood[:len(rgood)-1] + `,"run":"` + ilRun + `"}`,
		"duplicate after escape": rgood[:len(rgood)-1] + `,"\u0072un":"` + ilRun + `"}`,
		"invalid utf-8":          rrepl(`"hello"`, "\"hel\xffo\""),
		"lone surrogate":         rrepl(ilRun, `\udc00`+ilRun[6:]),
		"null":                   rrepl(`"st":200`, `"st":null`),
		"st 200.0":               rrepl(`"st":200`, `"st":200.0`),
		"st string":              rrepl(`"st":200`, `"st":"200"`),
		"uppercase hex":          rrepl(ilRun, strings.ToUpper(ilRun)),
		"trailing data":          rgood + " x",
		"key not node":           rrepl(hk, ILinkKey(ilOther.Public())),
		"key of the client":      rrepl(hk, ILinkKey(ilClient.Public())),
		"ra string":              strings.Replace(pull503, `"ra":5`, `"ra":"5"`, 1),
		"ra 5.0":                 strings.Replace(pull503, `"ra":5`, `"ra":5.0`, 1),
		"unknown field":          rgood[:len(rgood)-1] + `,"n":"` + ilNonce(1) + `"}`,
	} {
		if _, err := ParseILinkResponseAuth([]byte(in)); !errors.Is(err, ErrILinkMalformed) {
			t.Errorf("response %s: %v, want a refusal", name, err)
		}
	}
	// A key with non-zero pad bits, of another length, or with a newline.
	if k, err := ParseILinkKey(hk); err != nil || !k.Equal(ilServer.Public()) {
		t.Fatalf("key: %v", err)
	}
	if !strings.HasSuffix(hk, "=") {
		t.Fatal("the key's Base64 needs padding for the pad-bit case")
	}
	last := strings.TrimRight(hk, "=")
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	c := strings.IndexByte(alphabet, last[len(last)-1])
	flipped := last[:len(last)-1] + string(alphabet[c^1]) + hk[len(last):] // same length, a pad bit set
	for name, k := range map[string]string{"pad bits": flipped, "short": hk[:len(hk)-4], "long": hk + "AAAA", "newline": hk[:10] + "\n" + hk[11:]} {
		if _, err := ParseILinkKey(k); err == nil {
			t.Errorf("key %s accepted", name)
		}
	}
}

// TestILinkLimits: every limit of PROTOCOL 11.3, 11.4, 11.7 and 11.8 at
// its boundary and one past it.
func TestILinkLimits(t *testing.T) {
	req := func(extra ...jfield) []byte {
		return jobj(append([]jfield{{"v", "3"}, {"r", jq("file")}, {"aud", jq(ilServer.NodeID())}, {"n", jq(ilNonce(1))},
			{"t", jq(ilTime)}, {"node", jq(ilClient.NodeID())}, {"run", jq(ilRun)}, {"h", jq(emptyHash)}}, extra...))
	}
	resp := func(st int, extra ...jfield) []byte {
		return jobj(append([]jfield{{"v", "3"}, {"r", jq("file")}, {"node", jq(ilServer.NodeID())}, {"aud", jq(ilClient.NodeID())},
			{"rh", jq(emptyHash)}, {"st", strconv.Itoa(st)}, {"t", jq(ilTime)}, {"run", jq(ilRun)}, {"h", jq(emptyHash)}}, extra...))
	}
	pad := func(b []byte, n int) []byte { // whitespace inside AUTH up to n bytes
		return append(append(append([]byte{}, b[:len(b)-1]...), bytes.Repeat([]byte(" "), n-len(b))...), '}')
	}
	okReq := func(b []byte) bool { _, err := ParseILinkRequestAuth(b); return err == nil }
	okResp := func(b []byte) bool { _, err := ParseILinkResponseAuth(b); return err == nil }
	expect := func(name string, got, want bool) {
		t.Helper()
		if got != want {
			t.Errorf("%s: accepted %v, want %v", name, got, want)
		}
	}
	ch := jfield{"ch", jq(emptyHash)}
	cl := func(n int) jfield { return jfield{"cl", strconv.Itoa(n)} }

	expect("request AUTH 6144", okReq(pad(req(), ILinkAuthMax)), true)
	expect("request AUTH 6145", okReq(pad(req(), ILinkAuthMax+1)), false)
	expect("response AUTH 6144", okResp(pad(resp(200), ILinkAuthMax)), true)
	expect("response AUTH 6145", okResp(pad(resp(200), ILinkAuthMax+1)), false)
	expect("request cl 1", okReq(req(ch, cl(1))), true)
	expect("request cl 1048576", okReq(req(ch, cl(ILinkChunkMax))), true)
	expect("request cl 0", okReq(req(ch, cl(0))), false)
	expect("request cl 1048577", okReq(req(ch, cl(ILinkChunkMax+1))), false)
	expect("response cl 1048576", okResp(resp(206, ch, cl(ILinkChunkMax))), true)
	expect("response cl 1048577", okResp(resp(206, ch, cl(ILinkChunkMax+1))), false)
	expect("response cl 0", okResp(resp(206, ch, cl(0))), false)
	for _, c := range []struct {
		ra int
		ok bool
	}{{0, false}, {1, true}, {60, true}, {61, false}} {
		expect("ra "+strconv.Itoa(c.ra), okResp(resp(503, jfield{"ra", strconv.Itoa(c.ra)})), c.ok)
	}
	expect("st 199", okResp(resp(199)), false)
	expect("st 200", okResp(resp(200)), true)
	expect("st 599", okResp(resp(599)), true)
	expect("st 600", okResp(resp(600)), false)
	for name, n := range map[string]int{"n": ILinkNonceHexLen, "run": ILinkRunHexLen} {
		for _, d := range []int{-1, 0, 1} {
			v := strings.Repeat("a", n+d)
			fs := without([]jfield{{"v", "3"}, {"r", jq("pull")}, {"aud", jq(ilServer.NodeID())}, {"n", jq(ilNonce(1))},
				{"t", jq(ilTime)}, {"node", jq(ilClient.NodeID())}, {"run", jq(ilRun)}, {"h", jq(emptyHash)}}, name)
			expect(fmt.Sprintf("%s of %d hex", name, n+d), okReq(jobj(append(fs, jfield{name, jq(v)}))), d == 0)
		}
	}

	// Signing refuses an AUTH past the limit; verifying one is false.
	big := pad(req(), ILinkAuthMax+1)
	if _, err := SignILinkRequest(ilClient, big); err == nil {
		t.Error("signed an AUTH of 6,145 bytes")
	}
	if sig, _ := ilClient.Sign(ILinkRequestDomain, big); VerifyILinkRequest(ilClient.Public(), big, sig) {
		t.Error("verified an AUTH of 6,145 bytes")
	}

	// BODY of each message at its limit and one past it.
	for _, route := range []string{ILinkHello, ILinkPull, ILinkJoin} {
		for _, answer := range []bool{false, true} {
			max := ILinkBodyMax(route, answer)
			for _, n := range []int64{max, max + 1} {
				body := bytes.Repeat([]byte("x"), int(n))
				got, sum, err := ReadILinkJSONBody(bufio.NewReader(bytes.NewReader(append(body, '}'))), max)
				name := fmt.Sprintf("%s answer=%v BODY %d", route, answer, n)
				if n == max && (err != nil || !bytes.Equal(got, body) || sum != sha384Hex(body)) {
					t.Errorf("%s: %v", name, err)
				}
				if n > max && !errors.Is(err, ErrILinkTooLarge) {
					t.Errorf("%s: %v, want too large", name, err)
				}
			}
		}
	}
	if _, _, err := ReadILinkJSONBody(bufio.NewReader(strings.NewReader(`{"v":3`)), 8); !errors.Is(err, ErrILinkMalformed) {
		t.Errorf("BODY without the final brace: %v", err)
	}
	if _, _, err := ReadILinkJSONBody(bufio.NewReader(strings.NewReader(``)), 8); !errors.Is(err, ErrILinkTruncated) {
		t.Errorf("empty rest: %v", err)
	}

	// File parameters at 1,024 bytes and 1,025 (reader and parser).
	params := []byte(`{"op":"get","room":"` + vRoom + `","msg":"` + fakeID("m") + `","sha384":"` + emptyHash + `","offset":0}`)
	for _, n := range []int{ILinkFileParamsMax, ILinkFileParamsMax + 1} {
		p := pad(params, n)
		_, perr := ParseILinkFileParams(p)
		got, _, rerr := ReadILinkFileParams(bufio.NewReader(bytes.NewReader(append(p, '}'))))
		if n == ILinkFileParamsMax && (perr != nil || rerr != nil || !bytes.Equal(got, p)) {
			t.Errorf("params %d: %v %v", n, perr, rerr)
		}
		if n > ILinkFileParamsMax && (perr == nil || !errors.Is(rerr, ErrILinkTooLarge)) {
			t.Errorf("params %d accepted: %v %v", n, perr, rerr)
		}
	}
	// CHUNK of 1 MiB and one byte more.
	for _, n := range []int{ILinkChunkMax, ILinkChunkMax + 1} {
		c := bytes.Repeat([]byte{0xff}, n)
		got, sum, err := ReadILinkChunk(bufio.NewReader(bytes.NewReader(c)), ILinkChunkMax)
		if n == ILinkChunkMax && (err != nil || len(got) != n || sum != sha384Hex(c)) {
			t.Errorf("chunk %d: %v", n, err)
		}
		if n > ILinkChunkMax && !errors.Is(err, ErrILinkTooLarge) {
			t.Errorf("chunk %d: %v, want too large", n, err)
		}
		if err := WriteILinkEnvelope(io.Discard, req(), nil, []byte("{}"), c); (err == nil) != (n == ILinkChunkMax) {
			t.Errorf("writing chunk %d: %v", n, err)
		}
	}
	// File sizes and offsets.
	fp := func(op string, off, total int64) bool {
		p := ILinkFileParams{Op: op, Room: vRoom, Msg: fakeID("m"), SHA384: emptyHash, Offset: off, Total: total}
		_, err := p.Encode()
		return err == nil
	}
	expect("get offset MaxFileSize-1", fp(ILinkGet, MaxFileSize-1, 0), true)
	expect("get offset MaxFileSize", fp(ILinkGet, MaxFileSize, 0), false)
	expect("put total MaxFileSize", fp(ILinkPut, 0, MaxFileSize), true)
	expect("put total MaxFileSize+1", fp(ILinkPut, 0, MaxFileSize+1), false)
	expect("put offset total-1", fp(ILinkPut, 9, 10), true)
	expect("put offset total", fp(ILinkPut, 10, 10), false)
	// Error detail at 200 bytes and 201.
	for _, n := range []int{ILinkDetailMax, ILinkDetailMax + 1} {
		_, err := ParseILinkFileAnswer(ILinkGet, 503, []byte(`{"error":"unavailable","detail":"`+strings.Repeat("d", n)+`"}`))
		expect("detail "+strconv.Itoa(n), err == nil, n == ILinkDetailMax)
	}
	// Hello answer BODY at 256 bytes and 257.
	ha := EncodeILinkHelloAnswer(vCreated)
	for _, n := range []int{ILinkHelloAnswerMax, ILinkHelloAnswerMax + 1} {
		_, err := ParseILinkHelloAnswer(pad(ha, n))
		expect("hello answer "+strconv.Itoa(n), err == nil, n == ILinkHelloAnswerMax)
	}
	if got, err := ParseILinkHelloAnswer(ha); err != nil || !got.Equal(vCreated) {
		t.Errorf("hello answer: %v %v", got, err)
	}

	// The largest head is within ILinkHeadMax, and every entity limit holds
	// its largest head, BODY, final brace and CHUNK. The numbers are the
	// table's.
	maxHead := len(`{"auth":`) + ILinkAuthMax + len(`,"sig":"`) + ILinkSigChars + len(`","body":`)
	if maxHead > ILinkHeadMax {
		t.Errorf("largest head %d > %d", maxHead, ILinkHeadMax)
	}
	const slack = 12500
	for _, c := range []struct {
		route  string
		answer bool
		body   int64
		entity int64
		chunk  int64
	}{
		{"hello", false, 2, 7 << 10, 0},
		{"hello", true, 256, 16 << 10, 0},
		{"pull", false, 4 << 20, 4<<20 + slack, 0},
		{"pull", true, 8 << 20, 8<<20 + slack, 0},
		{"join", false, 16 << 10, 16<<10 + slack, 0},
		{"join", true, 12 << 20, 12<<20 + slack, 0},
		{"file", false, 1 << 10, 1<<20 + 1<<10 + slack, 1 << 20},
		{"file", true, 1 << 10, 1<<20 + 1<<10 + slack, 1 << 20},
	} {
		if ILinkBodyMax(c.route, c.answer) != c.body || ILinkEntityMax(c.route, c.answer) != c.entity {
			t.Errorf("%s answer=%v: body %d entity %d", c.route, c.answer, ILinkBodyMax(c.route, c.answer), ILinkEntityMax(c.route, c.answer))
		}
		head := int64(maxHead)
		if c.route == ILinkHello && !c.answer {
			head -= ILinkSigChars
		}
		if head+c.body+1+c.chunk > c.entity {
			t.Errorf("%s answer=%v: the largest message %d passes its entity limit", c.route, c.answer, head+c.body+1+c.chunk)
		}
	}
	if ILinkBodyMax("dial", false) != 0 || ILinkEntityMax("dial", true) != 0 {
		t.Error("an unknown route has a limit")
	}
	if len(ILinkRequestDomain) != 20 || len(ILinkResponseDomain) != 21 || ILinkHintMax != 256 || ILinkErrorMax != 1024 {
		t.Error("constants differ from PROTOCOL 11")
	}
}

// countingReader counts the bytes the bufio.Reader takes from below.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// TestILinkEnvelopeHeadReadsNoBody: the head reader consumes at most
// 12,500 bytes and leaves the reader at BODY's first byte, whatever the
// buffer size and however the bytes arrive.
func TestILinkEnvelopeHeadReadsNoBody(t *testing.T) {
	auth := []byte(`{"v":3,"r":"pull"` + strings.Repeat(" ", ILinkAuthMax-len(`{"v":3,"r":"pull"}`)) + `}`)
	sig := make([]byte, SignatureSize)
	sig[0] = 1
	body := []byte(`{"v":3,"x":"} not the end"}`)
	var env bytes.Buffer
	if err := WriteILinkEnvelope(&env, auth, sig, body, nil); err != nil {
		t.Fatal(err)
	}
	headLen := env.Len() - len(body) - 1
	if headLen > ILinkHeadMax {
		t.Fatalf("head %d", headLen)
	}
	for _, size := range []int{16, 17, 100, 4096, 16 << 10} {
		for _, slow := range []bool{false, true} {
			var src io.Reader = bytes.NewReader(env.Bytes())
			if slow {
				src = iotest.OneByteReader(src)
			}
			r := bufio.NewReaderSize(src, size)
			h, err := ReadILinkHead(r)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(h.Auth, auth) || !bytes.Equal(h.Sig, sig) {
				t.Fatal("head parts differ")
			}
			rest, _ := io.ReadAll(r)
			if !bytes.Equal(rest, append(append([]byte{}, body...), '}')) {
				t.Fatalf("buffer %d slow %v: the head reader consumed BODY bytes", size, slow)
			}
		}
	}
	// One past the largest AUTH: refused after at most ILinkAuthMax AUTH
	// bytes, never reading on to the end.
	long := append([]byte(`{"auth":{"v":3`), bytes.Repeat([]byte(" "), 1<<20)...)
	cr := &countingReader{r: bytes.NewReader(long)}
	r := bufio.NewReaderSize(cr, 16)
	if _, err := ReadILinkHead(r); !errors.Is(err, ErrILinkMalformed) {
		t.Fatalf("an endless AUTH: %v", err)
	}
	if consumed := cr.n - r.Buffered(); consumed > len(`{"auth":`)+ILinkAuthMax {
		t.Fatalf("consumed %d bytes", consumed)
	}
	// An endless SIG stops after 6,300 characters.
	long = append([]byte(`{"auth":{},"sig":"`), bytes.Repeat([]byte("A"), 1<<20)...)
	cr = &countingReader{r: bytes.NewReader(long)}
	r = bufio.NewReaderSize(cr, 16)
	if _, err := ReadILinkHead(r); !errors.Is(err, ErrILinkMalformed) {
		t.Fatalf("an endless SIG: %v", err)
	}
	if consumed := cr.n - r.Buffered(); consumed > ILinkHeadMax {
		t.Fatalf("consumed %d bytes", consumed)
	}
	// A hello request's empty SIG gives a nil Sig; whitespace between the
	// parts or a cut is refused.
	h, err := ReadILinkHead(bufio.NewReader(strings.NewReader(`{"auth":{"v":3},"sig":"","body":{}}`)))
	if err != nil || h.Sig != nil {
		t.Fatalf("empty SIG: %v %v", h.Sig, err)
	}
	for _, bad := range []string{`{"auth": {"v":3},"sig":"","body":{}}`, `{"auth":{"v":3}, "sig":"","body":{}}`,
		`{ "auth":{"v":3},"sig":"","body":{}}`, `{"auth":{"v":3},"sig":"","body" :{}}`, `{"auth":"x","sig":"","body":{}}`} {
		if _, err := ReadILinkHead(bufio.NewReader(strings.NewReader(bad))); !errors.Is(err, ErrILinkMalformed) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	for i := 0; i < len(`{"auth":{"v":3},"sig":"","body":`); i++ {
		in := `{"auth":{"v":3},"sig":"","body":`[:i]
		if _, err := ReadILinkHead(bufio.NewReader(strings.NewReader(in))); !errors.Is(err, ErrILinkTruncated) {
			t.Errorf("cut at %d: %v", i, err)
		}
	}
	// A read error other than the end passes through unchanged.
	boom := errors.New("deadline")
	if _, err := ReadILinkHead(bufio.NewReader(iotest.ErrReader(boom))); !errors.Is(err, boom) {
		t.Errorf("read error: %v", err)
	}
}

// TestILinkFileParamsLeaveChunkIntact: the chunk reader gets every byte
// after the parameters' `}`, with bufio buffering of any size, including
// chunks that hold braces, quotes and backslashes.
func TestILinkFileParamsLeaveChunkIntact(t *testing.T) {
	params := []byte(`{"op":"put","room":"` + vRoom + `","msg":"` + fakeID("m") + `","sha384":"` + emptyHash + `","offset":0,"total":99999}`)
	auth := []byte(`{"v":3}`)
	sig := make([]byte, SignatureSize)
	chunks := [][]byte{[]byte("}"), []byte(`"}\"{`), []byte("{\"a\":\"\\\"}\"}}}"), bytes.Repeat([]byte("}{\""), 30000), {}}
	for _, chunk := range chunks {
		var env bytes.Buffer
		if err := WriteILinkEnvelope(&env, auth, sig, params, chunk); err != nil {
			t.Fatal(err)
		}
		for _, size := range []int{16, 17, 31, 1024, 4096, 16 << 10, 1 << 20} {
			for _, mode := range []string{"plain", "one byte", "half", "data with EOF"} {
				var src io.Reader = bytes.NewReader(env.Bytes())
				switch mode {
				case "one byte":
					src = iotest.OneByteReader(src)
				case "half":
					src = iotest.HalfReader(src)
				case "data with EOF":
					src = iotest.DataErrReader(src)
				}
				r := bufio.NewReaderSize(src, size)
				if _, err := ReadILinkHead(r); err != nil {
					t.Fatal(err)
				}
				p, sum, err := ReadILinkFileParams(r)
				if err != nil || !bytes.Equal(p, params) || sum != sha384Hex(params) {
					t.Fatalf("params: %v", err)
				}
				got, csum, err := ReadILinkChunk(r, int64(len(chunk)))
				if err != nil || !bytes.Equal(got, chunk) || csum != sha384Hex(chunk) {
					t.Fatalf("chunk of %d, buffer %d, %s: got %d bytes, %v", len(chunk), size, mode, len(got), err)
				}
			}
		}
	}
	// Params with a `}` inside a string, then a chunk that starts with `}`.
	tricky := []byte(`{"op":"get","x":"}\"}"}`)
	r := bufio.NewReaderSize(bytes.NewReader(append(append(append([]byte{}, tricky...), '}'), "}}"...)), 16)
	if p, _, err := ReadILinkFileParams(r); err != nil || !bytes.Equal(p, tricky) {
		t.Fatalf("tricky params: %q %v", p, err)
	}
	if rest, _ := io.ReadAll(r); string(rest) != "}}" {
		t.Fatalf("rest %q", rest)
	}
	// Params not followed by the envelope's `}` are refused.
	if _, _, err := ReadILinkFileParams(bufio.NewReader(strings.NewReader(`{"op":"get"}x`))); !errors.Is(err, ErrILinkMalformed) {
		t.Fatalf("missing brace: %v", err)
	}
	// Params that are not an object, or start with whitespace, are refused.
	for _, bad := range []string{`[{"op":"get"}]}`, ` {"op":"get"}}`, `"x"}`} {
		if _, _, err := ReadILinkFileParams(bufio.NewReader(strings.NewReader(bad))); !errors.Is(err, ErrILinkMalformed) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	// A cut anywhere, inside the object or before the envelope's `}`, is
	// reported cut short.
	whole := `{"op":"get","x":"}\"{"}}`
	for i := 0; i < len(whole); i++ {
		if _, _, err := ReadILinkFileParams(bufio.NewReader(strings.NewReader(whole[:i]))); !errors.Is(err, ErrILinkTruncated) {
			t.Errorf("cut at %d: %v", i, err)
		}
	}
	// Endless params stop at ILinkFileParamsMax consumed bytes.
	endless := append([]byte(`{"op":"get"`), bytes.Repeat([]byte(" "), 1<<20)...)
	cr := &countingReader{r: bytes.NewReader(endless)}
	br := bufio.NewReaderSize(cr, 16)
	if _, _, err := ReadILinkFileParams(br); !errors.Is(err, ErrILinkTooLarge) {
		t.Fatalf("endless params: %v", err)
	}
	if consumed := cr.n - br.Buffered(); consumed > ILinkFileParamsMax {
		t.Fatalf("endless params consumed %d bytes", consumed)
	}
	// The chunk reader stops at its limit, the signed cl: 0 for a message
	// with no chunk, 10 for a small one; a negative limit is 0 and one past
	// ILinkChunkMax is ILinkChunkMax.
	for _, c := range []struct{ limit, eff int64 }{{0, 0}, {10, 10}, {-5, 0}, {ILinkChunkMax + 7, ILinkChunkMax}} {
		stream := bytes.Repeat([]byte("c"), ILinkChunkMax+64)
		cr := &countingReader{r: bytes.NewReader(stream)}
		br := bufio.NewReaderSize(cr, 16)
		if _, _, err := ReadILinkChunk(br, c.limit); !errors.Is(err, ErrILinkTooLarge) {
			t.Errorf("limit %d over a longer stream: %v", c.limit, err)
		}
		if consumed := int64(cr.n - br.Buffered()); consumed > c.eff+1 {
			t.Errorf("limit %d consumed %d bytes", c.limit, consumed)
		}
		got, _, err := ReadILinkChunk(bufio.NewReader(bytes.NewReader(stream[:c.eff])), c.limit)
		if err != nil || int64(len(got)) != c.eff {
			t.Errorf("limit %d, chunk of exactly %d: %d %v", c.limit, c.eff, len(got), err)
		}
	}
}

// TestILinkSignedBytesAreReceivedOctets: an AUTH with reordered fields and
// whitespace verifies and hashes as received; re-serialising it would
// fail. A BODY with whitespace hashes as received too.
func TestILinkSignedBytesAreReceivedOctets(t *testing.T) {
	pull := ilPullAuth()
	octets := []byte("{ \"h\" : \"" + pull.BodyHash + "\",\n\t\"run\":\"" + ilRun + "\" , \"node\":\"" + pull.Node +
		"\", \"t\":\"" + ilTime + "\", \"n\":\"" + pull.Nonce + "\", \"aud\":\"" + pull.Aud + "\", \"r\":\"pull\", \"v\":3 }")
	sig, err := SignILinkRequest(ilClient, octets)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(" {\"v\": 3 } ")
	var env bytes.Buffer
	if err := WriteILinkEnvelope(&env, octets, sig, body, nil); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(&env)
	head, err := ReadILinkHead(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(head.Auth, octets) {
		t.Fatal("the head reader changed AUTH's octets")
	}
	a, err := ParseILinkRequestAuth(head.Auth)
	if err != nil || a != pull {
		t.Fatalf("parse: %+v %v", a, err)
	}
	if !VerifyILinkRequest(ilClient.Public(), head.Auth, head.Sig) {
		t.Fatal("the signature over the received octets does not verify")
	}
	canon, err := a.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(canon, octets) || VerifyILinkRequest(ilClient.Public(), canon, head.Sig) {
		t.Fatal("a re-serialisation verified: the signature must bind the octets")
	}
	if ILinkHash(head.Auth) != sha384Hex(octets) || ILinkHash(head.Auth) == ILinkHash(canon) {
		t.Fatal("rh must be over the received octets")
	}
	resp := ILinkResponseAuth{ReqHash: ILinkHash(head.Auth)}
	if !resp.Answers(octets) || resp.Answers(canon) {
		t.Fatal("Answers must bind the received octets")
	}
	got, sum, err := ReadILinkJSONBody(r, 64)
	if err != nil || !bytes.Equal(got, body) || sum != sha384Hex(body) {
		t.Fatalf("body: %q %v", got, err)
	}
	if sum == sha384Hex([]byte(`{"v":3}`)) {
		t.Fatal("h must be over BODY's octets")
	}
}

// TestILinkCrossContextRefused: a request's signature presented as a
// response's, a pull signed for one node presented to another, a hello
// signed as a pull, a response presented for another request and a
// response checked under another server's key: each refused.
func TestILinkCrossContextRefused(t *testing.T) {
	pull := ilPullAuth()
	auth, err := pull.Encode()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := SignILinkRequest(ilClient, auth)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyILinkRequest(ilClient.Public(), auth, sig) {
		t.Fatal("the pull does not verify")
	}
	// A request's signature as a response's.
	if VerifyILinkResponse(ilClient.Public(), auth, sig) {
		t.Error("a request signature verified as a response's")
	}
	if _, err := ParseILinkResponseAuth(auth); err == nil {
		t.Error("a request AUTH parsed as a response's")
	}
	// A pull signed for B presented to C: its aud names B, and naming C
	// breaks the signature.
	if a, _ := ParseILinkRequestAuth(auth); a.Aud != ilServer.NodeID() || a.Aud == ilOther.NodeID() {
		t.Error("aud does not name B")
	}
	toC := pull
	toC.Aud = ilOther.NodeID()
	cAuth, _ := toC.Encode()
	if VerifyILinkRequest(ilClient.Public(), cAuth, sig) {
		t.Error("the pull for B verified as one for C")
	}
	// A hello signed as a pull: the hello AUTH names route hello and the
	// pull's signature does not cover it; a hello with a pull's fields is
	// refused; the pull with r rewritten to hello is refused.
	hello := ILinkRequestAuth{Route: ILinkHello, Aud: pull.Aud, Nonce: pull.Nonce, Time: pull.Time}
	hAuth, _ := hello.Encode()
	if a, err := ParseILinkRequestAuth(hAuth); err != nil || a.Route == ILinkPull {
		t.Errorf("hello AUTH: %+v %v", a, err)
	}
	if VerifyILinkRequest(ilClient.Public(), hAuth, sig) {
		t.Error("the pull's signature verified over a hello")
	}
	if _, err := ParseILinkRequestAuth(bytes.Replace(auth, []byte(`"r":"pull"`), []byte(`"r":"hello"`), 1)); err == nil {
		t.Error("a hello AUTH with node, run and h parsed")
	}
	hSig, _ := ilClient.Sign(ILinkRequestDomain, hAuth)
	pAsHello := bytes.Replace(hAuth, []byte(`"r":"hello"`), []byte(`"r":"pull"`), 1)
	if _, err := ParseILinkRequestAuth(pAsHello); err == nil || VerifyILinkRequest(ilClient.Public(), pAsHello, hSig) {
		t.Error("a hello became a pull")
	}
	// A response to one request presented for another, and under another
	// server's key.
	resp := ILinkResponseAuth{Route: ILinkPull, Node: ilServer.NodeID(), Aud: ilClient.NodeID(), ReqHash: ILinkHash(auth),
		Status: 200, Time: ilTime, Run: ilRun, BodyHash: emptyHash}
	rAuth, err := resp.Encode()
	if err != nil {
		t.Fatal(err)
	}
	rSig, err := SignILinkResponse(ilServer, rAuth)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyILinkResponse(ilServer.Public(), rAuth, rSig) || !resp.Answers(auth) {
		t.Fatal("the answer does not verify")
	}
	if resp.Answers(cAuth) || resp.Answers(hAuth) {
		t.Error("an answer bound to another request")
	}
	if VerifyILinkResponse(ilOther.Public(), rAuth, rSig) || VerifyILinkRequest(ilServer.Public(), rAuth, rSig) {
		t.Error("an answer verified under another key or domain")
	}
	if VerifyILinkResponse(nil, rAuth, rSig) {
		t.Error("verified with no key")
	}
	// One bit flipped in only the ML-DSA-87 half or only the P-384 half
	// fails both link verifiers.
	for _, at := range []int{0, MLDSASignatureSize - 1, MLDSASignatureSize, SignatureSize - 1} {
		bad := bytes.Clone(sig)
		bad[at] ^= 1
		if VerifyILinkRequest(ilClient.Public(), auth, bad) {
			t.Errorf("a request signature with byte %d flipped verified", at)
		}
		bad = bytes.Clone(rSig)
		bad[at] ^= 1
		if VerifyILinkResponse(ilServer.Public(), rAuth, bad) {
			t.Errorf("a response signature with byte %d flipped verified", at)
		}
	}
}

// TestILinkEncodeRefusesWhatParseRefuses: the encoders never emit an AUTH,
// parameters or answer their parsers refuse.
func TestILinkEncodeRefusesWhatParseRefuses(t *testing.T) {
	for _, a := range []ILinkRequestAuth{{}, {Route: ILinkHello}, {Route: "x"}} {
		if _, err := a.Encode(); err == nil {
			t.Errorf("encoded %+v", a)
		}
	}
	p := ilPullAuth()
	p.Key = ILinkKey(ilOther.Public())
	if _, err := p.Encode(); err == nil {
		t.Error("encoded a key that does not hash to node")
	}
	if _, err := (ILinkResponseAuth{Route: ILinkPull, Status: 503}).Encode(); err == nil {
		t.Error("encoded an empty response")
	}
	if _, err := (ILinkFileAnswer{}).Encode(ILinkGet, 204); err == nil {
		t.Error("encoded a 204 answer")
	}
	if err := WriteILinkHead(io.Discard, []byte("{}"), make([]byte, 10)); err == nil {
		t.Error("wrote a short signature")
	}
	if err := WriteILinkHead(io.Discard, []byte(" {}"), nil); err == nil {
		t.Error("wrote AUTH with leading whitespace")
	}
	if _, err := SignILinkResponse(nil, []byte("{}")); err == nil {
		t.Error("signed with no key")
	}
	k, err := ParseILinkKey(ILinkKey(ilClient.Public()))
	if err != nil || !k.Equal(ilClient.Public()) {
		t.Fatal("key round trip")
	}
	if tm, ok := ParseILinkTime(ilTime); !ok || !tm.Equal(vCreated) {
		t.Fatal("time round trip")
	}
	// File answers: a field forbidden for the (op, status) and invalid
	// UTF-8 in a detail are refused, never dropped or replaced.
	for _, c := range []struct {
		a  ILinkFileAnswer
		op string
		st int
	}{
		{ILinkFileAnswer{Total: 10, Offset: 5, Have: 5}, ILinkPut, 200},
		{ILinkFileAnswer{Total: 10, Have: 5}, ILinkPut, 200},
		{ILinkFileAnswer{Offset: 5, Have: 5}, ILinkPut, 200},
		{ILinkFileAnswer{Total: 10, State: "not_yet"}, ILinkGet, 202},
		{ILinkFileAnswer{Total: 10, Offset: 5, Error: "not_held"}, ILinkGet, 404},
		{ILinkFileAnswer{Offset: 5, Error: "unavailable"}, ILinkGet, 503},
		{ILinkFileAnswer{Have: 5, Total: 10}, ILinkGet, 200},
		{ILinkFileAnswer{Error: "unavailable", Detail: "\xff"}, ILinkGet, 503},
		{ILinkFileAnswer{State: "not_yet"}, ILinkPut, 202},
		{ILinkFileAnswer{Have: 5}, "del", 200},
	} {
		if out, err := c.a.Encode(c.op, c.st); err == nil {
			t.Errorf("encoded %+v as %s %d: %s", c.a, c.op, c.st, out)
		}
	}
	if out, err := (ILinkFileAnswer{Error: "unavailable", Detail: "caf\u00e9"}).Encode(ILinkGet, 503); err != nil || !strings.Contains(string(out), "caf\u00e9") {
		t.Errorf("a valid UTF-8 detail: %s %v", out, err)
	}
	// The writers refuse what the readers would.
	for _, c := range []struct {
		auth, body []byte
	}{{[]byte("{} "), []byte("{}")}, {[]byte("{"), []byte("{}")}, {[]byte("{}"), nil}, {[]byte("{}"), []byte{}}} {
		if err := WriteILinkEnvelope(io.Discard, c.auth, nil, c.body, nil); err == nil {
			t.Errorf("wrote AUTH %q with BODY %q", c.auth, c.body)
		}
	}
	// The pairing checks refuse an unknown op or (op, status).
	if CheckILinkFileRequest(ILinkRequestAuth{Route: ILinkFile}, ILinkFileParams{}) == nil ||
		CheckILinkFileRequest(ILinkRequestAuth{Route: ILinkFile}, ILinkFileParams{Op: "del"}) == nil {
		t.Error("a file request with no known op passed")
	}
	for _, c := range []struct {
		op string
		st int
	}{{"put", 202}, {"del", 200}, {"", 404}, {"get", 204}, {"put", 206}} {
		if CheckILinkFileAnswer(c.op, ILinkResponseAuth{Route: ILinkFile, Status: c.st}, ILinkFileAnswer{}) == nil {
			t.Errorf("file answer %q %d passed", c.op, c.st)
		}
	}
}
