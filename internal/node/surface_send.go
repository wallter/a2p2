package node

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// SendInput is one message to write: a new one, a reply, or new text for one
// already sent.
type SendInput struct {
	Agent    string
	Room     string
	Text     string
	To       []string
	Names    bool // the names after @ in the text are addressees too
	ReplyTo  string
	Replaces string
	Choices  []string

	// Files are absolute paths, or sha384:HEX to keep a file of the version
	// replaced. A send with files may have to wait for the person.
	Files []string

	AllowSecret bool

	ReplyVersion string

	ClientRef string
}

// What became of a send.
const (
	RequestSent     = "sent"
	RequestWaiting  = "waiting" // a person must confirm its files
	RequestDeclined = "declined"
)

// Sent is what a send came to. ID and Message are empty unless State is
// RequestSent. Message is the message itself; ID differs from it only when
// text was replaced, and is then the record that replaced it.
type Sent struct {
	ID      string
	Room    string
	Created time.Time

	State   string
	Request string // of a send with files

	Message string

	// ReplyVersion is the version of the parent that a reply answers.
	ReplyVersion string

	To []core.Addressee

	Already bool

	Label string

	// NotTold are those of the thread that a reply does not go to. FromText are
	// the addressees that the text named, and Unknown the names nobody has.
	NotTold  []core.Addressee
	FromText []core.Addressee
	Unknown  []string
}

func (in *SendInput) check() error {
	withFiles := len(in.Files) > 0
	if err := CheckReplyOptions(in.ReplyTo, in.ReplyVersion, withFiles); err != nil {
		return err
	}
	if err := checkClientRef(in.ClientRef); err != nil {
		return err
	}
	blank := strings.TrimSpace(in.Text) == ""
	switch {
	case in.Replaces != "" && (in.ReplyTo != "" || len(in.Choices) > 0):
		return userErr(replacesTakes)
	case withFiles && in.ClientRef != "":
		return userErr("a send with files takes no client_ref")
	case withFiles && len(in.Choices) > 0:
		return userErr("a send with files carries no choices")
	case withFiles && blank:
		return userErr("text must not be empty: a send with files has text, and a withdraw has no files")
	case blank && in.Replaces == "":
		return userErr("text must not be empty")
	case len(in.Files) > core.MaxFiles:
		return codedErr(ErrorTooLarge, "at most %d files", core.MaxFiles)
	}
	for _, p := range in.Files {
		if !strings.HasPrefix(p, KeptPrefix) && !filepath.IsAbs(p) {
			return userErr("a file is an absolute path, or sha384:<hex> to keep one of the version replaced")
		}
	}
	return checkSecretText(in.Text, in.Choices, in.AllowSecret)
}

const replacesTakes = "replaces takes new text and files, and the same addressees or none; the parent and choices stay, " +
	"so leave them out. To change who it is for, send a new message"

// sameAddressees refuses a replacement that names others than the message has.
func (s *Surface) sameAddressees(ctx context.Context, label string, in SendInput) error {
	route, err := s.sendRoom(ctx, label, in.Room, in.Replaces, "", in.ClientRef, in.To)
	if err != nil {
		return err
	}
	var was []core.Addressee
	if err := s.m.view(ctx, route.room, func(v *roomView) (err error) {
		was, err = replacedAudience(v, in.Replaces)
		return err
	}); err != nil {
		return err
	}
	d := Draft{Room: route.room}
	if !in.toAll() {
		if err := s.addressTo(ctx, route, in.To, &d); err != nil {
			return err
		}
	}
	same := !in.toAll() && len(d.To) == len(was) && !slices.ContainsFunc(d.To, func(a core.Addressee) bool { return !slices.Contains(was, a) })
	if !same {
		return userErr(replacesTakes)
	}
	return nil
}

