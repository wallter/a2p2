package node

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type Draft struct {
	Room  string
	Agent string
	Text  string

	Choices []string

	To       []core.Addressee
	Everyone bool

	ReplyTo string

	ReplyVersion string

	AskHandled bool

	Key *store.ClientRef

	Secret string

	Hold *SecretHold
}

type SecretHold struct {
	Data    []byte
	Allowed []string
	TTL     time.Duration
}

type Sent struct {
	ID      string
	Room    string
	Created time.Time

	Message string

	ReplyVersion string

	To []core.Addressee

	Already bool

	Label string

	OnlyMachine bool

	ToOmitted int

	NotRegistered []core.Addressee

	NotSeen []core.Addressee

	Quiet []QuietMachine
}

const QuietAfter = time.Hour

type QuietMachine struct {
	Node      string
	LastHeard time.Time
}

func (m *Machine) Send(ctx context.Context, d Draft) (Sent, error) {
	if d.Secret != "" && !m.secretsOn {
		return Sent{}, userErr("secrets are off on this machine")
	}
	if d.Everyone && len(d.To) > 0 {
		return Sent{}, userErr("a post to everyone names no addressees")
	}
	var to []core.Addressee
	var replied string
	if d.Hold != nil {
		return m.sendHeld(ctx, d, &to, &replied)
	}
	s, err := m.writeKeyed(ctx, d.Room, d.Agent, d.Key, sendDecide(d, &to, &replied))
	s.To, s.ReplyVersion = to, replied
	return s, err
}

func (m *Machine) sendHeld(ctx context.Context, d Draft, to *[]core.Addressee, replied *string) (Sent, error) {
	if d.Secret == "" || m.secrets == nil || d.Key != nil || d.Everyone {
		return Sent{}, userErr("a secret needs its id, secrets on and no client reference")
	}
	var held string
	release := func() {
		if held != "" {
			m.secrets.Invalidate(d.Room, held, m.now())
			held = ""
		}
	}
	s, err := m.writeWith(ctx, d.Room, d.Agent, sendDecide(d, to, replied), func(ctx context.Context, now time.Time,
		build func(*store.Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {
		r, err := m.st.Write(ctx, now, func(rd *store.Reader) (*core.VerifiedRecord, error) {
			release()
			rec, err := build(rd)
			if err != nil {
				return nil, err
			}
			k := secretKey{Room: d.Room, Msg: rec.ID(), ID: d.Secret}
			if err := m.secrets.Hold(k, m.ID, d.Hold.Allowed, d.Hold.Data, d.Hold.TTL, now); err != nil {
				return nil, err
			}
			held = rec.ID()
			if err := m.hookAt("secret:held"); err != nil {
				return nil, err
			}
			return rec, nil
		})
		if err != nil {
			release()
		}
		return r, err
	})
	s.To, s.ReplyVersion = *to, *replied
	if err == nil {
		m.wakeSecrets(d.Room)
	}
	return s, err
}

func sendDecide(d Draft, to *[]core.Addressee, replied *string) func(v *roomView, f *core.RecordFields) error {
	return func(v *roomView, f *core.RecordFields) error {
		f.Kind, f.Text, f.Choices, f.AskHandled = core.KindMessage, d.Text, d.Choices, d.AskHandled
		f.To = slices.Clone(d.To)
		f.Secret = d.Secret
		if d.ReplyTo != "" {
			p, err := v.get(d.ReplyTo)
			if err != nil {
				return err
			}
			if p == nil || p.f.Kind != core.KindMessage {
				return ErrNotHeld
			}
			if err := replyShown(v, d, p); err != nil {
				return err
			}
			if *replied, _, err = currentVersion(v, d.Agent, p); err != nil {
				return err
			}
			f.Parent, f.Thread = p.id, p.f.Thread
			if f.Thread == "" {
				f.Thread = p.id
			}
			if len(d.To) == 0 && !d.Everyone {
				f.To = []core.Addressee{{Node: p.author, Agent: p.f.Agent}}
			}
		}
		slices.SortFunc(f.To, func(a, b core.Addressee) int {
			if c := strings.Compare(a.Node, b.Node); c != 0 {
				return c
			}
			return strings.Compare(a.Agent, b.Agent)
		})
		f.To = slices.Compact(f.To)
		if f.AskHandled && len(f.To) > 0 {
			return userErr("omit ask_handled for an addressed message. Recipients can already report completion with ack")
		}
		*to = slices.Clone(f.To)
		return nil
	}
}

func replyShown(v *roomView, d Draft, p *rec) error {
	if d.ReplyVersion != "" {
		_, err := checkedVersion(v, d.Agent, p, d.ReplyVersion, ErrReplyTextChanged, ErrReplyTextPending)
		return err
	}
	if !store.CanHandle(p.f, p.author, v.self, d.Agent) {
		return nil
	}
	saw, err := sawText(v, d.Agent, p)
	if err != nil || !saw {
		return err
	}
	_, err = shownCurrent(v, d.Agent, p, "", ErrReplyTextChanged, ErrReplyTextPending)
	return err
}

func (m *Machine) Replace(ctx context.Context, room, agent, ref, text string) (Sent, error) {
	return m.amend(ctx, room, agent, ref, core.KindReplace, text)
}

func (m *Machine) Withdraw(ctx context.Context, room, agent, ref string) (Sent, error) {
	return m.amend(ctx, room, agent, ref, core.KindWithdraw, "")
}

func (m *Machine) amend(ctx context.Context, room, agent, ref string, k core.Kind, text string) (Sent, error) {
	return m.write(ctx, room, agent, amendDecide(m.ID, ref, k, text))
}

func (m *Machine) AmendKeyed(ctx context.Context, room, agent, ref, text string, key *store.ClientRef) (Sent, error) {
	k := core.KindReplace
	if text == "" {
		k = core.KindWithdraw
	}
	return m.writeKeyed(ctx, room, agent, key, amendDecide(m.ID, ref, k, text))
}

var errPrior = errors.New("the send key names an earlier send")

func (m *Machine) writeKeyed(ctx context.Context, room, agent string, key *store.ClientRef, decide func(*roomView, *core.RecordFields) error) (Sent, error) {
	if key == nil {
		return m.write(ctx, room, agent, decide)
	}
	var prior *store.Prior
	sent, err := m.writeWith(ctx, room, agent, decide, func(ctx context.Context, now time.Time,
		build func(*store.Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {
		if m.setAside != nil {

			if err := m.setAside(room); err != nil {
				return nil, err
			}
		}
		r, p, err := m.st.WriteRef(ctx, now, *key, build)
		if p != nil {
			prior = p
			return nil, errPrior
		}
		return r, err
	})
	if errors.Is(err, errPrior) {
		return Sent{ID: prior.ID, Room: prior.Room, Created: prior.Created, Already: true}, nil
	}
	return sent, err
}

func amendDecide(self, ref string, k core.Kind, text string) func(v *roomView, f *core.RecordFields) error {
	return func(v *roomView, f *core.RecordFields) error {
		f.Kind, f.Ref, f.Text = k, ref, text
		t, err := v.get(ref)
		if err != nil {
			return err
		}
		if t == nil {
			return ErrNotHeld
		}
		if t.author != self || t.f.Kind != core.KindMessage {
			return ErrNotAllowed
		}
		if k == core.KindReplace {
			rs, err := v.refs(ref)
			if err != nil {
				return err
			}
			for _, r := range rs {
				if r.f.Kind == core.KindReplace && r.author == self && r.f.Version > f.Version {
					f.Version = r.f.Version
				}
			}
			f.Version++
		}
		return nil
	}
}
