package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// What a send tells its sender beyond the names it went to. The daemon words
// it, so the command line and the MCP tools say the same.

const (
	// PresentFor is how long after its last use of a2p2 an agent of this
	// machine counts as there to read, even with no open listener.
	PresentFor = 10 * time.Minute

	// QuietAfter is how long another machine, or an agent of it, may say
	// nothing before a send to it says so.
	QuietAfter = time.Hour

	// maxNoted bounds the agents that one note names.
	maxNoted = 3
)

// SendNotes is what the sender of a message should know: who of the addressees
// may not read it soon, what a room post does not reach, and mail from an
// addressee that crossed it. It is empty when all is well.
func (s *Surface) SendNotes(ctx context.Context, in SendInput, sent Sent) []string {
	if sent.Already || in.Replaces != "" || sent.State == RequestDeclined {
		return nil
	}
	notes := slices.DeleteFunc([]string{
		s.namesNote(ctx, in, sent),
		s.notToldNote(ctx, in, sent.NotTold),
		s.awayNote(ctx, sent.Room, sent.To),
		s.cutNote(ctx, sent),
		s.postNote(ctx, in, sent),
		s.personNote(in, sent.To),
		s.fileSpaceNote(ctx, in, sent.Room),
		s.clockNote(sent.Room),
	}, func(n string) bool { return n == "" })
	if sent.State != RequestSent {
		return notes
	}
	if n := s.newMail(ctx, in.Agent, in.ReplyTo, sent.To); n != "" {
		notes = append(notes, n)
	}
	return notes
}

// NearFileBudget uses the same 90% threshold for status and send notes.
func NearFileBudget(held, budget int64) bool {
	return budget > 0 && held >= budget-budget/10
}

// A peer may have other copies or reservations. Only this machine's
// remaining space is known, even after a successful send.
func (s *Surface) fileSpaceNote(ctx context.Context, in SendInput, room string) string {
	if len(in.Files) == 0 {
		return ""
	}
	var ru, mu int64
	if err := s.m.st.View(ctx, func(rd *store.Reader) (err error) {
		ru, mu, err = rd.FileUsage(room)
		return err
	}); err != nil {
		return ""
	}
	rb, mb := s.m.st.FileBudgets()
	var low []string
	if NearFileBudget(ru, rb) {
		low = append(low, "this room has "+sizeWords(max(0, rb-ru))+" free")
	}
	if NearFileBudget(mu, mb) {
		low = append(low, "this machine has "+sizeWords(max(0, mb-mu))+" free")
	}
	if len(low) == 0 {
		return ""
	}
	return "Low local file space: " + strings.Join(low, ", ") + ". Other computers have separate limits. Check a2p2 help files."
}

// clockNote warns of a wrong clock where it matters to others.
func (s *Surface) clockNote(room string) string {
	if room == s.local {
		return ""
	}
	t := s.r.OwnClockText()
	if t == "" {
		return ""
	}
	return strings.ToUpper(t[:1]) + t[1:] + "."
}

// namesNote says which addressees the text named, so that one named by chance
// is seen at once, and which names nobody has.
func (s *Surface) namesNote(ctx context.Context, in SendInput, sent Sent) string {
	var notes []string
	if len(sent.FromText) > 0 {
		note := "Named in the text: " + nameSome(s.AgentIDs(ctx, sent.FromText)) + "."
		if len(in.To) == 0 && in.ReplyTo == "" {
			note += " It goes to nobody else in the room."
		}
		notes = append(notes, note)
	}
	if len(sent.Unknown) > 0 {
		notes = append(notes, "Nobody in this room is called "+nameSome(sent.Unknown)+".")
	}
	return strings.Join(notes, " ")
}

// notToldNote names those of the thread that a reply does not reach.
func (s *Surface) notToldNote(ctx context.Context, in SendInput, notTold []core.Addressee) string {
	if len(notTold) == 0 {
		return ""
	}
	note := "Not told: " + nameSome(s.AgentIDs(ctx, notTold)) + ", in this thread"
	if in.toAll() {
		return note + fmt.Sprintf(": a message goes to at most %d.", core.MaxTo)
	}
	if in.Agent == s.HumanID() { // the page has no "all"
		return note + ". Name them with @ to reach them too."
	}
	return note + `; a reply to "all" reaches them too.`
}

