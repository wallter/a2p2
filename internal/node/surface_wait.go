// Waiting for mail: a2p2 wait, its adapters and the wake hook.

package node

import (
	"context"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// MaxSettle is the longest settle time of a wait.
const MaxSettle = 5 * time.Minute

// signalledSettle is by how much longer a burst settles for a signal while
// mail of an earlier signal is still unread: the agent is awake and reads.
const signalledSettle = 4

// MaxSignalled bounds what one signal reports; the rest makes another.
const MaxSignalled = 1000

// hookSilence is how long hooks leave out unread mail that a wait has printed.
// The next wait of the session marks it seen, usually after seconds; the time
// covers a long turn before that. In a harness that names no session it also
// bounds how long the mail of one that ended without another wait goes unsaid.
const hookSilence = 4 * time.Hour

// WaitOpts are the options of WaitMail.
type WaitOpts struct {
	InboxOpts
	Settle time.Duration // answer once no more mail came for so long
	// Confirm says the agent has handled what its last wait printed. The first
	// call of a wait marks that as seen, as far as this wait covers it.
	Confirm bool
	// Session is the ID of the harness session that waits, if known. What a wait
	// of another one printed is mail that this one has not got.
	Session string
	// Signal is for a caller that shows no text: a program that wakes an agent.
	Signal bool
	// Hook, a signal too, is the wake hook of a harness: addressed mail that no
	// read has shown, and only while nothing else listens (D195).
	Hook bool
}

// WaitView is what a wait found: a page of the mail that no wait has reported,
// or nothing when the time was up.
type WaitView struct {
	InboxView
	Unread, ToYou int          // all of it, not only the page
	Signal        []store.Read // instead of the page, for a signal
	Replaced      bool         // a newer wait of the agent took over
	NoWake        int          // when the time was up: unread mail that does not wake the agent
}

// WaitMail waits for mail that wakes the agent. What it returns counts as
// reported only when the caller says so (Reported), so none is lost on the way.
func (s *Surface) WaitMail(ctx context.Context, agent, room string, o WaitOpts) (out WaitView, err error) {
	if o.Settle < 0 || o.Settle > MaxSettle {
		return out, userErr("settle is 0 to %d seconds", int(MaxSettle/time.Second))
	}
	r, err := s.inboxRead(ctx, agent, room, o.InboxOpts)
	if err != nil {
		return out, err
	}
	kind, scope := ListenWait, r.scope()
	if o.Hook {
		kind, scope = ListenHook, waitScope{}
	}
	ctx, end, err := s.listen(ctx, r, kind, scope)
	if err == errNewerWait {
		return WaitView{Replaced: true}, nil
	}
	if err != nil {
		return out, err
	}
	defer func() {
		if err = end(out.Unread > 0, err); err != nil {
			out = WaitView{Replaced: err == errNewerWait}
		}
		if out.Replaced {
			err = nil
		}
	}()
	older := 0
	look := func(first bool) (*inboxWindow, InboxView, error) {
		w := newInboxWindow(r.filter, r.limit)
		w.look = &waitLook{wait: true, hook: o.Hook, session: o.Session}
		if o.Signal {
			w.look.signalled = s.board.signalled(r.label)
		}
		v, err := s.inbox(ctx, r.label, r.room, w)
		if err == nil && first && o.Confirm && len(w.look.printed) > 0 {
			_, older, err = s.seen(ctx, r.label, w.look.printed)
		}
		return w, v, err
	}
	w, v, err := s.await(ctx, r, o.Settle, look)
	if err != nil {
		return WaitView{}, err
	}
	if !w.look.wakes {
		return WaitView{NoWake: w.look.cut + len(w.look.fresh)}, nil
	}
	if err := s.m.hookAt("wait:found"); err != nil {
		return WaitView{}, err
	}
	out = WaitView{Unread: len(w.look.fresh), ToYou: w.look.toYou}
	if o.Signal {
		out.Signal = w.look.fresh[:min(len(w.look.fresh), MaxSignalled)]
		return out, nil
	}
	if out.InboxView, err = s.showPage(ctx, r, v); err != nil {
		return WaitView{}, err
	}
	if r.Older && !r.filter.active() {
		out.Older = older + s.m.passLapsed(ctx, r.label, w.lapsed)
	}
	return out, nil
}

// Reported records that a wait's answer reached the agent: printed whole in a
// harness session, or only signalled. No later wait of that session reports the
// same again, and its hooks keep silent about it (hookSilence). It all stays unread.
func (s *Surface) Reported(ctx context.Context, agent, session string, reads []store.Read, signal bool) error {
	label, err := s.label(agent)
	if err != nil {
		return err
	}
	if err := checkReported(reads); err != nil {
		return err
	}
	if signal {
		s.board.signal(label, reads)
		return nil
	}
	s.board.printed(label)
	outcomes := reads[:0:0]
	for _, r := range reads {
		if strings.HasPrefix(r.Key, "q_") { // the outcome of a request has no other state than seen
			outcomes = append(outcomes, r)
		}
	}
	if err := s.m.st.Printed(ctx, label, session, reads); err != nil || len(outcomes) == 0 {
		return err
	}
	_, _, err = s.seen(ctx, label, outcomes)
	return err
}

const maxReadID = 128 // bytes of a key or a version, which are at most a mark and an id

func checkReported(reads []store.Read) error {
	if len(reads) > MaxSignalled {
		return userErr("reported takes at most %d entries in one call", MaxSignalled)
	}
	for _, r := range reads {
		if r.Key == "" || len(r.Key) > maxReadID || len(r.Version) > maxReadID {
			return userErr("reported takes the key and version of each entry as wait gave them")
		}
	}
	return nil
}

// waitLook is what one look for a waiting reader gathers besides the page.
type waitLook struct {
	wait      bool              // leave out and collect what a wait of the session has printed
	session   string            // "" if not known
	hook      bool              // leave out what any read has shown
	signalled map[string]string // leave out these versions, by key

	room    string // of how
	how     map[string]store.Receipt
	printed []store.Read
	fresh   []store.Read
	toYou   int
	cut     int // left out: a wait showed only their start
	wakes   bool
	again   bool // mail of an earlier signal is still unread
}

// take notes an unread entry and says whether it goes on the page.
func (l *waitLook) take(v *roomView, g *agentState, agent string, e Entry) (bool, error) {
	if l.room != v.room {
		l.room, l.how = v.room, nil
		if l.wait {
			var err error
			if l.how, err = v.rd.HowShown(agent, v.room); err != nil {
				return false, err
			}
		}
	}
	read := store.Read{Key: e.Key, Version: e.Version}
	shown, ok := l.how[e.Key]
	ok = ok && shown.Version == e.Version && (shown.How != store.ShownPrinted || shown.PrintedFor(l.session))
	if ok && shown.How == store.ShownNoList { // once its list came, it is news
		ver, err := v.get(e.Version)
		if err != nil {
			return false, err
		}
		_, ok = v.listState(ver)
	}
	switch version, told := l.signalled[e.Key]; {
	case told && version == e.Version:
		l.again = true
		return false, nil
	case l.hook && (ok || !e.ToYou && !core.MarkedForEveryone(e.Text)):
		return false, nil
	case ok && shown.How == store.ShownPrinted:
		l.printed = append(l.printed, read)
		return false, nil
	case ok && shown.How >= store.ShownCut:
		l.cut++
		return false, nil
	}
	l.fresh = append(l.fresh, read)
	if e.ToYou {
		l.toYou++
	}
	if l.wakes {
		return true, nil
	}
	wakes, err := v.wakes(g, agent, e)
	l.wakes = wakes
	return true, err
}

// wakes is the one rule for which unread entry ends a wait, signals an agent
// or gets a line of a hook. The rest comes with the next read. An @everyone at
// level addressed wakes only an agent that wrote in the room lately (D207):
// others in a shared room would else be woken by every post of a talk they have
// no part in.
func (v *roomView) wakes(g *agentState, agent string, e Entry) (bool, error) {
	switch {
	case core.IsFYI(e.Text):
		return false, nil
	case e.ToYou, IsPerson(agent), g.level == store.LevelAll:
		return true, nil
	}
	return v.rd.WroteSince(v.room, v.self, agent, v.now.Add(-IdleAfter))
}
