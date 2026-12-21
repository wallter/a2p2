package core

import (
	"bytes"
	"encoding/base64"
	"slices"
	"time"
	"unicode/utf8"
)

type EntryKind string

const (
	EntryCreate EntryKind = "create"
	EntryAdd    EntryKind = "add"
	EntryRemove EntryKind = "remove"
	EntryAdmin  EntryKind = "admin"
)

type EntryFields struct {
	Room    string
	Seq     int64
	Prev    string
	Parents []string
	Kind    EntryKind
	Target  string
	Label   string
	Name    string
	History bool

	From    map[string][]string
	Created time.Time

	TargetKey *PublicKey
}

func (f EntryFields) clone() EntryFields {
	f.Parents = slices.Clone(f.Parents)
	if f.From != nil {
		from := make(map[string][]string, len(f.From))
		for k, v := range f.From {
			from[k] = slices.Clone(v)
		}
		f.From = from
	}
	return f
}

type Entry struct {
	f      EntryFields
	v      int64
	author string
	key    *PublicKey
	id     string
	header []byte
	sig    []byte
}

func (e *Entry) Fields() EntryFields { return e.f.clone() }
func (e *Entry) ID() string          { return e.id }
func (e *Entry) Author() string      { return e.author }
func (e *Entry) Header() []byte      { return bytes.Clone(e.header) }
func (e *Entry) Sig() []byte         { return bytes.Clone(e.sig) }

func (e *Entry) Key() *PublicKey { return e.key }

func (e *Entry) Wire() []byte { return encodeWire(e.header, e.sig, nil) }

func (e *Entry) VerifySignature(keys Keys) error {
	var own *PublicKey
	if e.f.Kind == EntryCreate {
		own = e.key
	}
	return verifySig(entryDomain, e.author, own, keys, e.header, e.sig)
}

func NewEntry(key *PrivateKey, f EntryFields) (*Entry, error) {
	if key == nil {
		return nil, refuseWrite(CodeBadField, "key")
	}
	var carried *PublicKey
	switch f.Kind {
	case EntryCreate:
		carried = key.Public()
	case EntryAdd, EntryAdmin:
		if f.TargetKey == nil {
			return nil, refuseWrite(CodeBadField, "key")
		}
		if f.Target == "" {
			f.Target = f.TargetKey.NodeID()
		}
		if !KeyMatchesNode(f.TargetKey, f.Target) {
			return nil, refuseWrite(CodeBadField, "key hash")
		}
		carried = f.TargetKey
	}
	if f.Created.IsZero() {
		return nil, refuseWrite(CodeBadField, "created")
	}
	if !utf8.ValidString(f.Label) {
		return nil, refuseWrite(CodeBadField, "label")
	}
	if len(f.Parents) > maxParents {
		return nil, refuseWrite(CodeBadField, "parents")
	}
	if len(f.From) > maxFromAuthors {
		return nil, refuseWrite(CodeBadField, "from")
	}
	for _, heads := range f.From {
		if len(heads) > maxFromHeads {
			return nil, refuseWrite(CodeBadField, "from")
		}
	}
	var w jwriter
	w.int("v", WireVersion)
	w.str("room", f.Room)
	w.str("author", key.NodeID())
	w.int("seq", f.Seq)
	w.str("prev", f.Prev)
	w.strs("parents", sorted(f.Parents))
	w.str("kind", string(f.Kind))
	w.str("target", f.Target)
	w.str("label", f.Label)
	w.str("name", f.Name)
	w.bool("history", f.History)
	if len(f.From) > 0 {
		var fw jwriter
		for _, node := range sorted(mapKeys(f.From)) {
			fw.key(node)
			fw.b = appendStrings(fw.b, sorted(f.From[node]))
		}
		w.raw("from", fw.end())
	}
	w.str("created", formatTime(f.Created))
	if carried != nil {
		w.str("key", base64.StdEncoding.EncodeToString(carried.raw))
	}
	header := w.end()
	if len(header) > maxEntry {
		return nil, refuseWrite(CodeTooLarge, "header size")
	}
	sig, err := key.sign(entryDomain, header)
	if err != nil {
		return nil, err
	}
	return EntryFromParts(header, sig)
}

func ParseEntry(wire []byte) (*Entry, error) {
	h, s, _, _, err := wireParts(wire, false, maxEntry)
	if err != nil {
		return nil, err
	}
	e, err := entryFromParts(h, s, false)
	if err != nil {
		return nil, err
	}
	return e, nil
}

func EntryFromParts(header, sig []byte) (*Entry, error) {
	e, err := entryFromParts(bytes.Clone(header), bytes.Clone(sig), false)
	if err != nil {
		return nil, err
	}
	return e, nil
}

func StoredEntryFromParts(header, sig []byte) (*Entry, error) {
	e, err := entryFromParts(bytes.Clone(header), bytes.Clone(sig), true)
	if err != nil {
		return nil, err
	}
	return e, nil
}

