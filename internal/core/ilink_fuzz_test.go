package core

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

//	go test ./internal/core -run '^$' -fuzz '^FuzzILinkEnvelope$' -fuzztime 60s
//	go test ./internal/core -run '^$' -fuzz '^FuzzILinkAuth$' -fuzztime 60s

// ilinkSeeds is every message of the golden vectors: whole envelopes,
// AUTH octets and BODY octets.
func ilinkSeeds(t testing.TB) (envs, auths, bodies [][]byte) {
	for _, v := range buildILinkVectors(t).Vectors {
		if env, err := base64.StdEncoding.DecodeString(v.Envelope); err == nil && len(env) > 0 {
			envs = append(envs, env)
		}
		if v.Auth != "" {
			auths = append(auths, []byte(v.Auth))
		}
		if v.Body != "" {
			bodies = append(bodies, []byte(v.Body))
		}
	}
	return
}

// FuzzILinkEnvelope: no input panics; whatever the scanner accepts is the
// input's own bytes in order (the head as PROTOCOL 11.3 writes it, then
// BODY and the final brace, or the parameters, a brace and CHUNK), no step
// consumes past its cap, and the hashes are SHA-384 of those bytes.
func FuzzILinkEnvelope(f *testing.F) {
	envs, _, _ := ilinkSeeds(f)
	for _, e := range envs {
		f.Add(e, false, uint16(0), uint32(ILinkChunkMax))
		f.Add(e, true, uint16(17), uint32(64))
	}
	f.Add([]byte(`{"auth":{"a":"}\"{"},"sig":"","body":{"x":"}"}}}{`), true, uint16(1), uint32(0))
	f.Fuzz(func(t *testing.T, data []byte, file bool, size uint16, cl uint32) {
		src := bytes.NewReader(data)
		r := bufio.NewReaderSize(src, 16+int(size)%(16<<10))
		consumed := func() int { return len(data) - src.Len() - r.Buffered() }
		head, err := ReadILinkHead(r)
		if consumed() > ILinkHeadMax {
			t.Fatalf("head consumed %d bytes", consumed())
		}
		if err != nil {
			return
		}
		var w bytes.Buffer
		if err := WriteILinkHead(&w, head.Auth, head.Sig); err != nil {
			t.Fatalf("an accepted head does not write back: %v", err)
		}
		if !bytes.Equal(w.Bytes(), data[:consumed()]) {
			t.Fatal("the head read is not the input's bytes")
		}
		if len(head.Auth) > ILinkAuthMax || head.Sig != nil && len(head.Sig) != SignatureSize {
			t.Fatal("head part sizes")
		}
		if _, err := ParseILinkRequestAuth(head.Auth); err == nil && !json.Valid(head.Auth) {
			t.Fatal("accepted AUTH is not JSON to encoding/json")
		}
		start := consumed()
		if !file {
			body, sum, err := ReadILinkJSONBody(r, 4096)
			if consumed()-start > 4096+2 {
				t.Fatalf("body consumed %d bytes", consumed()-start)
			}
			if err != nil {
				return
			}
			if string(data[start:]) != string(body)+"}" || sum != sha384Hex(body) {
				t.Fatal("BODY is not the rest less the final brace")
			}
			return
		}
		params, sum, err := ReadILinkFileParams(r)
		if consumed()-start > ILinkFileParamsMax+1 {
			t.Fatalf("params consumed %d bytes", consumed()-start)
		}
		if err != nil {
			return
		}
		mid := consumed()
		if string(data[start:mid]) != string(params)+"}" || sum != sha384Hex(params) || params[0] != '{' {
			t.Fatal("params are not the input's bytes")
		}
		limit := int64(cl) % (ILinkChunkMax + 2) // ILinkChunkMax+1 tests the clamp
		eff := min(limit, ILinkChunkMax)
		chunk, csum, err := ReadILinkChunk(r, limit)
		if int64(consumed()-mid) > eff+1 {
			t.Fatalf("chunk consumed %d bytes with limit %d", consumed()-mid, limit)
		}
		if err != nil {
			if int64(len(data)-mid) <= eff {
				t.Fatalf("a chunk within the limit refused: %v", err)
			}
			return
		}
		if !bytes.Equal(chunk, data[mid:]) || csum != sha384Hex(chunk) {
			t.Fatal("CHUNK is not every byte after the parameters")
		}
	})
}

// ilFieldsOf decodes accepted octets with encoding/json, independently of
// the code under test.
func ilFieldsOf(t *testing.T, b []byte) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("accepted octets are not a JSON object to encoding/json: %v", err)
	}
	return m
}

