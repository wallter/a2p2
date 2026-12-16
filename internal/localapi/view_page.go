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

func viewPage(s *node.Surface) func(context.Context, ViewReq) (ToolInbox, error) {
	return func(ctx context.Context, r ViewReq) (ToolInbox, error) {
		render := func(es []node.Entry, partial bool) ToolInbox {
			out := ToolView(entriesOf(es), s.LocalRoom())
			out.CompactPreviews()
			if partial {
				// Removing this field costs less than one message adds,
				// keeping the page size monotone for FitPage.
				out.Note = "For older messages set before to the first id."
				if r.Thread != "" {
					out.Note = "For later messages set after to the last id."
				}
			}
			return out
		}
		es, partial, err := s.ViewPage(ctx, r.Agent, node.ViewOpts{
			Room: r.Room, Thread: r.Thread, After: r.After, Before: r.Before,
			Skipped: r.Skipped, Limit: r.Limit, MaxBytes: r.MaxBytes,
			MinEntryBytes: toolEntryFloor,
			Size: func(es []node.Entry, partial bool) int {
				text, _ := ToolJSON(render(es, partial))
				return len(text)
			},
		})
		if err != nil {
			return ToolInbox{}, err
		}
		return render(es, partial), nil
	}
}

// ToolEntry always writes id, room_label, from, from_this_machine and
// created. Even empty values take over 64 bytes. Text escapes only grow
// in JSON (a CRLF becomes a newline, encoded as two bytes again).
func toolEntryFloor(e node.Entry) int { return 64 + len(e.Text) }
