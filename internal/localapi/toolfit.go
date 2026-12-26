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

func budgetInbox(page []Entry, waiting, more int) ToolInbox {
	out := ToolInboxOf(page, waiting, more)
	out.Waited = len(page) == 0
	return out
}

func inboxForSizing(v node.InboxView, compact bool) ToolInbox {
	out := budgetInbox(EntriesOf(v.Entries), node.Streams(v.Waiting), v.More)
	out.MoreToYou, out.Older = v.MoreToYou, ToolOlder(v.Older)
	if compact && len(out.Messages) > 1 {
		out.CompactPreviews()
	}
	return out
}

func fitInbox(v node.InboxView, budget int, compact bool) (int, int) {
	es := v.Entries
	if len(es) == 0 {
		return 0, 0
	}
	v.Entries = es[:1]
	kind := unreadPage
	if compact {
		kind = compactUnreadPage
	}
	return fitEntries(es, budget, inboxForSizing(v, compact), kind)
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

func fitEntries(es []node.Entry, budget int, page ToolInbox, kind pageKind) (int, int) {
	first := toolPageSize(page)
	if first > budget {
		return 0, first
	}
	if len(es) == 1 {
		return 1, 0
	}
	size := byteCount(first)
	enc := core.NewJSONEncoder(&size)
	var shown previews
	if kind != unreadPage {
		shown = make(previews)
		shown.keepFirst(&page.Messages[0])
	}
	var x ToolEntry
	for i := 1; i < len(es); i++ {
		x = toolEntry(EntryOf(es[kind.index(i, len(es))]))
		if shown != nil {
			shown.keepFirst(&x)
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