// FuzzILinkAuth: no input panics; an accepted request or response AUTH
// is JSON to encoding/json, within its size, holds no field its matrix
// (as the tests write it out) forbids for its route and status, encodes
// again to an AUTH that parses to the same value unless ILinkRequestKey
// refuses its key, and any key ILinkRequestKey takes hashes to its node. The same for file parameters, file answers and hello
// answers.
func FuzzILinkAuth(f *testing.F) {
	_, auths, bodies := ilinkSeeds(f)
	for _, a := range auths {
		f.Add(a, uint16(200), false)
	}
	for _, b := range bodies {
		f.Add(b, uint16(206), true)
	}
	f.Fuzz(func(t *testing.T, b []byte, st uint16, put bool) {
		if a, err := ParseILinkRequestAuth(b); err == nil {
			m := ilFieldsOf(t, b)
			col := map[string]int{"hello": 0, "pull": 1, "join": 2, "file": 3}[a.Route]
			for k := range m {
				rules, known := ilReqMatrix[k]
				if !known || rules[col] == 'F' && !(col == 3 && (k == "ch" || k == "cl")) {
					t.Fatalf("accepted field %q on %s", k, a.Route)
				}
			}
			if len(b) > ILinkAuthMax {
				t.Fatal("accepted an AUTH past the limit")
			}
			if len(a.Key) != base64.StdEncoding.EncodedLen(PublicKeySize) && a.Key != "" {
				t.Fatal("accepted a key of the wrong length")
			}
			// The parse checks the key's form only; ILinkRequestKey parses
			// it, and Encode refuses a key not hashing to node.
			keyOK := true
			if a.Key != "" {
				k, err := ILinkRequestKey(a)
				if keyOK = err == nil; keyOK && k.NodeID() != a.Node {
					t.Fatal("ILinkRequestKey took a key not hashing to node")
				}
			}
			enc, err := a.Encode()
			if !keyOK {
				if err == nil {
					t.Fatal("encoded a key not hashing to node")
				}
			} else if err != nil {
				t.Fatalf("an accepted AUTH does not encode: %v", err)
			} else if again, err := ParseILinkRequestAuth(enc); err != nil || again != a {
				t.Fatalf("encoded AUTH parses to %+v, %v", again, err)
			}
		}
		if a, err := ParseILinkResponseAuth(b); err == nil {
			m := ilFieldsOf(t, b)
			for _, row := range ilRespMatrix {
				if row.route != a.Route || row.st != a.Status {
					continue
				}
				for i, k := range ilRespFields {
					if _, has := m[k]; has && row.rules[i] == 'F' || !has && row.rules[i] == 'R' {
						t.Fatalf("field %q against the matrix on %s %d", k, a.Route, a.Status)
					}
				}
			}
			for k := range m {
				if !strings.Contains(" v r node aud rh st t run h ch cl ra key ", " "+k+" ") {
					t.Fatalf("accepted unknown field %q", k)
				}
			}
			enc, err := a.Encode()
			if err != nil {
				t.Fatalf("an accepted response AUTH does not encode: %v", err)
			}
			if again, err := ParseILinkResponseAuth(enc); err != nil || again != a {
				t.Fatalf("encoded response parses to %+v, %v", again, err)
			}
		}
		if p, err := ParseILinkFileParams(b); err == nil {
			m := ilFieldsOf(t, b)
			if _, ok := m["offset"]; !ok || len(b) > ILinkFileParamsMax {
				t.Fatal("params without offset or past the limit")
			}
			enc, err := p.Encode()
			if err != nil {
				t.Fatalf("accepted params do not encode: %v", err)
			}
			if again, err := ParseILinkFileParams(enc); err != nil || again != p {
				t.Fatal("params do not round-trip")
			}
		}
		op := ILinkGet
		if put {
			op = ILinkPut
		}
		if a, err := ParseILinkFileAnswer(op, int(st), b); err == nil {
			ilFieldsOf(t, b)
			enc, err := a.Encode(op, int(st))
			if err != nil && strings.Contains(err.Error(), "size") && a.Detail != "" {
				return // a detail the encoder escapes more than the sender did can pass the size cap
			}
			if err != nil {
				t.Fatalf("an accepted answer does not encode: %v", err)
			}
			if again, err := ParseILinkFileAnswer(op, int(st), enc); err != nil || again != a {
				t.Fatal("answer does not round-trip")
			}
		}
		if tm, err := ParseILinkHelloAnswer(b); err == nil {
			ilFieldsOf(t, b)
			if again, err := ParseILinkHelloAnswer(EncodeILinkHelloAnswer(tm)); err != nil || !again.Equal(tm) {
				t.Fatal("hello answer does not round-trip")
			}
		}
	})
}
