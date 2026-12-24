package core

import (
	"bytes"
	"encoding/base64"
	"maps"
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
		for _, node := range slices.Sorted(maps.Keys(f.From)) {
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