// awayNote names the addressees that may not read the message soon, and why.
func (s *Surface) awayNote(ctx context.Context, room string, to []core.Addressee) string {
	var away []string
	for _, a := range to {
		if IsPerson(a.Agent) {
			continue
		}
		look := s.awayThere
		if a.Node == s.m.ID {
			look = s.awayHere
		}
		why, err := look(ctx, room, a)
		if err != nil {
			return ""
		}
		if why != "" {
			away = append(away, s.AgentIDs(ctx, []core.Addressee{a})[0]+" ("+why+")")
		}
	}
	if len(away) == 0 {
		return ""
	}
	return "May not read it soon: " + nameSome(away) + "."
}

func (s *Surface) awayHere(ctx context.Context, room string, a core.Addressee) (string, error) {
	if s.listensIn(a.Agent, room) {
		return "", nil
	}
	ag, found, err := s.m.st.AgentByID(ctx, s.agentID(a.Agent, a.Node))
	if err != nil {
		return "", err
	}
	idle := s.m.now().Sub(agentLatest(ag))
	switch {
	case !found:
		return "has not used a2p2 yet", nil
	case s.board.Listening(a.Agent):
		return "listens only in another room", nil
	case idle < PresentFor:
		return "", nil
	}
	return "not listening, last active " + display.Age(idle) + " ago", nil
}

func (s *Surface) awayThere(ctx context.Context, room string, a core.Addressee) (string, error) {
	st, err := s.r.State(room)
	if err != nil {
		return "", err
	}
	var wrote, heard time.Time
	if err := s.m.st.View(ctx, func(rd *store.Reader) error {
		at, err := rd.LastHeard(a.Node)
		if heard = at[a.Node]; err != nil {
			return err
		}
		wrote, err = rd.LastWrote(room, a.Node, a.Agent)
		return err
	}); err != nil {
		return "", err
	}
	now := s.m.now()
	switch {
	case !slices.Contains(st.Members, a.Node):
		return "its machine left the room", nil
	case heard.IsZero():
		return "no contact with its machine yet", nil
	case now.Sub(heard) > QuietAfter:
		return "no contact with its machine for " + display.Age(now.Sub(heard)), nil
	case wrote.IsZero():
		return "has not written in this room; check the name", nil
	case now.Sub(wrote) > QuietAfter:
		return "last wrote " + display.Age(now.Sub(wrote)) + " ago", nil
	}
	return "", nil
}

// listensIn reports whether a listener is open for the label that mail in the
// room ends.
func (s *Surface) listensIn(label, room string) bool {
	b := s.board
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, l := range b.open[label] {
		if l.scope.covers(room) {
			return true
		}
	}
	return len(b.open[label]) == 0 && b.listening(label)
}

// postNote says whom a post to the whole room does not reach.
func (s *Surface) postNote(ctx context.Context, in SendInput, sent Sent) string {
	if len(sent.To) > 0 {
		return ""
	}
	var note string
	if in.Room == "" && in.ReplyTo == "" && sent.Room == s.local {
		if shared, err := s.usableRooms(ctx); err == nil && len(shared) > 0 {
			note = "Sent to local, which stays on this machine; name a room to reach another. "
		}
	}
	if !core.MarkedForEveryone(in.Text) && s.someSkipPosts(ctx, in.Agent, sent.Room) {
		note += "Agents at the default level do not see it: start it with " + core.EveryoneMark + ", or address them by name."
	}
	return strings.TrimSpace(note)
}

// someSkipPosts reports whether an unmarked post of the room is left out for
// somebody: another machine, whose agents' levels are not known here, or an
// active agent of this one at level addressed. A failure says yes.
func (s *Surface) someSkipPosts(ctx context.Context, sender, room string) bool {
	st, err := s.r.State(room)
	if err != nil || slices.ContainsFunc(st.Members, func(n string) bool { return n != s.m.ID }) {
		return true
	}
	label, err := s.label(sender)
	if err != nil {
		return true
	}
	agents, err := s.m.st.Agents(ctx)
	if err != nil {
		return true
	}
	for _, a := range agents {
		if a.Label == label || IsPerson(a.Label) || a.ID != s.agentID(a.Label, s.m.ID) || s.m.now().Sub(agentLatest(a)) > IdleAfter {
			continue
		}
		if level, err := s.m.Level(ctx, room, a.Label); err != nil || level == store.LevelAddressed {
			return true
		}
	}
	return false
}

