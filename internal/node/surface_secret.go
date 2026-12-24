package node

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

const (
	secretRefMinLen     = 8
	secretOffText       = `secrets are off on this machine: set "secrets": true in config.json and restart the daemon`
	secretInTextMessage = "the text holds the secret or an encoding of it, and the room would see it: send the secret on stdin and leave it out of --text"
	secretMachineHint   = "give a machine id of the room (a2p2 room list ROOM shows them)"
)

const (
	SecretDefaultTTL        = secretDefaultTTL
	SecretMaxTTL            = secretMaxTTL
	SecretEventPutAttempted = string(secretPutAttempted)
)

var errSecretHold = []error{errSecretEmpty, errSecretTooLarge, errSecretBudget, errSecretEntries, errSecretTombsFull, errSecretRecipients}

type SecretSendInput struct {
	Agent       string
	Room        string
	Text        string
	ToMachines  []string
	RoomMembers bool
	TTL         time.Duration
	Data        []byte
}

type SecretSent struct {
	Sent
	Secret   string
	Machines []string
	Expires  time.Time
}

type SecretEventView struct {
	Kind    string
	Machine string
	At      time.Time
}

type SecretView struct {
	Room      string
	RoomLabel string
	Msg       string
	ID        string
	Author    bool
	From      string
	Allowed   []string
	Expires   time.Time
	Events    []SecretEventView
}

type SecretRevoked struct {
	Msg              string
	Room             string
	Withdrawn        bool
	AlreadyWithdrawn bool
	Dropped          bool
}

func (s *Surface) secretsEnabled() error {
	if s.m.secrets == nil {
		return userErr("%s", secretOffText)
	}
	return nil
}

func (s *Surface) SendSecret(ctx context.Context, in SecretSendInput) (SecretSent, error) {
	label, err := s.label(in.Agent)
	if err != nil {
		return SecretSent{}, err
	}
	if err := s.secretsEnabled(); err != nil {
		return SecretSent{}, err
	}
	switch {
	case len(in.Data) == 0:
		return SecretSent{}, userErr("the secret is empty")
	case len(in.Data) > wire.SecretMaxBytes:
		return SecretSent{}, userErr("the secret is over %d bytes", wire.SecretMaxBytes)
	case in.TTL < 0 || in.TTL > secretMaxTTL:
		return SecretSent{}, userErr("the lifetime is at most %s", secretMaxTTL)
	case in.RoomMembers == (len(in.ToMachines) > 0):
		return SecretSent{}, userErr("name the machines it is for, or send it to every member of the room, not both and not neither")
	}
	ttl := in.TTL
	if ttl == 0 {
		ttl = secretDefaultTTL
	}
	room, err := s.ResolveRoom(ctx, in.Room)
	if err != nil {
		return SecretSent{}, err
	}
	allowed, err := s.secretRecipients(room, in)
	if err != nil {
		return SecretSent{}, err
	}
	text := in.Text
	if strings.TrimSpace(text) == "" {
		text = fmt.Sprintf("secret for %d machine(s), expires in %s", len(allowed), ttl)
	} else if textHoldsSecret(text, in.Data) {
		return SecretSent{}, userErr("%s", secretInTextMessage)
	}
	if err := checkSecretText(text, nil, false); err != nil {
		return SecretSent{}, err
	}
	var raw [core.SecretIDHexLen / 2]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return SecretSent{}, err
	}
	id := hex.EncodeToString(raw[:])
	d := Draft{Room: room, Agent: label, Text: text, Secret: id, Hold: &SecretHold{Data: in.Data, Allowed: allowed, TTL: ttl}}
	sent, err := s.m.Send(ctx, d)
	if err != nil {
		for _, e := range errSecretHold {
			if errors.Is(err, e) {
				return SecretSent{}, userErr("%s", err.Error())
			}
		}
		return SecretSent{}, err
	}
	sent.State = RequestSent
	sent.Label, _ = s.roomLabel(ctx, room)
	return SecretSent{Sent: sent, Secret: id, Machines: allowed, Expires: s.m.now().Add(ttl)}, nil
}

func (s *Surface) secretRecipients(room string, in SecretSendInput) ([]string, error) {
	st, err := s.r.State(room)
	if err != nil {
		return nil, err
	}
	var out []string
	if in.RoomMembers {
		for _, n := range st.Members {
			if n != s.m.ID {
				out = append(out, n)
			}
		}
	}
	for _, want := range in.ToMachines {
		var hits []string
		for _, n := range st.Members {
			if n == want || len(want) >= secretRefMinLen && strings.HasPrefix(n, want) {
				hits = append(hits, n)
			}
		}
		switch {
		case len(hits) != 1:
			return nil, userErr("%q is not one machine of the room: %s", want, secretMachineHint)
		case hits[0] == s.m.ID:
			return nil, userErr("this machine already has the secret: name another machine of the room")
		}
		out = append(out, hits[0])
	}
	slices.Sort(out)
	out = slices.Compact(out)
	switch {
	case len(out) == 0:
		return nil, userErr("the room has no other machine to send the secret to")
	case len(out) > secretMaxRecipients:
		return nil, userErr("a secret goes to at most %d machines", secretMaxRecipients)
	}
	return out, nil
}

func (s *Surface) ListSecrets(ctx context.Context) ([]SecretView, error) {
	if s.m.secrets == nil {
		return nil, nil
	}
	labels, _ := s.roomLabels(ctx)
	var out []SecretView
	for _, e := range s.m.secrets.List(s.m.now()) {
		v := SecretView{Room: e.Key.Room, RoomLabel: labels[e.Key.Room], Msg: e.Key.Msg, ID: e.Key.ID,
			Author: e.Role == secretAuthor, From: e.Author, Allowed: e.Allowed, Expires: e.Expires}
		for _, ev := range e.Events {
			v.Events = append(v.Events, SecretEventView{Kind: string(ev.Kind), Machine: ev.Machine, At: ev.At})
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Surface) findSecret(ctx context.Context, room, ref string) (SecretView, error) {
	if len(ref) < secretRefMinLen {
		return SecretView{}, userErr("give at least %d characters of the message id or the secret id (a2p2 secret list shows them)", secretRefMinLen)
	}
	if room != "" {
		var err error
		if room, err = s.ResolveRoom(ctx, room); err != nil {
			return SecretView{}, err
		}
	}
	all, err := s.ListSecrets(ctx)
	if err != nil {
		return SecretView{}, err
	}
	var hits []SecretView
	for _, v := range all {
		if (room == "" || v.Room == room) && (strings.HasPrefix(v.Msg, ref) || strings.HasPrefix(v.ID, ref)) {
			hits = append(hits, v)
		}
	}
	switch len(hits) {
	case 0:
		return SecretView{}, userErr("no secret held here matches %s: it may have expired, been withdrawn, or not arrived yet", ref)
	case 1:
		return hits[0], nil
	}
	return SecretView{}, userErr("%s matches more than one secret: use more of the id or --room", ref)
}

func (s *Surface) TakeSecret(ctx context.Context, agent, room, ref string) ([]byte, error) {
	if _, err := s.label(agent); err != nil {
		return nil, err
	}
	if err := s.secretsEnabled(); err != nil {
		return nil, err
	}
	v, err := s.findSecret(ctx, room, ref)
	if err != nil {
		return nil, err
	}
	data, ok := s.m.TakeSecret(ctx, v.Room, v.Msg, v.ID)
	if !ok {
		return nil, userErr("that secret is no longer valid here: it expired, was withdrawn, or its message is gone")
	}
	return data, nil
}
