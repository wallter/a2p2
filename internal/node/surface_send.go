package node

// Sending a message: what a send carries, its keys, and the request a send with files makes.

import (
	"context"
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

// ---- writing ----

// SendInput is the send call (PROTOCOL section 7).
type SendInput struct {
	Agent      string
	Room       string
	Text       string
	To         []string // agent ids, or ["everyone"]
	ReplyTo    string
	AskHandled bool
	Replaces   string // with empty text: withdraw
	Choices    []string
	// Thread, with ReplyTo and no To: address the parent's author and
	// every agent that has posted in the thread as this machine holds it
	// (the reply tool). Without it a reply goes to the parent's author.
	Thread bool

	// ReplyVersion: the version of ReplyTo's text the caller showed
	// (Draft.ReplyVersion); empty names none.
	ReplyVersion string
	// ClientRef is the program's key for this send (D90), 1 to 128
	// printable ASCII bytes; empty is none. The same agent repeating it
	// with the same request gets the first send back, Already, and nothing
	// is written; with another request it is refused.
	ClientRef string
}

// MaxClientRef is the longest ClientRef.
const MaxClientRef = 128

// checkClientRef refuses a key that is not 1 to MaxClientRef printable
// ASCII bytes.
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

// sendKey is in's key with the digest of the request as resolved: room,
// ids in full and addressees sorted without repeats, as the record has
// them, so the same request written another way has the same digest. Each
// field is hashed with its length first, so no two requests hash the same
// input. Nil when in has no key.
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
		text = "" // any blank text withdraws
	}
	field("a2p2 send key v2")
	field(label)
	field(room)
	field(text)
	field(in.ReplyTo)
	field(in.ReplyVersion)
	field(in.Replaces)
	flag(withdraw)
	flag(in.AskHandled)
	flag(in.Thread)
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
	return &store.ClientRef{Agent: label, Ref: in.ClientRef, Digest: hex.EncodeToString(h.Sum(nil))}
}

// keyed maps a key used before for another request to its refusal.
func keyed(sent Sent, err error) (Sent, error) {
	if errors.Is(err, store.ErrClientRefOther) {
		return Sent{}, userErr("client_ref is already used for a different message: use a new client_ref for a new message")
	}
	return sent, err
}

// sendRoom resolves the destination room of a send or send-with-files:
// explicit room, the room holding replaces or replyTo, or the local room.
func (s *Surface) sendRoom(ctx context.Context, room, replaces, replyTo string) (string, error) {
	var out, ref string
	var err error
	switch {
	case room != "":
		out, err = s.ResolveRoom(ctx, room)
	case replaces != "":
		ref = replaces
		out, err = s.roomOf(ctx, ref)
	case replyTo != "":
		ref = replyTo
		out, err = s.roomOf(ctx, ref)
	default:
		return s.local, nil
	}
	if errors.Is(err, ErrNotHeld) {
		return "", codedErr(ErrorNotFound, "no message %s is held here: check the id (inbox and its thread view show ids)", ref)
	}
	return out, err
}

// CheckReplyOptions keeps incomplete replies from becoming new posts.
// A staged file request cannot preserve the version of the parent shown.
func CheckReplyOptions(parent, version string, thread, withFiles bool) error {
	switch {
	case thread && parent == "":
		return userErr("thread requires reply_to")
	case version != "" && parent == "":
		return userErr("reply_version requires reply_to")
	case version != "" && withFiles:
		return userErr("a send with files cannot check reply_version")
	}
	return nil
}

