package core

import (
	"bufio"
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/cryptotest"
)

// Golden vectors of the inspectable link (PROTOCOL 11), in one file.
// Regenerate after a deliberate format change with:
//
//	go test ./internal/core -run TestILinkVectors -update
const ilinkVectorFile = "testdata/ilink-vectors.json"

// The vectors' parties: the client is test key A, the server test key B,
// and test key C another server. Fixed nonces, runs and time.
var (
	ilClient = keyA
	ilServer = keyB
	ilOther  = keyC
	ilTime   = ILinkTime(vCreated)
	ilRun    = "0f0e0d0c0b0a09080706050403020100"
)

func ilNonce(i byte) string { return strings.Repeat(hex.EncodeToString([]byte{i}), 16) }

type ilinkVectors struct {
	Note       string        `json:"note"`
	ClientSeed string        `json:"client_key_seed"`
	ServerSeed string        `json:"server_key_seed"`
	OtherSeed  string        `json:"other_key_seed"`
	ClientNode string        `json:"client_node"`
	ServerNode string        `json:"server_node"`
	OtherNode  string        `json:"other_node"`
	Vectors    []ilinkVector `json:"vectors"`
}

// ilinkVector is one case. Kind says which parser reads Auth or Body:
// request, response, head (Envelope through ReadILinkHead), file_params,
// file_answer (Op, Status) or hello_answer. Refused is the text the
// refusal must contain; empty means accepted. Verifies, when present, is
// whether Sig verifies over Auth's exact octets under Domain with
// Signer's key (client, server or other).
type ilinkVector struct {
	Name     string `json:"name"`
	Note     string `json:"note"`
	Kind     string `json:"kind"`
	Auth     string `json:"auth,omitempty"`
	Sig      string `json:"sig,omitempty"` // Base64
	Domain   string `json:"domain,omitempty"`
	Signer   string `json:"signer,omitempty"`
	Verifies *bool  `json:"verifies,omitempty"`
	Body     string `json:"body,omitempty"`
	Chunk    string `json:"chunk,omitempty"`    // Base64
	Envelope string `json:"envelope,omitempty"` // Base64 of the whole HTTP body
	Answers  string `json:"answers,omitempty"`  // the request vector this response answers
	RH       string `json:"rh,omitempty"`       // SHA-384 of Auth (requests)
	H        string `json:"h,omitempty"`        // SHA-384 of Body
	CH       string `json:"ch,omitempty"`       // SHA-384 of Chunk
	Op       string `json:"op,omitempty"`
	Status   int    `json:"status,omitempty"`
	Refused  string `json:"refused,omitempty"`
}

func ilKey(who string) *PrivateKey {
	switch who {
	case "client":
		return ilClient
	case "server":
		return ilServer
	}
	return ilOther
}

func sha384Hex(b []byte) string { s := sha512.Sum384(b); return hex.EncodeToString(s[:]) }

func boolp(b bool) *bool { return &b }

// ilBuilder makes vectors in order, so the fixed random source gives the
// same signatures every run.
type ilBuilder struct {
	t  testing.TB
	vs []ilinkVector
}

func (b *ilBuilder) must(out []byte, err error) []byte {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	return out
}

func (b *ilBuilder) sign(domain, signer string, auth []byte) []byte {
	b.t.Helper()
	sig, err := ilKey(signer).Sign(domain, auth)
	if err != nil {
		b.t.Fatal(err)
	}
	return sig
}

// message adds an accepted, signed message (sig nil: a hello request) with
// its envelope.
func (b *ilBuilder) message(name, note, kind, signer string, auth []byte, body string, chunk []byte, answers string) {
	b.t.Helper()
	domain := ILinkRequestDomain
	if kind == "response" {
		domain = ILinkResponseDomain
	}
	var sig []byte
	if signer != "" {
		sig = b.sign(domain, signer, auth)
	}
	var env bytes.Buffer
	if err := WriteILinkEnvelope(&env, auth, sig, []byte(body), chunk); err != nil {
		b.t.Fatal(err)
	}
	v := ilinkVector{Name: name, Note: note, Kind: kind, Auth: string(auth), Body: body,
		Envelope: base64.StdEncoding.EncodeToString(env.Bytes()), Answers: answers, H: sha384Hex([]byte(body))}
	if sig != nil {
		v.Sig, v.Domain, v.Signer, v.Verifies = base64.StdEncoding.EncodeToString(sig), domain, signer, boolp(true)
	}
	if kind == "request" {
		v.RH = sha384Hex(auth)
	}
	if chunk != nil {
		v.Chunk, v.CH = base64.StdEncoding.EncodeToString(chunk), sha384Hex(chunk)
	}
	b.vs = append(b.vs, v)
}

