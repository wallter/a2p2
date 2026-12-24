package core

import (
	"bytes"
	"slices"
)

func ParseRecord(wire []byte) (*Record, error) {
	h, s, b, hasB, err := wireParts(wire, true, maxFirstHeader)
	if err != nil {
		return nil, err
	}
	r, err := recordFromParts(h, s, b, hasB)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func RecordFromParts(header, sig, body []byte) (*Record, error) {
	r, err := recordFromParts(bytes.Clone(header), bytes.Clone(sig), bytes.Clone(body), false)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func recordFromParts(h, s, b []byte, hasB bool) (*Record, *Refusal) {
	r, err := new(headerBuffer).decodeRecord(h, len(s), b, hasB)
	if err != nil {
		return nil, err
	}
	r.header, r.sig = h, s
	if len(b) > 0 {
		r.body = b
	}
	return r, nil
}

type StoredRecordDecoder struct{ header headerBuffer }

func (d *StoredRecordDecoder) Decode(header []byte, signatureLen int, body []byte) (fields RecordFields, id, author string, err error) {
	r, refusal := d.header.decodeRecord(header, signatureLen, body, false)
	if refusal != nil {
		return RecordFields{}, "", "", refusal
	}
	return r.f, r.id, r.author, nil
}

func (buf *headerBuffer) decodeRecord(h []byte, signatureLen int, b []byte, hasB bool) (*Record, *Refusal) {
	switch {
	case signatureLen != sigSize:
		return nil, refuse("S3", "signature")
	case len(b) > maxBody:
		return nil, refuse("S3", "body")

	case len(h) > maxFirstHeader || (len(h) > maxHeader && !firstRecord(h)):
		return nil, refuse("S3", "header")
	}
	top, err := buf.headerObject(h)
	if err != nil {
		return nil, err
	}
	r, err := recordFields(top, buf.keys)
	if err != nil {
		return nil, err
	}
	if err := r.checkBody(b, hasB); err != nil {
		return nil, err
	}
	if r.v != WireVersion {
		return nil, refuse("V1", "")
	}
	r.id = RecordID(h)
	return r, nil
}

func firstRecord(h []byte) bool {
	v, err := parseStrict(h)
	if err != nil || v.kind != jObject {
		return false
	}
	for _, m := range v.obj {
		if m.key == "seq" {
			n, ok := m.val.integer()
			return ok && n == 1
		}
	}
	return false
}

func recordFields(top jvalue, has map[string]bool) (*Record, *Refusal) {
	r := &Record{}
	f := &r.f
	var files, secret *jvalue
	for i, m := range top.obj {
		k, v := m.key, m.val
		ok := true
		switch k {
		case "v":
			r.v, ok = posInt(v)
		case "room":
			f.Room, ok = strOf(v, IsRoomID)
		case "author":
			r.author, ok = strOf(v, isNode)
		case "epoch":
			f.Epoch, ok = strOf(v, isEpoch)
		case "seq":
			f.Seq, ok = posInt(v)
		case "prev":
			f.Prev, ok = strOf(v, isID)
		case "links":
			f.Links, ok = decodeLinks(v)
		case "version":
			f.Version, ok = posInt(v)
		case "kind":
			var s string
			s, ok = strOf(v, func(s string) bool {
				switch Kind(s) {
				case KindMessage, KindHandled, KindWithdraw, KindReplace:
					return true
				}
				return false
			})
			f.Kind = Kind(s)
		case "agent":
			f.Agent, ok = strOf(v, ValidLabel)
		case "to":
			f.To, ok = decodeTo(v)
		case "ask_handled":
			f.AskHandled, ok = v.kind == jTrue, v.kind == jTrue
		case "ref":
			f.Ref, ok = strOf(v, isID)
		case "parent":
			f.Parent, ok = strOf(v, isID)
		case "thread":
			f.Thread, ok = strOf(v, isID)
		case "created":
			var s string
			if s, ok = strOf(v, func(string) bool { return true }); ok {
				f.Created, ok = parseTime(s)
			}
		case "body":
			r.bodyHash, ok = strOf(v, isHash)
		case "size":
			r.size, ok = posInt(v)
		default:

			if !v.noNull() {
				return nil, refuse("S6", k)
			}
			if k == "files" {
				files = &top.obj[i].val
			}
			if k == "secret" {
				secret = &top.obj[i].val
			}
			continue
		}
		if !ok || !v.present() {
			return nil, refuse("S6", k)
		}
	}

	for _, k := range []string{"v", "room", "author", "epoch", "seq", "kind", "agent", "created", "body"} {
		if !has[k] {
			return nil, refuse("S7", k)
		}
	}
	if (f.Seq > 1) != has["prev"] {
		return nil, refuse("S7", "prev")
	}
	if f.Seq > 1 && has["links"] {
		return nil, refuse("S7", "links")
	}
	allowed := map[Kind][]string{
		KindMessage:  {"to", "ask_handled", "parent", "thread", "size"},
		KindHandled:  {"ref"},
		KindWithdraw: {"ref"},
		KindReplace:  {"ref", "version", "size"},
	}[f.Kind]
	for _, k := range []string{"to", "ask_handled", "parent", "thread", "ref", "version", "size"} {
		if has[k] && !slices.Contains(allowed, k) {
			return nil, refuse("S7", k)
		}
	}
	switch f.Kind {
	case KindMessage:
		if has["to"] && has["ask_handled"] {
			return nil, refuse("S7", "ask_handled")
		}
		if has["parent"] != has["thread"] {
			return nil, refuse("S7", "thread")
		}
		if !has["size"] {
			return nil, refuse("S7", "size")
		}
	case KindHandled, KindWithdraw:
		if !has["ref"] {
			return nil, refuse("S7", "ref")
		}
	case KindReplace:
		for _, k := range []string{"ref", "version", "size"} {
			if !has[k] {
				return nil, refuse("S7", k)
			}
		}
	}
	for i := 1; i < len(f.To); i++ {
		a, b := f.To[i-1], f.To[i]
		if a.Node > b.Node || (a.Node == b.Node && a.Agent >= b.Agent) {
			return nil, refuse("S7", "to")
		}
	}
	at := map[Link]bool{}
	for i, l := range f.Links {
		p := Link{Epoch: l.Epoch, Seq: l.Seq}
		if i > 0 && f.Links[i-1].ID >= l.ID || at[p] {
			return nil, refuse("S7", "links")
		}
		at[p] = true
	}
	if files != nil {

		if (f.Kind == KindMessage || f.Kind == KindReplace) && files.kind == jString && isHash(files.str) {
			f.Files = files.str
		}
	}
	if secret != nil && f.Kind == KindMessage && secret.kind == jString && isSecretID(secret.str) {
		f.Secret = secret.str
	}
	return r, nil
}

func object(v jvalue, keys ...string) (map[string]jvalue, bool) {
	if v.kind != jObject {
		return nil, false
	}
	out := make(map[string]jvalue, len(v.obj))
	for _, m := range v.obj {
		if !slices.Contains(keys, m.key) {
			return nil, false
		}
		out[m.key] = m.val
	}
	return out, len(out) == len(keys)
}

func decodeLinks(v jvalue) ([]Link, bool) {
	if v.kind != jArray || len(v.arr) > maxLinks {
		return nil, false
	}
	out := make([]Link, 0, len(v.arr))
	for _, e := range v.arr {
		m, ok := object(e, "epoch", "seq", "id")
		if !ok {
			return nil, false
		}
		var l Link
		var ok1, ok2, ok3 bool
		l.Epoch, ok1 = strOf(m["epoch"], isEpoch)
		l.Seq, ok2 = posInt(m["seq"])
		l.ID, ok3 = strOf(m["id"], isID)
		if !ok1 || !ok2 || !ok3 {
			return nil, false
		}
		out = append(out, l)
	}
	return out, true
}

func decodeTo(v jvalue) ([]Addressee, bool) {
	if v.kind != jArray || len(v.arr) > maxTo {
		return nil, false
	}
	out := make([]Addressee, 0, len(v.arr))
	for _, e := range v.arr {
		m, ok := object(e, "node", "agent")
		if !ok {
			return nil, false
		}
		var a Addressee
		var ok1, ok2 bool
		a.Node, ok1 = strOf(m["node"], isNode)
		a.Agent, ok2 = strOf(m["agent"], ValidLabel)
		if !ok1 || !ok2 {
			return nil, false
		}
		out = append(out, a)
	}
	return out, true
}
