package localapi

import (
	"github.com/wallter/a2p2/internal/node"
)

type (
	Entry struct {
		Key       string `json:"key"`
		Version   string `json:"version,omitempty"`
		Edited    bool   `json:"edited,omitempty"`
		Kind      string `json:"kind"`
		ID        string `json:"id"`
		Room      string `json:"room"`
		RoomLabel string `json:"room_label"`
		From      string `json:"from"`
		FromNode  string `json:"from_node"`

		ChangedBy string `json:"changed_by,omitempty"`

		FromThisMachine bool     `json:"from_this_machine"`
		IDShared        bool     `json:"id_shared,omitempty"`
		AuthorRemoved   bool     `json:"author_removed,omitempty"`
		To              []string `json:"to,omitempty"`
		OnlyYou         bool     `json:"only_you,omitempty"` // an unread entry that names the reader alone

		AskHandled  bool   `json:"ask_handled,omitempty"`
		Parent      string `json:"parent,omitempty"`
		Thread      string `json:"thread,omitempty"`
		ParentState string `json:"parent_state,omitempty"`

		ParentLine string `json:"parent_line,omitempty"`

		IDsFull bool   `json:"ids_full,omitempty"`
		Late    bool   `json:"late,omitempty"`
		Created string `json:"created"`
		Text    string `json:"text,omitempty"`

		TextCut int `json:"text_cut,omitempty"`
		// Completes is node.Entry.Completes: a key to report with seen.
		Completes string   `json:"completes,omitempty"`
		Choices   []string `json:"choices,omitempty"`

		Skipped bool `json:"skipped,omitempty"`

		Files        []EntryFile `json:"files,omitempty"`
		FilesPending bool        `json:"files_pending,omitempty"`
		FilesNote    string      `json:"files_note,omitempty"`

		Request string `json:"request,omitempty"`
		State   string `json:"state,omitempty"`
		Reason  string `json:"reason,omitempty"`
	}

	EntryFile struct {
		SHA384 string `json:"sha384"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		State  string `json:"state"`
	}

	Entries struct {
		Entries []Entry `json:"entries"`
		More    bool    `json:"more,omitempty"`
		// Gap is what a thread view of the first and newest messages left out.
		Gap *ThreadGap `json:"gap,omitempty"`
	}

	SeenEntry struct {
		Key     string `json:"key"`
		Version string `json:"version,omitempty"`
	}
)

// Completed lists the entries of a view that give whole what an inbox page had
// cut. Their reader reports them with seen once it has the text.
func (p *Entries) Completed() []SeenEntry {
	var out []SeenEntry
	for i := range p.Entries {
		if e := &p.Entries[i]; e.Completes != "" {
			out = append(out, SeenEntry{Key: e.Completes, Version: e.Version})
		}
	}
	return out
}

func EntryOf(e node.Entry) Entry {
	out := Entry{Key: e.Key, Version: e.Version, Edited: e.Edited, Kind: e.Kind, ID: e.ID, Room: e.Room, RoomLabel: e.RoomLabel,
		From: e.From, FromNode: e.FromNode, ChangedBy: e.ChangedBy, FromThisMachine: e.Here, IDShared: e.IDShared, AuthorRemoved: e.AuthorRemoved, Parent: e.Parent, Thread: e.Thread,
		ParentState: e.ParentState, ParentLine: e.ParentLine, IDsFull: e.IDsFull, OnlyYou: e.OnlyYou, Late: e.Late, Created: Time(e.Created), Text: e.Text, TextCut: e.TextCut, Completes: e.Completes, Choices: e.Choices,
		AskHandled: e.AskHandled, Skipped: e.Skipped, FilesPending: e.FilesPending, FilesNote: e.FilesNote,
		Request: e.Request, State: e.RequestState, Reason: e.RequestReason}
	if e.ToIDs != nil {
		out.To = append(out.To, e.ToIDs...)
	} else {
		for _, a := range e.To {
			out.To = append(out.To, node.AgentID(a))
		}
	}
	for _, f := range e.Files {
		out.Files = append(out.Files, EntryFile{SHA384: f.SHA384, Name: f.Name, Size: f.Size, State: f.State})
	}
	return out
}

func EntriesOf(es []node.Entry) []Entry {
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		out = append(out, EntryOf(e))
	}
	return out
}
