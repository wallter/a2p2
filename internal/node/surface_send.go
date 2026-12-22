package node

import (
	"context"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type SendInput struct {
	Agent      string
	Room       string
	Text       string
	To         []string
	ReplyTo    string
	AskHandled bool
	Replaces   string
	Choices    []string

	AllowSecret bool

	Thread bool

	ReplyVersion string

	ClientRef string

	all bool // To was All
}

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
	if in.all {
		field(All)
	}
	return &store.ClientRef{Agent: label, Ref: in.ClientRef, Digest: hex.EncodeToString(h.Sum(nil))}
}

func keyed(sent Sent, err error) (Sent, error) {
	if errors.Is(err, store.ErrClientRefOther) {
		return Sent{}, userErr("client_ref is already used for a different message: use a new client_ref for a new message")
	}
	return sent, err
}

func (s *Surface) sendRoom(ctx context.Context, label, room, replaces, replyTo, clientRef string, to []string) (sendRoute, error) {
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
		if clientRef != "" {
			priorRoom, found, cerr := s.m.st.ClientRefRoom(ctx, label, clientRef)
			if cerr != nil {
				return sendRoute{}, cerr
			}
			if found {
				return sendRoute{room: priorRoom}, nil
			}
		}
		route, err := s.resolveRoomForAddressees(ctx, to)
		route.unscoped = true
		return route, err
	}
	if errors.Is(err, ErrNotHeld) {
		return sendRoute{}, codedErr(ErrorNotFound, "no message %s is held here: check the id (inbox and its thread view show ids)", ref)
	}
	return sendRoute{room: out}, err
}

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
	if err := checkSecretText(in.Text, in.Choices, in.AllowSecret); err != nil {
		return Sent{}, err
	}
	if err := s.resolveIDs(ctx, &in.ReplyTo, &in.Replaces); err != nil {
		return Sent{}, err
	}
	in.takeAll()
	route, err := s.sendRoom(ctx, label, in.Room, in.Replaces, in.ReplyTo, in.ClientRef, in.To)
	if err != nil {
		return Sent{}, err
	}
	room := route.room
	if in.Replaces != "" {
		if in.ReplyTo != "" || len(in.To) > 0 || in.AskHandled || len(in.Choices) > 0 {
			return Sent{}, userErr("replaces takes only new text: the addressees, parent and choices stay as they were")
		}
		text := in.Text
		if strings.TrimSpace(text) == "" {
			text = ""
		}
		sent, err := keyed(s.m.AmendKeyed(ctx, room, label, in.Replaces, text, sendKey(label, room, in, nil, false)))
		if err == nil {
			sent.Message = in.Replaces
		}
		return s.labelled(ctx, sent, err)
	}
	if strings.TrimSpace(in.Text) == "" {
		return Sent{}, userErr("text must not be empty")
	}
	d := Draft{Room: room, Agent: label, Text: in.Text, Choices: in.Choices, ReplyTo: in.ReplyTo, ReplyVersion: in.ReplyVersion,
		AskHandled: in.AskHandled}
	if err := s.addressTo(ctx, route, in.To, &d); err != nil {
		return Sent{}, err
	}
	d.Key = sendKey(label, room, in, d.To, d.Everyone)
	omitted, err := s.addressThread(ctx, label, in, &d)
	if err != nil {
		return Sent{}, err
	}
	sent, err := keyed(s.m.Send(ctx, d))
	if err == nil && !sent.Already {
		sent.ToOmitted = omitted
		s.noteRecipients(ctx, &sent)
	}
	return s.labelled(ctx, sent, err)
}

// addressTo fills d with the recipients the sender named.
func (s *Surface) addressTo(ctx context.Context, route sendRoute, to []string, d *Draft) (err error) {
	if len(to) == 1 && to[0] == Everyone {
		d.Everyone = true
	} else if len(to) > 0 {
		if s.beforeAddressees != nil {
			s.beforeAddressees()
		}
		d.To, err = s.addresseesWith(ctx, d.Room, to, route)
	}
	return err
}

// addressThread fills d with the thread's participants when a thread reply
// names nobody, and counts those the limit left out.
func (s *Surface) addressThread(ctx context.Context, label string, in SendInput, d *Draft) (omitted int, err error) {
	if len(in.To) == 0 && in.Thread && in.ReplyTo != "" {
		d.To, omitted, err = s.participants(ctx, d.Room, label, in.ReplyTo, in.all)
	}
	return omitted, err
}

// noteRecipients adds what a written message owes its sender about the
// recipients it went to.
func (s *Surface) noteRecipients(ctx context.Context, sent *Sent) {
	sent.NotRegistered = s.unregisteredHere(ctx, sent.To)
	sent.NotSeen = s.notSeenThere(ctx, sent.Room, sent.To)
	sent.Quiet = s.quietMachines(ctx, sent.Room, sent.To)
}

// Revised reports whether a held message has had its text replaced or taken
// back since it was written.
func (s *Surface) Revised(ctx context.Context, id string) (bool, error) {
	if err := s.resolveIDs(ctx, &id); err != nil {
		return false, err
	}
	room, err := s.roomOf(ctx, id)
	if err != nil {
		return false, err
	}
	var revised bool
	err = s.m.view(ctx, room, func(v *roomView) error {
		t, err := v.get(id)
		if err != nil || t == nil {
			return err
		}
		refs, err := v.refs(id)
		for _, r := range refs {
			k := r.f.Kind
			revised = revised || r.author == t.author && r.effect == store.EffectOK && (k == core.KindReplace || k == core.KindWithdraw)
		}
		return err
	})
	return revised, err
}

// IdleAfter is how long an agent of this machine goes without using a2p2
// before a send to it says so. Nothing is refused for it.
const IdleAfter = 3 * 24 * time.Hour

// IdleAgent is an addressee on this machine that has been idle for IdleAfter.
type IdleAgent struct {
	To         core.Addressee
	LastActive time.Time
	Days       int
}

// IdleHere reports the agents among to that live here and have not used a2p2
// for IdleAfter. One that is waiting for mail, or never registered, is not idle.
func (s *Surface) IdleHere(ctx context.Context, to []core.Addressee) []IdleAgent {
	var out []IdleAgent
	now := s.m.now()
	for _, a := range to {
		if a.Node != s.m.ID || IsPerson(a.Agent) || s.board.Listening(a.Agent) {
			continue
		}
		ag, found, err := s.m.st.AgentByID(ctx, s.agentID(a.Agent, a.Node))
		if err != nil || !found {
			continue
		}
		last := agentLatest(ag)
		if idle := now.Sub(last); !AgentActive(last, false, now) {
			out = append(out, IdleAgent{To: a, LastActive: last, Days: int(idle / (24 * time.Hour))})
		}
	}
	return out
}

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
	if len(nodes) == 0 {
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

func (s *Surface) labelled(ctx context.Context, sent Sent, err error) (Sent, error) {
	if err == nil {

		sent.Label, _ = s.roomLabel(ctx, sent.Room)
		if st, serr := s.r.State(sent.Room); serr == nil {
			sent.OnlyMachine = !slices.ContainsFunc(st.Members, func(n string) bool { return n != s.m.ID })
		}
	}
	return sent, err
}
