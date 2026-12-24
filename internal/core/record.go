package core

import (
	"bytes"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	KindHandled  Kind = "handled"
	KindWithdraw Kind = "withdraw"
	KindReplace  Kind = "replace"
)

type Link struct {
	Epoch string
	Seq   int64
	ID    string
}

type Addressee struct {
	Node  string
	Agent string
}

type RecordFields struct {
	Room       string
	Epoch      string
	Seq        int64
	Prev       string
	Links      []Link
	Version    int64
	Kind       Kind
	Agent      string
	To         []Addressee
	AskHandled bool
	Ref        string
	Parent     string
	Thread     string
	Created    time.Time

	Files string

	Secret string

	Text    string
	Choices []string
}

func (f RecordFields) clone() RecordFields {
	f.Links, f.To, f.Choices = slices.Clone(f.Links), slices.Clone(f.To), slices.Clone(f.Choices)
	return f
}

type Record struct {
	f        RecordFields
	v        int64
	author   string
	bodyHash string
	size     int64
	id       string
	header   []byte
	sig      []byte
	body     []byte
}

func (r *Record) Fields() RecordFields { return r.f.clone() }
func (r *Record) ID() string           { return r.id }
func (r *Record) Author() string       { return r.author }
func (r *Record) BodyHash() string     { return r.bodyHash }
func (r *Record) Size() int64          { return r.size }
func (r *Record) Header() []byte       { return bytes.Clone(r.header) }
func (r *Record) Sig() []byte          { return bytes.Clone(r.sig) }

func (r *Record) Body() []byte { return bytes.Clone(r.body) }

func (r *Record) WithoutBody() *Record {
	c := *r
	c.body, c.f.Text, c.f.Choices = nil, "", nil
	return &c
}

func (r *Record) Wire() []byte { return encodeWire(r.header, r.sig, r.body) }

func (r *Record) VerifySignature(keys Keys) error {
	return verifySig(recordDomain, r.author, nil, keys, r.header, r.sig)
}

func NewRecord(key *PrivateKey, f RecordFields) (*Record, error) {
	if key == nil {
		return nil, refuseWrite(CodeBadField, "key")
	}
	if f.Created.IsZero() {
		return nil, refuseWrite(CodeBadField, "created")
	}
	if !utf8.ValidString(f.Text) {
		return nil, refuseWrite(CodeBadField, "text")
	}
	for _, c := range f.Choices {
		if !utf8.ValidString(c) {
			return nil, refuseWrite(CodeBadField, "choices")
		}
	}
	switch {
	case f.Seq == 1 && len(f.Links) > maxLinks:
		return nil, refuseWrite(CodeTooManyHeads, "links")
	case len(f.To) > maxTo:
		return nil, refuseWrite(CodeBadField, "to")
	case f.Files != "" && (f.Kind != KindMessage && f.Kind != KindReplace || !isHash(f.Files)):
		return nil, refuseWrite(CodeBadField, "files")
	case f.Secret != "" && (f.Kind != KindMessage || !isSecretID(f.Secret)):
		return nil, refuseWrite(CodeBadField, "secret")
	}
	var body []byte
	if f.Kind == KindMessage || f.Kind == KindReplace {
		body = encodeBody(f.Text, f.Choices)
	}

	to := slices.Clone(f.To)
	slices.SortFunc(to, func(a, b Addressee) int {
		if c := strings.Compare(a.Node, b.Node); c != 0 {
			return c
		}
		return strings.Compare(a.Agent, b.Agent)
	})
	links := slices.Clone(f.Links)
	slices.SortFunc(links, func(a, b Link) int { return strings.Compare(a.ID, b.ID) })

	var w jwriter
	w.int("v", WireVersion)
	w.str("room", f.Room)
	w.str("author", key.NodeID())
	w.str("epoch", f.Epoch)
	w.int("seq", f.Seq)
	w.str("prev", f.Prev)
	if len(links) > 0 {
		b := []byte{'['}
		for i, l := range links {
			if i > 0 {
				b = append(b, ',')
			}
			var lw jwriter
			lw.str("epoch", l.Epoch)
			lw.int("seq", l.Seq)
			lw.str("id", l.ID)
			b = append(b, lw.end()...)
		}
		w.raw("links", append(b, ']'))
	}
	w.int("version", f.Version)
	w.str("kind", string(f.Kind))
	w.str("agent", f.Agent)
	if len(to) > 0 {
		b := []byte{'['}
		for i, a := range to {
			if i > 0 {
				b = append(b, ',')
			}
			var aw jwriter
			aw.str("node", a.Node)
			aw.str("agent", a.Agent)
			b = append(b, aw.end()...)
		}
		w.raw("to", append(b, ']'))
	}
	w.bool("ask_handled", f.AskHandled)
	w.str("ref", f.Ref)
	w.str("parent", f.Parent)
	w.str("thread", f.Thread)
	w.str("created", formatTime(f.Created))
	w.str("body", HashHex(body))
	w.int("size", int64(len(body)))
	w.str("files", f.Files)
	w.str("secret", f.Secret)
	header := w.end()
	switch {
	case f.Seq == 1 && len(header) > maxFirstHeader:
		return nil, refuseWrite(CodeTooManyHeads, "header size")
	case f.Seq != 1 && len(header) > maxHeader:
		return nil, refuseWrite(CodeTooLarge, "header size")
	}
	sig, err := key.sign(recordDomain, header)
	if err != nil {
		return nil, err
	}
	return RecordFromParts(header, sig, body)
}

func (r *Record) checkBody(b []byte, hasB bool) *Refusal {
	switch r.f.Kind {
	case KindHandled, KindWithdraw:
		if len(b) != 0 || r.bodyHash != emptyHash {
			return refuse("S8", "not empty")
		}
		return nil
	}
	if len(b) == 0 {
		if hasB {
			return refuse("S9", "empty")
		}
		return nil
	}
	if int64(len(b)) != r.size {
		return refuse("S9", "size")
	}
	if HashHex(b) != r.bodyHash {
		return refuse("S9", "hash")
	}
	text, choices, ok := decodeBody(r.f.Kind, b)
	if !ok {
		return refuse("S9", "content")
	}
	r.f.Text, r.f.Choices = text, choices
	return nil
}

func decodeBody(k Kind, b []byte) (string, []string, bool) {
	v, err := parseStrict(b)
	if err != nil || v.kind != jObject || !v.present() {
		return "", nil, false
	}
	var text string
	var choices []string
	for _, m := range v.obj {
		switch {
		case m.key == "text" && m.val.kind == jString:
			text = m.val.str
		case m.key == "choices" && k == KindMessage && m.val.kind == jArray:
			if len(m.val.arr) > maxChoices {
				return "", nil, false
			}
			for _, c := range m.val.arr {
				if c.kind != jString || len(c.str) > maxChoiceBytes || slices.Contains(choices, c.str) {
					return "", nil, false
				}
				choices = append(choices, c.str)
			}
		default:
			return "", nil, false
		}
	}
	blank := strings.TrimFunc(text, func(r rune) bool { return unicode.Is(unicode.White_Space, r) }) == ""
	return text, choices, !blank
}
