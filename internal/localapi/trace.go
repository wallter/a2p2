package localapi

import (
	"github.com/wallter/a2p2/internal/node"
)

type (
	IDReq struct {
		ID string `json:"id"`
	}

	Copy struct {
		Node     string `json:"node"`
		At       string `json:"at"`
		Member   bool   `json:"member"`
		IDShared bool   `json:"id_shared,omitempty"`
	}

	Handled struct {
		Agent           string `json:"agent"`
		FromThisMachine bool   `json:"from_this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		At              string `json:"at"`
	}

	TraceResp struct {
		ID     string `json:"id"`
		Room   string `json:"room"`
		Saved  bool   `json:"saved"`
		Reason string `json:"reason"`

		From            string    `json:"from"`
		FromThisMachine bool      `json:"from_this_machine"`
		IDShared        bool      `json:"id_shared,omitempty"`
		ConflictingIDs  []string  `json:"conflicting_ids,omitempty"`
		Copies          []Copy    `json:"copies"`
		Handled         []Handled `json:"handled"`

		Files []TraceFile `json:"files,omitempty"`

		To []Recipient `json:"to,omitempty"`
	}

	Recipient struct {
		Agent           string `json:"agent"`
		FromThisMachine bool   `json:"this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		Known           *bool  `json:"known_here,omitempty"`
		Read            *bool  `json:"read,omitempty"`

		EditRead *bool `json:"edit_read,omitempty"`
	}

	TraceFile struct {
		SHA384  string   `json:"sha384"`
		Name    string   `json:"name"`
		Size    int64    `json:"size"`
		State   string   `json:"state"`
		Holders []Holder `json:"holders"`
	}
)

func TraceOf(t node.TraceView) TraceResp {
	out := TraceResp{ID: t.ID, Room: t.Room, Saved: t.Saved, Reason: t.Reason, Copies: []Copy{}, Handled: []Handled{},
		From: t.From, FromThisMachine: t.Here, IDShared: t.IDShared, ConflictingIDs: t.ConflictingIDs}
	for _, c := range t.Copies {
		out.Copies = append(out.Copies, Copy{Node: c.Node, At: Time(c.At), Member: c.Member, IDShared: c.IDShared})
	}
	for _, h := range t.Handled {
		out.Handled = append(out.Handled, Handled{Agent: h.Agent, FromThisMachine: h.Here, IDShared: h.IDShared, At: Time(h.At)})
	}
	for _, r := range t.To {
		rc := Recipient{Agent: r.Agent, FromThisMachine: r.Here, IDShared: r.IDShared}
		if r.Here {
			known, read := r.Known, r.Read
			rc.Known, rc.Read, rc.EditRead = &known, &read, r.EditRead
		}
		out.To = append(out.To, rc)
	}
	for _, f := range t.Files {
		tf := TraceFile{SHA384: f.SHA384, Name: f.Name, Size: f.Size, State: f.State, Holders: append([]Holder{}, f.Holders...)}
		out.Files = append(out.Files, tf)
	}
	return out
}