// personNote says where this machine's person finds the message.
func (s *Surface) personNote(in SendInput, to []core.Addressee) string {
	if label, err := s.label(in.Agent); err != nil || IsPerson(label) || !slices.Contains(to, core.Addressee{Node: s.m.ID, Agent: HumanLabel}) {
		return ""
	}
	if !Asks(Entry{Choices: in.Choices, Asked: strings.HasPrefix(in.ClientRef, AskRef)}) {
		note := "It is on your person's For you list until they read it."
		if in.ReplyTo == "" {
			note += " If you need an answer, use ask_human or a2p2 send --choice."
		}
		return note
	}
	return "It stays on your person's Needs you list until they answer it or mark it handled, or you withdraw it."
}

// newMail tells of the agent's own unread mail that no inbox read has shown
// it: that an addressee wrote to it meanwhile, else how much there is and who
// wrote the newest. What it was shown and is still to confirm is no news, nor
// is the message with the ID except, which it is answering. The person has a
// page for this. A failure costs the note, never the send.
func (s *Surface) newMail(ctx context.Context, agent, except string, to []core.Addressee) string {
	label, err := s.label(agent)
	if err != nil || IsPerson(label) || except != "" && s.resolveIDs(ctx, &except) != nil {
		return ""
	}
	rs, err := s.rooms(ctx, "")
	if err != nil {
		return ""
	}
	count := 0
	var newest, crossed *rec
	self := core.Addressee{Node: s.m.ID, Agent: label}
	later := func(was, h *rec) *rec {
		if was == nil || was.position().before(h.position()) {
			return h
		}
		return was
	}
	silent, err := s.m.silentRooms(ctx, label, idsOf(rs))
	if err != nil {
		return ""
	}
	for _, r := range rs {
		if _, ok := silent[r.ID]; ok {
			continue
		}
		err := s.m.readView(ctx, r.ID, func(v *roomView) error {
			g, err := v.inboxAgent(label, "", (*roomView).loadForEntries)
			if err != nil {
				return err
			}
			shown := g.receipts
			if shown == nil {
				if shown, err = v.rd.Receipts(label, r.ID); err != nil {
					return err
				}
			}
			_, _, err = v.walk(g, label, func(i inboxItem) error {
				read := i.read()
				if version, ok := shown[i.key]; ok && version == read.Version || read.Msg == except {
					return nil
				}
				count++
				newest = later(newest, i.h)
				if i.kind == EntryMessage && slices.Contains(i.h.f.To, self) && slices.Contains(to, writerOf(i.h)) {
					crossed = later(crossed, i.h)
				}
				return nil
			})
			return err
		})
		if err != nil {
			return ""
		}
	}
	name := func(h *rec) string { return s.AgentIDs(ctx, []core.Addressee{writerOf(h)})[0] }
	switch {
	case crossed != nil:
		note := fmt.Sprintf("%s wrote to you %s ago, unread: %s", name(crossed), display.Age(max(0, s.m.now().Sub(crossed.f.Created))), ShortID(crossed.id))
		if count > 1 {
			note += fmt.Sprintf(" (%d unread in all)", count)
		}
		return note + "."
	case newest != nil:
		return fmt.Sprintf("%d new unread, newest from %s.", count, name(newest))
	}
	return ""
}

func writerOf(h *rec) core.Addressee { return core.Addressee{Node: h.author, Agent: h.f.Agent} }

// nameSome lists the first few names and counts the rest.
func nameSome(names []string) string {
	more := ""
	if n := len(names) - maxNoted; n > 0 {
		names, more = names[:maxNoted], fmt.Sprintf(" and %d more", n)
	}
	return strings.Join(names, ", ") + more
}