func (b *ilBuilder) refused(name, note, kind, auth, why string) {
	b.vs = append(b.vs, ilinkVector{Name: name, Note: note, Kind: kind, Auth: auth, Refused: why})
}

// crossSig adds a signature that must not verify: sig made under one
// context, checked under another.
func (b *ilBuilder) crossSig(name, note string, auth, sig []byte, domain, signer string) {
	b.vs = append(b.vs, ilinkVector{Name: name, Note: note, Kind: "signature", Auth: string(auth),
		Sig: base64.StdEncoding.EncodeToString(sig), Domain: domain, Signer: signer, Verifies: boolp(false)})
}

func (b *ilBuilder) find(name string) ilinkVector {
	for _, v := range b.vs {
		if v.Name == name {
			return v
		}
	}
	b.t.Fatalf("no vector %s", name)
	return ilinkVector{}
}

// Bodies the vectors carry. The pull and join bodies stand for the pinned
// routes' objects, which core does not check here.
const (
	ilPullBody   = `{"v":3,"room":"r_00112233445566778899aabbccddeeff"}`
	ilPullAnswer = `{"v":3,"records":[]}`
	ilJoinBody   = `{"v":3,"op":"open"}`
)

func ilPullAuth() ILinkRequestAuth {
	return ILinkRequestAuth{Route: ILinkPull, Aud: ilServer.NodeID(), Nonce: ilNonce(2), Time: ilTime,
		Node: ilClient.NodeID(), Run: ilRun, BodyHash: ILinkHash([]byte(ilPullBody))}
}

