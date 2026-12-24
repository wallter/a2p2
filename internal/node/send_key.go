package node

import (
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const MaxClientRef = 128

func checkClientRef(ref string) error {
	if len(ref) > MaxClientRef {
		return userErr("client_ref is at most %d bytes", MaxClientRef)
	}
	for i := 0; i < len(ref); i++ {
		if ref[i] < 0x20 || ref[i] > 0x7e {
			return userErr("client_ref is printable ASCII only")
		}
	}
	return nil
}

func sendKey(label, room string, in SendInput, to []core.Addressee, everyone bool) *store.ClientRef {
	if in.ClientRef == "" {
		return nil
	}
	to = slices.Clone(to)
	slices.SortFunc(to, func(a, b core.Addressee) int {
		if c := strings.Compare(a.Node, b.Node); c != 0 {
			return c
		}
		return strings.Compare(a.Agent, b.Agent)
	})
	to = slices.Compact(to)
	h := sha512.New384()
	field := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	flag := func(b bool) {
		if b {
			field("1")
		} else {
			field("0")
		}
	}
	withdraw := in.Replaces != "" && strings.TrimSpace(in.Text) == ""
	text := in.Text
	if withdraw {
		text = ""
	}
	field("a2p2 send key v2")
	field(label)
	field(room)
	field(text)
	field(in.ReplyTo)
	field(in.ReplyVersion)
	field(in.Replaces)
	flag(withdraw)
	flag(false) // asked for handled reports, before v0.20.0
	flag(false) // a reply by the reply command, before v0.20.0
	flag(everyone)
	field(strconv.Itoa(len(to)))
	for _, a := range to {
		field(a.Node)
		field(a.Agent)
	}
	field(strconv.Itoa(len(in.Choices)))
	for _, c := range in.Choices {
		field(c)
	}
	if in.toAll() {
		field(All)
	}
	if in.Names && len(textNames(text)) > 0 {
		field("names in the text")
	}
	return &store.ClientRef{Agent: label, Ref: in.ClientRef, Digest: hex.EncodeToString(h.Sum(nil))}
}

func keyed(sent Sent, err error) (Sent, error) {
	if errors.Is(err, store.ErrClientRefOther) {
		return Sent{}, userErr("client_ref is already used for a different message: use a new client_ref for a new message")
	}
	return sent, err
}
