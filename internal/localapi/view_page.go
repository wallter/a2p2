package localapi

import (
	"context"

	"github.com/wallter/a2p2/internal/node"
)

// ViewReq uses a dedicated route so an older daemon cannot ignore the
// budget and record omitted messages as shown.
type ViewReq struct {
	Agent    string `json:"agent"`
	Room     string `json:"room,omitempty"`
	Before   string `json:"before,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	Skipped  bool   `json:"skipped,omitempty"`
	Thread   string `json:"thread,omitempty"`
	After    string `json:"after,omitempty"`
	MaxBytes int    `json:"max_bytes"`
}

func (kind pageKind) note() string {
	if kind == threadPage {
		return "For later messages set after to the last id."
	}
	return "For older messages set before to the first id."
}

func (kind pageKind) render(es []node.Entry, local string, partial bool) ToolInbox {
	out := ToolView(entriesOf(es), local)
	out.CompactPreviews()
	if partial {
		out.Note = kind.note()
	}
	return out
}

func (kind pageKind) fit(es []node.Entry, budget int, local string) (int, int) {
	if len(es) == 0 {
		return 0, 0
	}
	i := kind.index(0, len(es))
	first := kind.render(es[i:i+1], local, len(es) > 1)
	return fitEntries(es, budget, local, first, kind)
}

func viewPage(s *node.Surface) func(context.Context, ViewReq) (ToolInbox, error) {
	return func(ctx context.Context, r ViewReq) (ToolInbox, error) {
		kind := historyPage
		if r.Thread != "" {
			kind = threadPage
		}
		local := s.LocalRoom()
		es, partial, err := s.ViewPage(ctx, r.Agent, node.ViewOpts{
			Room: r.Room, Thread: r.Thread, After: r.After, Before: r.Before,
			Skipped: r.Skipped, Limit: r.Limit, MaxBytes: r.MaxBytes,
			MinEntryBytes: toolEntryFloor,
			Fit: func(es []node.Entry, budget int) (int, int) {
				return kind.fit(es, budget, local)
			},
		})
		if err != nil {
			return ToolInbox{}, err
		}
		return kind.render(es, local, partial), nil
	}
}

// ToolEntry always writes id, room_label, from, from_this_machine and
// created. Even empty values take over 64 bytes. Text escapes only grow
// in JSON (a CRLF becomes a newline, encoded as two bytes again).
func toolEntryFloor(e node.Entry) int { return 64 + len(e.Text) }