// Send posts, replies, replaces or withdraws. With reply_to or replaces and
// no room, the room is the one holding that message.
func (s *Surface) Send(ctx context.Context, in SendInput) (Sent, error) {
	label, err := s.label(in.Agent)
	if err != nil {
		return Sent{}, err
	}
	if err := CheckReplyOptions(in.ReplyTo, in.ReplyVersion, in.Thread, false); err != nil {
		return Sent{}, err
	}
	if err := checkClientRef(in.ClientRef); err != nil {
		return Sent{}, err
	}
	if err := s.resolveIDs(ctx, &in.ReplyTo, &in.Replaces); err != nil {
		return Sent{}, err
	}
	room, err := s.sendRoom(ctx, in.Room, in.Replaces, in.ReplyTo)
	if err != nil {
		return Sent{}, err
	}
	if in.Replaces != "" {
		if in.ReplyTo != "" || len(in.To) > 0 || in.AskHandled || len(in.Choices) > 0 {
			return Sent{}, userErr("replaces takes only new text: the addressees, parent and choices stay as they were")
		}
		text := in.Text
		if strings.TrimSpace(text) == "" {
			text = "" // withdraw
		}
		sent, err := keyed(s.m.AmendKeyed(ctx, room, label, in.Replaces, text, sendKey(label, room, in, nil, false)))
		if err == nil {
			sent.Message = in.Replaces // the id the message keeps, which readers see; a retry's too
		}
		return s.labelled(ctx, sent, err)
	}
	if strings.TrimSpace(in.Text) == "" {
		return Sent{}, userErr("text must not be empty")
	}
	d := Draft{Room: room, Agent: label, Text: in.Text, Choices: in.Choices, ReplyTo: in.ReplyTo, ReplyVersion: in.ReplyVersion,
		AskHandled: in.AskHandled}
	omitted := 0
	if len(in.To) == 1 && in.To[0] == Everyone {
		d.Everyone = true
	} else if len(in.To) > 0 {
		if d.To, err = s.addressees(ctx, room, in.To); err != nil {
			return Sent{}, err
		}
	}
	// The key's digest names the addressees asked for, not the thread's
	// posters found now: a retry after someone else posted is the same
	// request.
	d.Key = sendKey(label, room, in, d.To, d.Everyone)
	if len(in.To) == 0 && in.Thread && in.ReplyTo != "" {
		if d.To, omitted, err = s.participants(ctx, room, label, in.ReplyTo); err != nil {
			return Sent{}, err
		}
	}
	sent, err := keyed(s.m.Send(ctx, d))
	if err == nil && !sent.Already {
		sent.ToOmitted = omitted
		sent.NotRegistered = s.unregisteredHere(ctx, sent.To)
		sent.Quiet = s.quietMachines(ctx, sent.Room, sent.To)
	}
	return s.labelled(ctx, sent, err)
}

// unregisteredHere returns the addressees in to that are agents of this
// machine never registered here. It never fails a committed send: on an
// error it says nothing.
func (s *Surface) unregisteredHere(ctx context.Context, to []core.Addressee) []core.Addressee {
	var out []core.Addressee
	_ = s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, a := range to {
			if a.Node != s.m.ID {
				continue
			}
			ok, err := rd.Registered(a.Agent)
			if err != nil {
				out = nil
				return err
			}
			if !ok {
				out = append(out, a)
			}
		}
		return nil
	})
	return out
}

// quietMachines returns the machines of the addressees in to, other than
// this one and members of room now, not heard from for QuietAfter, each
// once in the order of to (D96). A machine no longer a member is left
// out: the message does not wait for it. Like unregisteredHere it never
// fails a committed send.
func (s *Surface) quietMachines(ctx context.Context, room string, to []core.Addressee) []QuietMachine {
	var nodes []string
	for _, a := range to {
		if a.Node != s.m.ID && !slices.Contains(nodes, a.Node) {
			nodes = append(nodes, a.Node)
		}
	}
	st, err := s.r.State(room)
	if err != nil {
		return nil
	}
	nodes = slices.DeleteFunc(nodes, func(n string) bool { return !slices.Contains(st.Members, n) })
	if len(nodes) == 0 { // LastHeard with no names would read every peer
		return nil
	}
	var out []QuietMachine
	now := s.m.now()
	_ = s.m.st.View(ctx, func(rd *store.Reader) error {
		heard, err := rd.LastHeard(nodes...)
		if err != nil {
			return err
		}
		for _, n := range nodes {
			if at := heard[n]; now.Sub(at) > QuietAfter {
				out = append(out, QuietMachine{Node: n, LastHeard: at})
			}
		}
		return nil
	})
	return out
}

// labelled fills in the room label of a write's result.
func (s *Surface) labelled(ctx context.Context, sent Sent, err error) (Sent, error) {
	if err == nil {
		// A committed write is returned whole: a label that cannot be read
		// (the daemon stopping) must not hide its id and invite a repeat.
		sent.Label, _ = s.roomLabel(ctx, sent.Room)
		if st, serr := s.r.State(sent.Room); serr == nil {
			sent.OnlyMachine = !slices.ContainsFunc(st.Members, func(n string) bool { return n != s.m.ID })
		}
	}
	return sent, err
}