func buildILinkVectors(t testing.TB) ilinkVectors {
	b := &ilBuilder{t: t}
	A, B, C := ilClient.NodeID(), ilServer.NodeID(), ilOther.NodeID()

	// Requests, one per route and op.
	hello := ILinkRequestAuth{Route: ILinkHello, Aud: B, Nonce: ilNonce(1), Time: ilTime}
	b.message("request-hello", "a hello request: unsigned, SIG empty, BODY {}", "request", "",
		b.must(hello.Encode()), ILinkHelloRequestBody, nil, "")
	pull := ilPullAuth()
	pullAuth := b.must(pull.Encode())
	b.message("request-pull", "a pull request", "request", "client", pullAuth, ilPullBody, nil, "")
	pk := pull
	pk.Nonce, pk.Key = ilNonce(3), ILinkKey(ilClient.Public())
	b.message("request-pull-key", "a pull request carrying key, after an unknown_key hint", "request", "client",
		b.must(pk.Encode()), ilPullBody, nil, "")
	join := ILinkRequestAuth{Route: ILinkJoin, Aud: B, Nonce: ilNonce(4), Time: ilTime, Node: A, Run: ilRun,
		BodyHash: ILinkHash([]byte(ilJoinBody)), Key: ILinkKey(ilClient.Public())}
	b.message("request-join", "a join request: key required", "request", "client", b.must(join.Encode()), ilJoinBody, nil, "")
	getParams := string(b.must(ILinkFileParams{Op: ILinkGet, Room: vRoom, Msg: fakeID("msg"), SHA384: HashHex([]byte("file")), Offset: 0}.Encode()))
	get := ILinkRequestAuth{Route: ILinkFile, Aud: B, Nonce: ilNonce(5), Time: ilTime, Node: A, Run: ilRun,
		BodyHash: ILinkHash([]byte(getParams))}
	b.message("request-file-get", "a file fetch at offset 0, the one zero allowed", "request", "client",
		b.must(get.Encode()), getParams, nil, "")
	chunk := []byte("chunk with } and { and \" inside, and a final }")
	putParams := string(b.must(ILinkFileParams{Op: ILinkPut, Room: vRoom, Msg: fakeID("msg"), SHA384: HashHex([]byte("file")), Offset: 0, Total: 100}.Encode()))
	put := ILinkRequestAuth{Route: ILinkFile, Aud: B, Nonce: ilNonce(6), Time: ilTime, Node: A, Run: ilRun,
		BodyHash: ILinkHash([]byte(putParams)), ChunkHash: ILinkHash(chunk), ChunkLen: int64(len(chunk))}
	b.message("request-file-put", "a file upload with CHUNK, ch and cl", "request", "client",
		b.must(put.Encode()), putParams, chunk, "")

	// Signed bytes are the received octets (second review 5.2): the pull's
	// fields in another order with whitespace, signed as they are.
	reBody := " {\"v\": 3 } "
	reordered := []byte("{ \"h\" : \"" + ILinkHash([]byte(reBody)) + "\",\n\t\"run\":\"" + ilRun + "\" , \"node\":\"" + A +
		"\", \"t\":\"" + ilTime + "\", \"n\":\"" + ilNonce(7) + "\", \"aud\":\"" + B + "\", \"r\":\"pull\", \"v\":3 }")
	b.message("request-pull-reordered", "the pull's fields reordered with whitespace: verifies and hashes over these octets, not a re-serialisation",
		"request", "client", reordered, reBody, nil, "")

	// Responses.
	helloReq := b.find("request-hello")
	helloBody := string(EncodeILinkHelloAnswer(vCreated))
	ha := ILinkResponseAuth{Route: ILinkHello, Node: B, ReqHash: helloReq.RH, Status: 200, Time: ilTime, Run: ilRun,
		BodyHash: ILinkHash([]byte(helloBody)), Key: ILinkKey(ilServer.Public())}
	b.message("response-hello", "a hello answer: key and run, no aud", "response", "server", b.must(ha.Encode()), helloBody, nil, "request-hello")
	pa := ILinkResponseAuth{Route: ILinkPull, Node: B, Aud: A, ReqHash: ILinkHash(pullAuth), Status: 200, Time: ilTime,
		Run: ilRun, BodyHash: ILinkHash([]byte(ilPullAnswer))}
	b.message("response-pull", "a pull answer", "response", "server", b.must(pa.Encode()), ilPullAnswer, nil, "request-pull")
	busy := `{"error":"unavailable","detail":"body slots"}`
	pb := pa
	pb.Status, pb.RetryAfter, pb.BodyHash = 503, 7, ILinkHash([]byte(busy))
	b.message("response-pull-503", "a signed 503 with ra", "response", "server", b.must(pb.Encode()), busy, nil, "request-pull")
	getReq := b.find("request-file-get")
	whole := []byte("the whole file")
	wholeBody := string(b.must(ILinkFileAnswer{Total: int64(len(whole))}.Encode(ILinkGet, 200)))
	fa := ILinkResponseAuth{Route: ILinkFile, Node: B, Aud: A, ReqHash: getReq.RH, Status: 200, Time: ilTime, Run: ilRun,
		BodyHash: ILinkHash([]byte(wholeBody)), ChunkHash: ILinkHash(whole), ChunkLen: int64(len(whole))}
	b.message("response-file-200", "a whole file at offset 0", "response", "server", b.must(fa.Encode()), wholeBody, whole, "request-file-get")
	part := []byte("first part")
	partBody := string(b.must(ILinkFileAnswer{Total: 100, Offset: 0}.Encode(ILinkGet, 206)))
	fp := fa
	fp.Status, fp.BodyHash, fp.ChunkHash, fp.ChunkLen = 206, ILinkHash([]byte(partBody)), ILinkHash(part), int64(len(part))
	b.message("response-file-206", "a first chunk of a larger file: 206 at offset 0", "response", "server", b.must(fp.Encode()), partBody, part, "request-file-get")
	notYet := string(b.must(ILinkFileAnswer{State: "not_yet"}.Encode(ILinkGet, 202)))
	fw := ILinkResponseAuth{Route: ILinkFile, Node: B, Aud: A, ReqHash: getReq.RH, Status: 202, Time: ilTime, Run: ilRun,
		BodyHash: ILinkHash([]byte(notYet)), RetryAfter: 30}
	b.message("response-file-202", "not yet held: 202 with ra", "response", "server", b.must(fw.Encode()), notYet, nil, "request-file-get")
	notHeld := string(b.must(ILinkFileAnswer{Error: "not_held"}.Encode(ILinkGet, 404)))
	fn := fw
	fn.Status, fn.RetryAfter, fn.BodyHash = 404, 0, ILinkHash([]byte(notHeld))
	b.message("response-file-404", "not_held: the same signed 404, no detail", "response", "server", b.must(fn.Encode()), notHeld, nil, "request-file-get")
	putReq := b.find("request-file-put")
	have := string(b.must(ILinkFileAnswer{Have: int64(len(chunk))}.Encode(ILinkPut, 200)))
	fh := ILinkResponseAuth{Route: ILinkFile, Node: B, Aud: A, ReqHash: putReq.RH, Status: 200, Time: ilTime, Run: ilRun,
		BodyHash: ILinkHash([]byte(have))}
	b.message("response-file-put", "an upload's acknowledgement: have = offset + cl", "response", "server", b.must(fh.Encode()), have, nil, "request-file-put")

	// Refusals of TestILinkAuthStrict, as octets.
	base := `"v":3,"r":"pull","aud":"` + B + `","n":"` + ilNonce(2) + `","t":"` + ilTime + `","node":"` + A + `","run":"` + ilRun + `","h":"` + pull.BodyHash + `"`
	b.refused("refuse-duplicate-key", "n twice", "request", `{`+base+`,"n":"`+ilNonce(3)+`"}`, "json")
	b.refused("refuse-unknown-route", "r is not a route", "request", strings.Replace(`{`+base+`}`, `"r":"pull"`, `"r":"dial"`, 1), "bad r")
	b.refused("refuse-unknown-field", "a field PROTOCOL 11.4 does not name", "request", `{`+base+`,"x":1}`, "unknown field")
	b.refused("refuse-forbidden-ch-on-pull", "ch and cl on a pull", "request", `{`+base+`,"ch":"`+pull.BodyHash+`","cl":5}`, "forbidden ch")
	b.refused("refuse-forbidden-node-on-hello", "node on a hello request", "request",
		`{"v":3,"r":"hello","aud":"`+B+`","n":"`+ilNonce(1)+`","t":"`+ilTime+`","node":"`+A+`"}`, "forbidden node")
	b.refused("refuse-key-not-node", "key is C's, node is A", "request", `{`+base+`,"key":"`+ILinkKey(ilOther.Public())+`"}`, "key not node")
	b.refused("refuse-join-without-key", "key is required on join", "request", strings.Replace(`{`+base+`}`, `"r":"pull"`, `"r":"join"`, 1), "missing key")
	b.refused("refuse-auth-too-long", "6,145 bytes: whitespace inside AUTH counts", "request", `{`+base+strings.Repeat(" ", ILinkAuthMax-len(base)-1)+`}`, "size")
	b.refused("refuse-response-ra-on-hello", "ra is forbidden on a hello answer", "response",
		`{"v":3,"r":"hello","node":"`+B+`","rh":"`+helloReq.RH+`","st":503,"t":"`+ilTime+`","run":"`+ilRun+`","h":"`+emptyHash+`","ra":5,"key":"`+ILinkKey(ilServer.Public())+`"}`, "forbidden ra")
	b.refused("refuse-response-no-ra-on-429", "ra is required with st 429", "response",
		`{"v":3,"r":"pull","node":"`+B+`","aud":"`+A+`","rh":"`+helloReq.RH+`","st":429,"t":"`+ilTime+`","run":"`+ilRun+`","h":"`+emptyHash+`"}`, "missing ra")
	short := b.find("request-pull").Envelope
	env, _ := base64.StdEncoding.DecodeString(short)
	sigStart := bytes.Index(env, []byte(`"sig":"`)) + len(`"sig":"`)
	cut := append(append([]byte{}, env[:sigStart]...), env[sigStart+1:]...)
	b.vs = append(b.vs, ilinkVector{Name: "refuse-sig-6299", Note: "SIG one character short", Kind: "head",
		Envelope: base64.StdEncoding.EncodeToString(cut), Refused: "sig"})
	long := append(append(append([]byte{}, env[:sigStart]...), 'A'), env[sigStart:]...)
	b.vs = append(b.vs, ilinkVector{Name: "refuse-sig-6301", Note: "SIG one character long", Kind: "head",
		Envelope: base64.StdEncoding.EncodeToString(long), Refused: "sig size"})

	// Cross-context refusals.
	pullReq := b.find("request-pull")
	pullSig, _ := base64.StdEncoding.DecodeString(pullReq.Sig)
	b.crossSig("cross-request-sig-as-response", "a request's signature checked as a response's", pullAuth, pullSig, ILinkResponseDomain, "client")
	b.refused("cross-request-auth-as-response", "a request's AUTH parsed as a response's", "response", string(pullAuth), "unknown field")
	toC := pull
	toC.Aud = C
	b.crossSig("cross-pull-for-b-presented-to-c", "the pull signed for B with aud rewritten to C", b.must(toC.Encode()), pullSig, ILinkRequestDomain, "client")
	helloAsPull := ILinkRequestAuth{Route: ILinkHello, Aud: B, Nonce: ilNonce(2), Time: ilTime}
	hb := b.must(helloAsPull.Encode())
	b.crossSig("cross-hello-signed-as-pull", "the pull's signature over a hello AUTH", hb, pullSig, ILinkRequestDomain, "client")
	b.refused("cross-hello-with-pull-fields", "a hello AUTH carrying a pull's node, run and h", "request",
		strings.Replace(`{`+base+`}`, `"r":"pull"`, `"r":"hello"`, 1), "forbidden node")
	respSig, _ := base64.StdEncoding.DecodeString(b.find("response-pull").Sig)
	b.crossSig("cross-response-sig-as-request", "a response's signature checked as a request's", []byte(b.find("response-pull").Auth), respSig, ILinkRequestDomain, "server")
	b.crossSig("cross-response-from-other-server", "B's answer checked under C's key", []byte(b.find("response-pull").Auth), respSig, ILinkResponseDomain, "other")

	return ilinkVectors{
		Note:       "PROTOCOL 11 vectors: AUTH octets, signatures, hashes and envelopes. Keys come from the seeds as testKey in vectors_test.go derives them.",
		ClientSeed: "a2p2 test key A", ServerSeed: "a2p2 test key B", OtherSeed: "a2p2 test key C",
		ClientNode: A, ServerNode: B, OtherNode: C, Vectors: b.vs,
	}
}

