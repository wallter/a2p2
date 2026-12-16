package node

// The entry as an agent sees it: its text and its parents, whether it
// is in the agent's time, and who handled it.

import (
	"slices"
	"unicode"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// header attributes messages and notices the same way for hooks and
// full listings. It does not load parent previews or file details.
func (v *roomView) header(i inboxItem) (Entry, error) {
	h, kind, key := i.h, i.kind, i.key
	e := Entry{Key: key, Kind: kind, ID: h.id, Record: h.id, Room: v.room,
		From: core.AgentID(h.f.Agent, h.author), FromNode: h.author, Created: h.f.Created,
		Epoch: h.f.Epoch, Seq: h.f.Seq, AuthorRemoved: v.removed(h.author), gen: v.gen}
	if kind == EntryVoided {
		e.AuthorRemoved = true
		return e, nil
	}
	msg := h
	if h.f.Kind != core.KindMessage {
		e.ID = h.f.Ref
		t, err := v.get(h.f.Ref)
		if err != nil {
			return Entry{}, err
		}
		msg = t
	}
	if msg != nil {
		// A notice names the message's author as the message does, and
		// the agent that wrote the replace or withdraw in ChangedBy when
		// it is another: any agent of the author's machine may (T2), so
		// the same message never shows two labels (D65).
		if msg != h && msg.author == h.author {
			e.From = core.AgentID(msg.f.Agent, msg.author)
			e.ChangedBy = changedBy(msg, h)
		}
		e.To, e.AskHandled = msg.f.To, msg.f.AskHandled
		// A reply whose parent fails its check is shown without a parent
		// (PROTOCOL section 2).
		if msg.effect != store.EffectBadReference {
			e.Parent, e.Thread = msg.f.Parent, msg.f.Thread
		}
	}
	if kind == EntryExpired {
		// An expired edit marks the message edited but shows no writer of text.
		_, ver, _, err := v.currentText(h)
		if err != nil {
			return Entry{}, err
		}
		e.Edited = ver.id != h.id
	} else if i.ver != nil {
		e.Text, e.Choices, e.Version = i.text.f.Text, h.f.Choices, i.ver.id
		e.Edited = kind == EntryReplaced || i.ver.id != h.id
		if kind == EntryMessage {
			e.ChangedBy = changedBy(h, i.ver)
		}
	}
	return e, nil
}

func (v *roomView) render(i inboxItem) (*Entry, error) {
	e, err := v.header(i)
	if err != nil {
		return nil, err
	}
	return &e, v.details(&e)
}

// details completes a header inside the same room snapshot. The
// version chosen by decide is already in the room's record cache.
func (v *roomView) details(e *Entry) error {
	if e.Version != "" {
		v.fileState(e, v.byID[e.Version])
	}
	var err error
	e.ParentState, e.ParentLine, err = v.parentPreview(e.Parent)
	return err
}

// parentLineWords and parentLineRunes bound ParentLine: enough of a
// question to tell it from the others open, little enough for every reply
// of an inbox page.
const (
	parentLineWords = 8
	parentLineRunes = 60
)

// parentPreview never quotes a replaced parent. We don't know which
// version the reply answered, and a later edit could change its meaning (D62).
func (v *roomView) parentPreview(id string) (state, line string, err error) {
	if id == "" {
		return "", "", nil
	}
	h, err := v.get(id)
	if err != nil {
		return "", "", err
	}
	switch {
	case h == nil || h.reason == store.ReasonMissing || h.reason == store.ReasonNotAdmitted:
		return ParentMissing, "", nil
	case h.reason == store.ReasonWithdrawn:
		return ParentWithdrawn, "", nil
	case h.reason == store.ReasonExpired:
		return ParentExpired, "", nil
	}
	if line, ok := v.parentLines[h]; ok {
		return ParentHere, line, nil
	}
	text, ver, wait, err := v.currentText(h)
	if err != nil {
		return "", "", err
	}
	if wait == nil && ver == h && ver.reason == store.ReasonLive {
		line = startWords(text.f.Text)
	}
	if v.parentLines == nil {
		v.parentLines = make(map[*rec]string)
	}
	v.parentLines[h] = line
	return ParentHere, line, nil
}

// startWords is the first parentLineWords words of text's first line that
// has any, at most parentLineRunes runes, with "..." when cut.
func startWords(text string) string {
	var out [parentLineRunes]rune
	n, words := 0, 0
	space := true
	for _, r := range text {
		if r == '\n' && n > 0 {
			break
		}
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space {
			if words == parentLineWords {
				return string(out[:n]) + "..."
			}
			if n > 0 && n < len(out) {
				out[n] = ' '
				n++
			}
			words++
			space = false
		}
		if n == len(out) {
			return string(out[:]) + "..."
		}
		out[n] = r
		n++
	}
	return string(out[:n])
}

// changedBy is the agent id of the writer of r, a replace or withdraw of
// message msg, when another agent of the author's machine wrote it; ""
// when msg's own agent did, or r is msg.
func changedBy(msg, r *rec) string {
	if r == nil || r == msg || r.author != msg.author || r.f.Agent == msg.f.Agent {
		return ""
	}
	return core.AgentID(r.f.Agent, r.author)
}

// inTime says whether message r is in the agent's time: after where its
// time began in r's stream, or, for a message addressed to it, after where
// its time began for those (an agent registered after a brief was sent to
// it reads the brief; D73). The model's inTime is the same.
func (g *agentState) inTime(r *rec, self string) bool {
	k := r.stream()
	if r.f.Seq > g.start[k] {
		return true
	}
	return r.f.Seq > g.early[k] && slices.Contains(r.f.To, core.Addressee{Node: self, Agent: g.agent})
}

func relevant(r *rec, self, agent string) bool {
	if r.f.Kind != core.KindMessage || (r.author == self && r.f.Agent == agent) {
		return false
	}
	if len(r.f.To) == 0 {
		return true
	}
	for _, a := range r.f.To {
		if a.Node == self && a.Agent == agent {
			return true
		}
	}
	return false
}

func (v *roomView) handledByAgent(msg, agent string) (bool, error) {
	rs, err := v.counted(msg, core.KindHandled)
	if err != nil {
		return false, err
	}
	for _, r := range rs {
		if r.author == v.self && r.f.Agent == agent {
			return true, nil
		}
	}
	return false, nil
}
