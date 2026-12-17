package delivery

// a2p2:legacy-crypto: the model's ids and stand-in signatures are not protocol hashes

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

type Time int64

const (
	Hour Time = 1
	Day  Time = 24 * Hour

	Retention = 30 * Day
)

type MachineID string

type Addr struct {
	Machine MachineID
	Agent   string
}

func (a Addr) String() string { return string(a.Machine) + "/" + a.Agent }

type Kind uint8

const (
	Message Kind = iota + 1
	Handled
	Withdraw
	Replace
)

func (k Kind) String() string {
	switch k {
	case Message:
		return "message"
	case Handled:
		return "handled"
	case Withdraw:
		return "withdraw"
	case Replace:
		return "replace"
	}
	return "?"
}

type StreamID struct {
	Author MachineID
	Epoch  uint64
}

func (s StreamID) String() string { return fmt.Sprintf("%s.%d", s.Author, s.Epoch) }

func (s StreamID) less(o StreamID) bool {
	if s.Author != o.Author {
		return s.Author < o.Author
	}
	return s.Epoch < o.Epoch
}

type Pos struct {
	Stream StreamID
	Seq    int
}

type RecordID string

type Record struct {
	Author MachineID
	Epoch  uint64
	Seq    int

	Prev RecordID

	Links []Link

	Version int

	Kind       Kind
	Agent      string
	To         []Addr
	AskHandled bool
	Ref        RecordID
	Parent     RecordID
	Thread     RecordID
	Created    Time

	Manifest string

	BodyHash string
	ID       RecordID
	Sig      string
}

func (r *Record) Stream() StreamID { return StreamID{r.Author, r.Epoch} }

func (r *Record) Pos() Pos { return Pos{r.Stream(), r.Seq} }

type Link struct {
	ID RecordID
	At Pos
}

func (r *Record) preds() []Link {
	if r.Seq > 1 {
		return []Link{{r.Prev, Pos{r.Stream(), r.Seq - 1}}}
	}
	return r.Links
}

func hashBody(b string) string {
	h := sha512.Sum384([]byte(b))
	return hex.EncodeToString(h[:])
}

func (r *Record) computeID() RecordID {
	var to []string
	for _, a := range r.To {
		to = append(to, fmt.Sprintf("%q", a.String()))
	}
	var links []string
	for _, l := range r.Links {
		links = append(links, fmt.Sprintf("%q@%q.%d.%d", l.ID, l.At.Stream.Author, l.At.Stream.Epoch, l.At.Seq))
	}
	s := fmt.Sprintf("v1|%q|%d|%d|%q|[%s]|%d|%d|%q|[%s]|%v|%q|%q|%q|%d|%s",
		r.Author, r.Epoch, r.Seq, r.Prev, strings.Join(links, ","), r.Version,
		r.Kind, r.Agent, strings.Join(to, ","), r.AskHandled,
		r.Ref, r.Parent, r.Thread, r.Created, r.BodyHash)
	if r.Manifest != "" {
		s += "|files:" + r.Manifest
	}
	h := sha256.Sum256([]byte(s))
	return RecordID(hex.EncodeToString(h[:8]))
}

func sign(key string, id RecordID) string {
	h := sha256.Sum256([]byte("sig|" + key + "|" + string(id)))
	return hex.EncodeToString(h[:8])
}

var errBadRecord = errors.New("record does not verify")

func (r *Record) verify(keys map[MachineID]string, body string, hasBody bool) error {
	key, ok := keys[r.Author]
	if !ok {
		return errBadRecord
	}
	if r.Seq < 1 || r.Kind < Message || r.Kind > Replace {
		return errBadRecord
	}
	if (r.Seq > 1 && (r.Prev == "" || len(r.Links) > 0)) || (r.Seq == 1 && r.Prev != "") {
		return errBadRecord
	}
	for _, l := range r.Links {
		if l.At.Stream.Author != r.Author || l.At.Seq < 1 {
			return errBadRecord
		}
	}
	if r.computeID() != r.ID || sign(key, r.ID) != r.Sig {
		return errBadRecord
	}
	if hasBody && hashBody(body) != r.BodyHash {
		return errBadRecord
	}
	return nil
}
