package localapi

import (
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

type byteCount int

func (n *byteCount) Write(p []byte) (int, error) {
	*n += byteCount(len(p))
	return len(p), nil
}

func toolPageSize(out ToolInbox) int {
	var n byteCount
	if err := encodeToolJSON(&n, out); err != nil {
		return node.MaxInboxBytes + 1
	}
	return int(n) - 1
}

func budgetInbox(page []Entry, waiting, more int, levels []RoomLevel, local string) ToolInbox {
	out := ToolInboxOf(page, waiting, more, levels, local)
	out.Waited = len(page) == 0
	return out
}

func inboxForSizing(v node.InboxView, local string, compact bool) ToolInbox {
	out := budgetInbox(EntriesOf(v.Entries), node.Streams(v.Waiting), v.More, nil, local)
	out.MoreToYou, out.Older = v.MoreToYou, ToolOlder(v.Older)
	if compact && len(out.Messages) > 1 {
		out.CompactPreviews()
	}
	return out
}

func fitInbox(v node.InboxView, budget int, local string, compact bool) (int, int) {
	es := v.Entries
	if len(es) == 0 {
		return 0, 0
	}
	v.Entries = es[:1]
	kind := unreadPage
	if compact {
		kind = compactUnreadPage
	}
	return fitEntries(es, budget, local, inboxForSizing(v, local, compact), kind)
}

type pageKind int

const (
	unreadPage pageKind = iota
	compactUnreadPage
	threadPage
	historyPage
)

func (kind pageKind) index(i, count int) int {
	if kind == historyPage {
		return count - 1 - i
	}
	return i
}

func fitEntries(es []node.Entry, budget int, local string, page ToolInbox, kind pageKind) (int, int) {
	first := toolPageSize(page)
	if first > budget {
		return 0, first
	}
	if len(es) == 1 {
		return 1, 0
	}
	size := byteCount(first)
	enc := core.NewJSONEncoder(&size)
	start := page.Rooms[0]
	seen := map[string]string{start.Room: start.Label}
	var shown previews
	if kind != unreadPage {
		shown = make(previews)
		shown.keepFirst(&page.Messages[0])
	}
	var x ToolEntry
	for i := 1; i < len(es); i++ {
		e := &es[kind.index(i, len(es))]
		x = toolEntry(EntryOf(*e))
		if shown != nil {

			shown.keepFirst(&x)
		}
		if label, ok := seen[e.Room]; !ok || kind == historyPage && label != x.Room {

			if ok {
				var old byteCount
				if err := encodeToolJSON(&old, toolRoom(e.Room, label, local)); err != nil {
					return i, 0
				}
				size -= old
			}
			seen[e.Room] = x.Room
			room := toolRoom(e.Room, x.Room, local)
			if err := enc.Encode(&room); err != nil {
				return i, 0
			}
		}
		if err := enc.Encode(&x); err != nil {
			return i, 0
		}
		if int(size) > budget {
			if i == len(es)-1 && page.Note != "" {

				page.Note = ""
				delta := first - toolPageSize(page)
				if int(size)-delta <= budget {
					return len(es), 0
				}
			}
			return i, 0
		}
	}
	return len(es), 0
}