// Send writes one message. Every way to send goes through it.
func (s *Surface) Send(ctx context.Context, in SendInput) (Sent, error) {
	label, err := s.label(in.Agent)
	if err != nil {
		return Sent{}, err
	}
	if err := in.check(); err != nil {
		return Sent{}, err
	}
	if len(in.Files) > 0 && s.r.files == nil {
		return Sent{}, errNoFiles
	}
	if err := s.resolveIDs(ctx, &in.ReplyTo, &in.Replaces); err != nil {
		return Sent{}, err
	}
	if in.Replaces != "" && len(in.To) > 0 {
		if err := s.sameAddressees(ctx, label, in); err != nil {
			return Sent{}, err
		}
		in.To = nil
	}
	to := in.To
	if in.toAll() {
		to = nil
	}
	route, err := s.sendRoom(ctx, label, in.Room, in.Replaces, in.ReplyTo, in.ClientRef, to)
	if err != nil {
		return Sent{}, err
	}
	d := Draft{Room: route.room, Agent: label, Text: in.Text, Choices: in.Choices, ReplyTo: in.ReplyTo, ReplyVersion: in.ReplyVersion}
	var told Sent
	if in.Replaces == "" {
		if err := s.addressTo(ctx, route, to, &d); err != nil {
			return Sent{}, err
		}
		d.Key = sendKey(label, d.Room, in, d.To, d.Everyone)
		if in.ReplyTo != "" && len(to) == 0 {
			if d.To, told.NotTold, err = s.addressReply(ctx, d.Room, label, in.ReplyTo, in.toAll()); err != nil {
				return Sent{}, err
			}
		}
		if in.Names {
			if err := s.addText(ctx, &d, &told); err != nil {
				return Sent{}, err
			}
		}
	}
	sent, err := s.write(ctx, d, in)
	if err != nil {
		return Sent{}, err
	}
	if !sent.Already {
		sent.NotTold, sent.FromText, sent.Unknown = told.NotTold, told.FromText, told.Unknown
	}
	if !sent.Already && sent.State == RequestSent && in.Replaces == "" {
		s.board.seen(label, []SeenResult{{Key: in.ReplyTo, Version: sent.ReplyVersion, Confirmed: in.ReplyTo != ""}})
	}
	if sent.State == RequestSent && in.ReplyTo != "" && sent.ReplyVersion != "" {
		s.answered(ctx, in.Agent, in.ReplyTo, sent.ReplyVersion)
	}
	sent.Label, _ = s.roomLabel(ctx, sent.Room)
	return sent, nil
}

// write writes the draft, or in its place the new text and files of the
// message that in replaces.
func (s *Surface) write(ctx context.Context, d Draft, in SendInput) (Sent, error) {
	if len(in.Files) > 0 {
		return s.writeFiles(ctx, d, in)
	}
	var sent Sent
	var err error
	if in.Replaces != "" {
		text := in.Text
		if strings.TrimSpace(text) == "" {
			text = ""
		}
		sent, err = s.m.AmendKeyed(ctx, d.Room, d.Agent, in.Replaces, text, sendKey(d.Agent, d.Room, in, nil, false))
		sent.Message = in.Replaces
	} else {
		sent, err = s.m.Send(ctx, d)
		sent.Message = sent.ID
	}
	sent.State = RequestSent
	return keyed(sent, err)
}

func (s *Surface) writeFiles(ctx context.Context, d Draft, in SendInput) (Sent, error) {
	r, err := s.r.files.RequestSend(ctx, FileSend{Draft: d, Replaces: in.Replaces, Files: in.Files})
	if err != nil {
		return Sent{}, cannotAttachErr(err, in.Files)
	}
	sent := Sent{ID: r.Record, Message: r.Message, Room: r.Room, State: r.State, Request: r.Request, To: r.To}
	if in.Replaces == "" {
		sent.ReplyVersion = r.Draft.Base
	}
	return sent, nil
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

func CheckReplyOptions(parent, version string, withFiles bool) error {
	switch {
	case version != "" && parent == "":
		return userErr("reply_version requires reply_to")
	case version != "" && withFiles:
		return userErr("a send with files cannot check reply_version")
	}
	return nil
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