// TestILinkVectors: the golden file is what the builder makes, and every
// vector in the file holds when checked with encoding/json, crypto/sha512
// and encoding/base64 rather than the code under test where it can be.
func TestILinkVectors(t *testing.T) {
	cryptotest.SetGlobalRandom(t, 11) // reproducible signatures
	built := buildILinkVectors(t)
	got, err := json.MarshalIndent(built, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *update {
		if err := os.WriteFile(ilinkVectorFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(ilinkVectorFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs from the builder; regenerate with -update if the change is deliberate", ilinkVectorFile)
	}
	var file ilinkVectors
	if err := json.Unmarshal(want, &file); err != nil {
		t.Fatal(err)
	}
	if file.ClientNode != testKey(file.ClientSeed).NodeID() || file.ServerNode != testKey(file.ServerSeed).NodeID() {
		t.Fatal("seeds do not give the nodes named")
	}
	byName := map[string]ilinkVector{}
	for _, v := range file.Vectors {
		byName[v.Name] = v
	}
	for _, v := range file.Vectors {
		t.Run(v.Name, func(t *testing.T) { checkILinkVector(t, v, byName) })
	}
}

func checkILinkVector(t *testing.T, v ilinkVector, byName map[string]ilinkVector) {
	auth := []byte(v.Auth)
	if v.Verifies != nil {
		sig, err := base64.StdEncoding.DecodeString(v.Sig)
		if err != nil {
			t.Fatal(err)
		}
		var ok bool
		pub := ilKey(v.Signer).Public()
		if v.Domain == ILinkRequestDomain {
			ok = VerifyILinkRequest(pub, auth, sig)
		} else {
			ok = VerifyILinkResponse(pub, auth, sig)
		}
		if ok != *v.Verifies {
			t.Fatalf("signature verifies = %v, want %v", ok, *v.Verifies)
		}
	}
	var err error
	switch v.Kind {
	case "request":
		var a ILinkRequestAuth
		if a, err = ParseILinkRequestAuth(auth); err == nil && v.RH != "" && sha384Hex(auth) != v.RH {
			t.Fatal("rh is not SHA-384 of the AUTH octets")
		}
		if err == nil && a.Key != "" {
			_, err = ILinkRequestKey(a) // a key not hashing to node is refused here, not by the parse
		}
		if err == nil && v.Refused == "" && v.Sig != "" && (a.BodyHash != v.H || a.ChunkHash != v.CH) {
			t.Fatal("the signed h or ch is not the hash of the BODY or CHUNK carried")
		}
	case "response":
		var a ILinkResponseAuth
		if a, err = ParseILinkResponseAuth(auth); err == nil && (a.BodyHash != v.H || a.ChunkHash != v.CH) {
			t.Fatal("the signed h or ch is not the hash of the BODY or CHUNK carried")
		}
		if err == nil && v.Answers != "" {
			req := []byte(byName[v.Answers].Auth)
			if !a.Answers(req) || a.ReqHash != sha384Hex(req) {
				t.Fatal("the response does not answer its request")
			}
			if a.Route == ILinkFile {
				op := ILinkGet
				if v.Answers == "request-file-put" {
					op = ILinkPut
				}
				ans, err := ParseILinkFileAnswer(op, a.Status, []byte(v.Body))
				if err == nil {
					err = CheckILinkFileAnswer(op, a, ans)
				}
				if err != nil {
					t.Fatalf("file answer: %v", err)
				}
			}
		}
	case "head":
		env, _ := base64.StdEncoding.DecodeString(v.Envelope)
		_, err = ReadILinkHead(bufio.NewReader(bytes.NewReader(env)))
	case "signature":
		return
	default:
		t.Fatalf("unknown kind %q", v.Kind)
	}
	if v.Refused != "" {
		if !errors.Is(err, ErrILinkMalformed) || !strings.Contains(err.Error(), v.Refused) {
			t.Fatalf("got %v, want a refusal naming %q", err, v.Refused)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if v.H != sha384Hex([]byte(v.Body)) {
		t.Fatal("h is not SHA-384 of the BODY octets")
	}
	if v.Envelope == "" {
		return
	}
	// The envelope, read back by the scanner, gives the exact parts; and its
	// bytes are what an independent writer would make.
	env, _ := base64.StdEncoding.DecodeString(v.Envelope)
	chunk, _ := base64.StdEncoding.DecodeString(v.Chunk)
	want := `{"auth":` + v.Auth + `,"sig":"` + v.Sig + `","body":` + v.Body + `}` + string(chunk)
	if string(env) != want {
		t.Fatal("envelope is not the parts joined as PROTOCOL 11.3 writes them")
	}
	if v.CH != "" && v.CH != sha384Hex(chunk) {
		t.Fatal("ch is not SHA-384 of CHUNK")
	}
	r := bufio.NewReader(bytes.NewReader(env))
	head, err := ReadILinkHead(r)
	if err != nil {
		t.Fatal(err)
	}
	if string(head.Auth) != v.Auth || base64.StdEncoding.EncodeToString(head.Sig) != v.Sig || (v.Sig == "") != (head.Sig == nil) {
		t.Fatal("head parts differ")
	}
	var body, gotChunk []byte
	var sum string
	route := strings.SplitN(strings.TrimPrefix(v.Name, v.Kind+"-"), "-", 2)[0]
	if route == ILinkFile {
		if body, sum, err = ReadILinkFileParams(r); err == nil {
			// The limit is the signed cl (0 when the message has none).
			var cl int64
			if v.Kind == "request" {
				a, _ := ParseILinkRequestAuth(head.Auth)
				cl = a.ChunkLen
			} else {
				a, _ := ParseILinkResponseAuth(head.Auth)
				cl = a.ChunkLen
			}
			gotChunk, _, err = ReadILinkChunk(r, cl)
		}
	} else {
		body, sum, err = ReadILinkJSONBody(r, ILinkBodyMax(route, v.Kind == "response"))
	}
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != v.Body || sum != v.H || !bytes.Equal(gotChunk, chunk) {
		t.Fatal("body or chunk read back differs")
	}
}
