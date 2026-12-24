package localapi

import (
	"context"
	"fmt"

	"github.com/wallter/a2p2/internal/node"
)

type ViewReq struct {
	Agent    string `json:"agent"`
	Room     string `json:"room,omitempty"`
	Before   string `json:"before,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	Skipped  bool   `json:"skipped,omitempty"`
	Thread   string `json:"thread,omitempty"`
	After    string `json:"after,omitempty"`
	MaxBytes int    `json:"max_bytes"`
	// Soft marks MaxBytes as a default: see node.ViewOpts.
	Soft bool `json:"soft,omitempty"`
	// Ends asks for a thread's first message and its newest ones.
	Ends bool `json:"ends,omitempty"`
}

// ThreadGap is what a thread view of the first and newest messages left out:
// the messages after After and before Before (to the end when Before is empty).
type ThreadGap struct {
	Omitted int    `json:"omitted"`
	After   string `json:"after"`
	Before  string `json:"before,omitempty"`
}

// threadCall is the inbox call a note gives for what a thread view left out.
type threadCall struct {
	Thread   string `json:"thread"`
	After    string `json:"after"`
	Before   string `json:"before,omitempty"`
	MaxBytes int    `json:"max_bytes,omitempty"`
}

func (r ViewReq) call(after, before string) string {
	c := threadCall{Thread: r.Thread, After: after, Before: before}
	// A default budget is what the call gets anyway, except that without
	// before, after alone reads all that follows.
	if !r.Soft || before == "" {
		c.MaxBytes = r.MaxBytes
	}
	s, err := ToolJSON(c)
	if err != nil {
		return ""
	}
	return "inbox " + s
}

func (kind pageKind) note() string {
	if kind == threadPage {
		return "For later messages set after to the last id."
	}
	return "For older messages set before to the first id."
}

func (kind pageKind) render(es []node.Entry, local string, partial bool) ToolInbox {
	if partial {
		return renderView(es, local, kind.note())
	}
	return renderView(es, local, "")
}

func renderView(es []node.Entry, local, note string) ToolInbox {
	out := ToolView(entriesOf(es), local)
	out.CompactPreviews()
	out.Note = note
	return out
}

func (kind pageKind) fit(es []node.Entry, budget int, local string) (int, int) {
	return kind.fitNoted(es, budget, local, kind.note())
}

// fitNoted is fit for a view whose note, when something is left out, is note.
func (kind pageKind) fitNoted(es []node.Entry, budget int, local, note string) (int, int) {
	if len(es) == 0 {
		return 0, 0
	}
	i := kind.index(0, len(es))
	if len(es) == 1 {
		note = ""
	}
	return fitEntries(es, budget, local, renderView(es[i:i+1], local, note), kind)
}

// ends is the first message of a thread and its newest tail ones, with the gap
// between them, if any.
func ends(es []node.Entry, tail int) ([]node.Entry, *ThreadGap) {
	if tail >= len(es)-1 {
		return es, nil
	}
	out := append([]node.Entry{es[0]}, es[len(es)-tail:]...)
	gap := &ThreadGap{Omitted: len(es) - 1 - tail, After: toolEntry(EntryOf(es[0])).ID}
	if tail > 0 {
		gap.Before = toolEntry(EntryOf(out[1])).ID
	}
	return out, gap
}

func (r ViewReq) gapNote(g *ThreadGap) string {
	switch {
	case g == nil:
		return ""
	case g.Before == "":
		return fmt.Sprintf("%d later messages left out. Read them with %s", g.Omitted, r.call(g.After, ""))
	}
	return fmt.Sprintf("%d messages left out between the first and the newest. Read them with %s", g.Omitted, r.call(g.After, g.Before))
}

// fitEnds reports how many of the newest messages fit beside the first.
func (r ViewReq) fitEnds(es []node.Entry, budget int, local string) (int, int) {
	size := func(tail int) int {
		shown, gap := ends(es, tail)
		return toolPageSize(renderView(shown, local, r.gapNote(gap)))
	}
	rest := len(es) - 1
	// The whole thread has no note, so it can fit where fewer messages with one
	// do not: the sizes below are only monotonic while something is left out.
	if size(rest) <= budget {
		return rest, 0
	}
	tail, need := node.FitPage(rest-1, budget, size)
	if tail == 0 {
		if first := size(0); first > budget {
			return 0, first
		}
		need = 0
	}
	return tail, need
}

// viewEntries reads one budgeted view: the entries to show, the note that says
// how to read on, what a view of a thread's ends left out, and whether
// anything was left out.
func viewEntries(ctx context.Context, s *node.Surface, r ViewReq, local string) ([]node.Entry, string, *ThreadGap, bool, error) {
	kind := historyPage
	if r.Thread != "" {
		kind = threadPage
	}
	note := kind.note()
	if r.Before != "" && kind == threadPage {
		// The ids are not known yet: size the note by the longest it can be.
		long := "000000000000"
		note = "More messages in between. Read them with " + r.call(long, r.Before)
	}
	var all []node.Entry
	tail := 0
	o := node.ViewOpts{
		Room: r.Room, Thread: r.Thread, After: r.After, Before: r.Before,
		Skipped: r.Skipped, Limit: r.Limit, MaxBytes: r.MaxBytes, Soft: r.Soft,
		MinEntryBytes: toolEntryFloor,
		Fit: func(es []node.Entry, budget int) (int, int) {
			return kind.fitNoted(es, budget, local, note)
		},
	}
	if r.Ends {
		o.Ends = func(es []node.Entry, budget int) (int, int) {
			var need int
			all = es
			tail, need = r.fitEnds(es, budget, local)
			return tail, need
		}
	}
	es, partial, err := s.ViewPage(ctx, r.Agent, o)
	switch {
	case err != nil:
		return nil, "", nil, false, err
	case all != nil:
		// A default view keeps one newest message even over its budget.
		if r.Soft {
			tail = max(tail, min(1, len(all)-1))
		}
		_, gap := ends(all, tail)
		return es, r.gapNote(gap), gap, partial, nil
	case !partial:
		return es, "", nil, false, nil
	case r.Before != "" && kind == threadPage:
		note = "More messages in between. Read them with " + r.call(toolEntry(EntryOf(es[len(es)-1])).ID, r.Before)
	}
	return es, note, nil, true, nil
}

func viewPage(s *node.Surface) func(context.Context, ViewReq) (ToolInbox, error) {
	return func(ctx context.Context, r ViewReq) (ToolInbox, error) {
		local := s.LocalRoom()
		es, note, _, _, err := viewEntries(ctx, s, r, local)
		if err != nil {
			return ToolInbox{}, err
		}
		out := renderView(es, local, note)
		out.Completed = (&Entries{Entries: entriesOf(es)}).Completed()
		return out, nil
	}
}

func toolEntryFloor(e node.Entry) int { return 64 + len(e.Text) }
