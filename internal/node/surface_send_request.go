package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/display"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// A send with files that waits for the person, as the page and the inbox show it.

type SendView struct {
	Agent            string
	AgentMark        string
	To               []string
	ToMarks          []string
	Everyone         bool
	Parent           string
	ParentAuthor     string
	ParentAuthorMark string
	Members          int
	Replaces         string
	Base             string
	ReplacesLine     string
	TextLine         string

	Body  string
	Files []SendFileView
	Terms string
}

type SendFileView struct {
	Path   string
	Name   string
	Size   int64
	SHA384 string
	Type   string
	Kept   bool
	Links  int
}

func (s *Surface) describeSend(ctx context.Context, q store.Request, v *RequestView) error {
	var d store.SendDraft
	if err := json.Unmarshal([]byte(q.Draft), &d); err != nil {
		return err
	}

	if d.Secret != "" {
		v.Warning = "this waits for you because " + display.Isolate(display.EscapeDisplay(d.Secret)) + " looks as if it held a secret, such as a key or a password"
	} else if linked := hardLinkedFile(d); linked != "" {
		v.Warning = "this waits for you because " + display.Isolate(display.EscapeDisplay(linked)) + " has more than one name on disk, so its other path could not be checked"
	}
	sv := &SendView{Everyone: d.Everyone || len(d.To) == 0,
		Parent: d.Parent, Replaces: d.Replaces, Base: d.Base, TextLine: display.EscapeDisplay(firstLineOf(d.Text)),
		Body: display.EscapeDisplayLines(d.Text), Terms: q.Terms}

	sv.Members = d.Members
	var parent *core.Addressee
	_ = s.m.view(ctx, q.Room, func(rv *roomView) error {
		if d.Replaces != "" {

			h, err := rv.get(d.Replaces)
			if err != nil || h == nil {
				return err
			}
			sv.Parent = h.f.Parent
			t, _, _, err := rv.currentText(h)
			if err == nil && t != nil {
				sv.ReplacesLine = display.EscapeDisplay(firstLineOf(t.f.Text))
			}
			if err != nil {
				return err
			}
		}
		if sv.Parent != "" && len(sv.To) == 0 && !sv.Everyone {
			if p, err := rv.get(sv.Parent); err == nil && p != nil {
				parent = &core.Addressee{Agent: p.f.Agent, Node: p.author}
			}
		}
		return nil
	})

	nodes := []string{s.m.ID}
	for _, a := range d.To {
		nodes = append(nodes, a.Node)
	}
	if parent != nil {
		nodes = append(nodes, parent.Node)
	}
	x, _ := s.ids(ctx, nodes)
	sv.Agent = x.agent(d.Agent, s.m.ID)
	sv.AgentMark = AuthorMark(sv.Agent, true)
	for _, a := range d.To {
		id := x.agent(a.Agent, a.Node)
		sv.To = append(sv.To, id)
		sv.ToMarks = append(sv.ToMarks, AuthorMark(id, a.Node == s.m.ID))
	}
	if parent != nil {
		sv.ParentAuthor = x.agent(parent.Agent, parent.Node)
		sv.ParentAuthorMark = AuthorMark(sv.ParentAuthor, parent.Node == s.m.ID)
	}
	var total int64
	for _, x := range d.Files {
		f := SendFileView{Path: display.EscapeDisplay(x.Path), Name: display.EscapeDisplay(x.Name), Size: x.Size, SHA384: x.SHA384, Type: x.Type, Kept: x.Kept,
			Links: x.Links}
		if x.Kept {
			f.Path = KeptPrefix + x.SHA384
		}
		total += x.Size
		sv.Files = append(sv.Files, f)
	}
	v.Send = sv
	v.Text = sendText(sv, v.RoomLabel, q.Room, total)
	return nil
}

func sendText(sv *SendView, label, room string, total int64) string {
	files := strconv.Itoa(len(sv.Files)) + " files"
	if len(sv.Files) == 1 {
		files = "1 file"
	}

	where := "room " + display.Isolate(display.EscapeDisplay(label)) + " (" + room + ")"

	agent := func(id, mark string) string {
		out := display.Isolate(display.EscapeDisplay(id))
		if mark != "" {
			out += " (" + mark + ")"
		}
		return out
	}
	to := "everyone in " + where + " (" + strconv.Itoa(sv.Members) + " members)"
	switch {
	case len(sv.To) > 0:
		ids := make([]string, len(sv.To))
		for i, a := range sv.To {
			mark := ""
			if i < len(sv.ToMarks) {
				mark = sv.ToMarks[i]
			}
			ids[i] = agent(a, mark)
		}
		to = strings.Join(ids, ", ") + " in " + where
	case !sv.Everyone && sv.ParentAuthor != "":
		to = agent(sv.ParentAuthor, sv.ParentAuthorMark) + ", the author of message " + sv.Parent + ", in " + where
	case !sv.Everyone:
		to = "the author of message " + sv.Parent + " in " + where
	}
	if sv.Replaces != "" {
		msg := sv.Replaces
		if sv.Base != "" {
			msg += " (version " + sv.Base + ")"
		}
		return fmt.Sprintf("replace message %s, which goes to %s, by agent %s, with new text and %s (%d bytes); "+
			"the replacement has only the files listed", msg, to, agent(sv.Agent, sv.AgentMark), files, total) + linksNote(sv.Files)
	}
	return fmt.Sprintf("send a message by agent %s to %s with %s (%d bytes): the files are the bytes copied when the agent asked",
		agent(sv.Agent, sv.AgentMark), to, files, total) + linksNote(sv.Files)
}

func linksNote(fs []SendFileView) string {
	var b strings.Builder
	for i, f := range fs {
		if f.Links > 1 && !f.Kept {
			fmt.Fprintf(&b, "; file %d has %d names on disk, so it may be a file you know by another path", i+1, f.Links)
		}
	}
	return b.String()
}

func (v *roomView) requestEntries(label string, visit func(Entry)) error {
	return v.rd.UnconfirmedSends(v.room, label, func(q store.Request, d store.SendDraft) {
		e := Entry{Key: q.ID, Kind: EntryRequest, ID: q.ID, Room: q.Room, From: core.AgentID(label, v.self), FromNode: v.self,
			Created: q.DecidedAt, Request: q.ID, RequestState: RequestDeclined, RequestReason: q.Reason}
		if q.State == store.RequestApproved {
			e.RequestState, e.RequestReason, e.ID = RequestSent, "", sentID(q, d)
		} else if q.State == store.RequestFailed && q.Reason == "" {
			e.RequestReason = "failed"
		}
		visit(e)
	})
}

func (s *Surface) seenRequest(ctx context.Context, label, id string) (SeenResult, error) {
	res := SeenResult{Key: id, Reason: SeenNotShown}
	q, err := s.m.st.GetRequest(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	var d store.SendDraft
	if q.Kind != store.RequestSendFiles || q.State == store.RequestPending ||
		json.Unmarshal([]byte(q.Draft), &d) != nil || d.Agent != label {
		return res, nil
	}
	if err := s.m.st.Show(ctx, label, q.Room, []store.Shown{{Key: store.RequestMarkKey(id), Msg: id}}); err != nil {
		return res, err
	}
	return SeenResult{Key: id, Confirmed: true}, nil
}
