package node

// Sending: Draft and Sent, Send, Replace, Withdraw, and the keyed
// write behind them (DESIGN sections 2 and 6).

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Draft is what an agent sends.
type Draft struct {
	Room  string
	Agent string
	Text  string
	// Choices are offered answers (a question for a person).
	Choices []string
	// To names the addressees. Empty means everyone, except for a reply,
	// which goes to its parent's author unless Everyone is set (D10).
	To       []core.Addressee
	Everyone bool
	// ReplyTo is the message answered: it sets parent and thread.
	ReplyTo string
	// ReplyVersion, if set, is the version of ReplyTo's text the writer
	// was shown (an entry's Version): the reply is refused when a newer
	// replacement is held, so an answer is not given to text unseen. The
	// page sets it. Without it, a reply to a message the agent may report
	// handled is held to the same rule as Handled once a read showed the
	// agent some text of it: the reply tool and the CLI pass no version.
	ReplyVersion string
	// AskHandled asks readers of a room-wide post to report handling.
	AskHandled bool
	// Key, if set, is the program's key for this send (D90): a repeat
	// returns the first send, Already, and writes nothing.
	Key *store.ClientRef
}

// Sent is what a write returns.
type Sent struct {
	ID      string
	Room    string
	Created time.Time
	// Message is the message's id, the one readers see and later commands
	// name (Surface fills it): for a replace or withdraw the id the message
	// keeps, which ID's record replaces; for a new message, ID.
	Message string
	// ReplyVersion: for a reply, the version of the parent's text it
	// answers, read in the reply's transaction ("" when none is live).
	ReplyVersion string
	// To is a message's addressees as written; empty is everyone.
	To []core.Addressee
	// Already: a handled report that was held before this call.
	Already bool
	// Label is the room's label (filled in by Surface).
	Label string
	// OnlyMachine: this machine is the room's only member now, so no other
	// machine will fetch what was written (filled in by Surface).
	OnlyMachine bool
	// ToOmitted is how many thread participants a reply to the thread
	// left out at the addressee limit (Surface, SendInput.Thread).
	ToOmitted int
	// NotRegistered: the addressees on this machine that have never
	// registered here (Surface.Send). Each reads the message when it first
	// registers (D73). Nothing is said of other machines' agents:
	// this machine cannot know them.
	NotRegistered []core.Addressee
	// Quiet: the addressees' machines not heard from for QuietAfter
	// (Surface.Send, D96). The message is committed and waits for them.
	Quiet []QuietMachine
}

// QuietAfter is how long a machine may go unheard before a send to one of
// its agents says so (D96). A member that is up is heard from at least
// every SchedWait by one that keeps a pull waiting on it, and through the
// rotating anchor once a minute for each member of the room, so an hour
// means asleep, offline or unreachable in a room of up to some 60 machines.
const QuietAfter = time.Hour

// QuietMachine is a machine not heard from for QuietAfter; LastHeard is
// zero if it never was.
type QuietMachine struct {
	Node      string
	LastHeard time.Time
}

// Send writes a message. Once it returns, the message is committed (D1).
func (m *Machine) Send(ctx context.Context, d Draft) (Sent, error) {
	if d.Everyone && len(d.To) > 0 {
		return Sent{}, userErr("a post to everyone names no addressees")
	}
	var to []core.Addressee
	var replied string
	s, err := m.writeKeyed(ctx, d.Room, d.Agent, d.Key, sendDecide(d, &to, &replied))
	s.To, s.ReplyVersion = to, replied
	return s, err
}

// sendDecide fills in a message from d; to receives its addressees and
// replied, for a reply, the version of the parent's text it answers.
func sendDecide(d Draft, to *[]core.Addressee, replied *string) func(v *roomView, f *core.RecordFields) error {
	return func(v *roomView, f *core.RecordFields) error {
		f.Kind, f.Text, f.Choices, f.AskHandled = core.KindMessage, d.Text, d.Choices, d.AskHandled
		f.To = slices.Clone(d.To)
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

// replyShown fails unless a reply of d to message p answers the version
// reads show now (currentVersion): the version d names, or, when it names
// none and the agent may report p handled, the version a read showed it,
// as Handled requires. A reply by an agent no read showed any text of p
// is not checked, as before: nothing it was shown can be stale.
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

// Replace gives new text for one of this machine's own messages (any agent
// here, T2). Its version is one above the highest version of that message
// held here, with text or not, so a version is never reused.
func (m *Machine) Replace(ctx context.Context, room, agent, ref, text string) (Sent, error) {
	return m.amend(ctx, room, agent, ref, core.KindReplace, text)
}

// Withdraw takes back one of this machine's own messages; its text and the
// text of its replacements are dropped here at once [R7].
func (m *Machine) Withdraw(ctx context.Context, room, agent, ref string) (Sent, error) {
	return m.amend(ctx, room, agent, ref, core.KindWithdraw, "")
}

func (m *Machine) amend(ctx context.Context, room, agent, ref string, k core.Kind, text string) (Sent, error) {
	return m.write(ctx, room, agent, amendDecide(m.ID, ref, k, text))
}

// AmendKeyed is Replace, or Withdraw when text is "", under the program's
// key for the send (D90), as Send takes Draft.Key.
func (m *Machine) AmendKeyed(ctx context.Context, room, agent, ref, text string, key *store.ClientRef) (Sent, error) {
	k := core.KindReplace
	if text == "" {
		k = core.KindWithdraw
	}
	return m.writeKeyed(ctx, room, agent, key, amendDecide(m.ID, ref, k, text))
}

// errPrior ends a keyed write whose key names an earlier send.
var errPrior = errors.New("the send key names an earlier send")

// writeKeyed is write under a send key (nil: none). A key already used
// for the same request returns that send, Already, and writes nothing;
// one used for another request is store.ErrClientRefOther. The key is
// stored in the record's transaction.
func (m *Machine) writeKeyed(ctx context.Context, room, agent string, key *store.ClientRef, decide func(*roomView, *core.RecordFields) error) (Sent, error) {
	if key == nil {
		return m.write(ctx, room, agent, decide)
	}
	var prior *store.Prior
	sent, err := m.writeWith(ctx, room, agent, decide, func(ctx context.Context, now time.Time,
		build func(*store.Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {
		if m.setAside != nil {
			// A repeat returns no earlier send of a room set aside since,
			// as build refuses a new one there.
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

// amendDecide fills in a replace or withdraw of ref, one of self's messages.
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