func entryFromParts(h, s []byte, stored bool) (*Entry, *Refusal) {
	switch {
	case len(s) != sigSize:
		return nil, refuse("S3", "signature")
	case len(h) > maxEntry:
		return nil, refuse("S3", "header")
	}
	top, err := new(headerBuffer).headerObject(h)
	if err != nil {
		return nil, err
	}
	e, err := entryFields(top, stored)
	if err != nil {
		return nil, err
	}
	if e.v != WireVersion {
		return nil, refuse("V1", "")
	}
	e.id = EntryID(h)
	e.header, e.sig = h, s
	return e, nil
}

func entryFields(top jvalue, stored bool) (*Entry, *Refusal) {

	labelOK := func(s string) bool { return len(s) <= maxRoomLabel }
	nameOK := ValidLabel
	if stored {
		labelOK = func(string) bool { return true }
		nameOK = func(string) bool { return true }
	}
	e := &Entry{}
	f := &e.f
	has := map[string]bool{}
	for _, m := range top.obj {
		k, v := m.key, m.val
		ok := true
		switch k {
		case "v":
			e.v, ok = posInt(v)
		case "room":
			f.Room, ok = strOf(v, IsRoomID)
		case "author":
			e.author, ok = strOf(v, isNode)
		case "seq":
			f.Seq, ok = posInt(v)
		case "prev":
			f.Prev, ok = strOf(v, isID)
		case "parents":
			f.Parents, ok = idList(v, maxParents)
		case "kind":
			var s string
			s, ok = strOf(v, func(s string) bool {
				switch EntryKind(s) {
				case EntryCreate, EntryAdd, EntryRemove, EntryAdmin:
					return true
				}
				return false
			})
			f.Kind = EntryKind(s)
		case "target":
			f.Target, ok = strOf(v, isNode)
		case "label":
			f.Label, ok = strOf(v, labelOK)
		case "name":
			f.Name, ok = strOf(v, nameOK)
		case "history":
			f.History, ok = v.kind == jTrue, v.kind == jTrue
		case "from":
			f.From, ok = decodeFrom(v)
		case "created":
			var s string
			if s, ok = strOf(v, func(string) bool { return true }); ok {
				f.Created, ok = parseTime(s)
			}
		case "key":
			e.key, ok = decodeKey(v)
		default:

			if !v.noNull() {
				return nil, refuse("S6", k)
			}
			continue
		}
		if !ok || !v.present() {
			return nil, refuse("S6", k)
		}
		has[k] = true
	}

	for _, k := range []string{"v", "room", "author", "seq", "kind", "created"} {
		if !has[k] {
			return nil, refuse("S7", k)
		}
	}
	if (f.Seq > 1) != has["prev"] {
		return nil, refuse("S7", "prev")
	}
	var required, optional []string
	switch f.Kind {
	case EntryCreate:
		if f.Seq != 1 {
			return nil, refuse("S7", "seq")
		}
		required = []string{"label", "key"}
	case EntryAdd:
		required, optional = []string{"parents", "target", "name", "key"}, []string{"history", "from"}
	case EntryRemove:
		required = []string{"parents", "target"}
	case EntryAdmin:
		required, optional = []string{"parents", "target", "key"}, []string{"name", "history", "from"}
	}
	for _, k := range []string{"parents", "target", "label", "name", "history", "from", "key"} {
		in, opt := slices.Contains(required, k), slices.Contains(optional, k)
		if has[k] && !in && !opt || !has[k] && in {
			return nil, refuse("S7", k)
		}
	}
	if has["prev"] && !slices.Contains(f.Parents, f.Prev) {
		return nil, refuse("S7", "parents")
	}

	if e.key != nil {
		owner := f.Target
		if f.Kind == EntryCreate {
			owner = e.author
		}
		if !KeyMatchesNode(e.key, owner) {
			return nil, refuse("S7", "key hash")
		}
		f.TargetKey = nil
		if f.Kind != EntryCreate {
			f.TargetKey = e.key
		}
	}
	return e, nil
}

func idList(v jvalue, limit int) ([]string, bool) {
	if v.kind != jArray || len(v.arr) > limit {
		return nil, false
	}
	out := make([]string, 0, len(v.arr))
	for _, x := range v.arr {
		s, ok := strOf(x, isID)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, strictlySorted(out)
}

func decodeFrom(v jvalue) (map[string][]string, bool) {
	if v.kind != jObject || len(v.obj) > maxFromAuthors {
		return nil, false
	}
	out := make(map[string][]string, len(v.obj))
	for _, m := range v.obj {
		ids, ok := idList(m.val, maxFromHeads)
		if !isNode(m.key) || !ok {
			return nil, false
		}
		out[m.key] = ids
	}
	return out, true
}

func sorted(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

func mapKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func decodeKey(v jvalue) (*PublicKey, bool) {
	if v.kind != jString {
		return nil, false
	}
	n, ok := base64Len([]byte(v.str))
	if !ok || n != PublicKeySize {
		return nil, false
	}
	b, ok := decodeBase64([]byte(v.str))
	if !ok {
		return nil, false
	}
	p, err := ParsePublicKey(b)
	if err != nil {
		return nil, false
	}
	return p, true
}
