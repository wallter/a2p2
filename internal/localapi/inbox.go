package localapi

import (
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type (
	// InboxReq asks for a page of unread mail. as_sent measures max_bytes on the
	// response and its text rendering, not on a tool result.
	InboxReq struct {
		Agent string   `json:"agent"`
		Room  string   `json:"room,omitempty"`
		Rooms []string `json:"rooms,omitzero"`
		From  []string `json:"from,omitempty"`
		First []string `json:"first,omitempty"`

		Limit           int  `json:"limit,omitempty"`
		MaxBytes        int  `json:"max_bytes,omitempty"`
		Ceiling         int  `json:"ceiling,omitempty"`
		CompactPreviews bool `json:"compact_previews,omitempty"`
		AsSent          bool `json:"as_sent,omitempty"`

		WaitMS int64 `json:"wait_ms,omitempty"`

		// Older: the caller shows its reader how many room-wide posts lapsed
		// unread (InboxResp.Older), so the daemon need not say it again.
		Older bool `json:"older,omitempty"`

		// Listen says which listener a waiting call belongs to. Without it the
		// daemon takes each call for a listener of its own.
		Listen *ListenReq `json:"listen,omitempty"`
	}

	// MailReq waits for mail (node.WaitOpts).
	MailReq struct {
		InboxReq
		SettleMS int64 `json:"settle_ms,omitempty"`
		Confirm  bool  `json:"confirm,omitempty"`
		Signal   bool  `json:"signal,omitempty"`
		Hook     bool  `json:"hook,omitempty"`
		// Session is the ID of the harness session that waits, as in Session.ID.
		Session string `json:"session,omitempty"`
	}

	ListenReq struct {
		Kind  string    `json:"kind"` // node.ListenWait and the others
		Since time.Time `json:"since"`
		Again bool      `json:"again,omitempty"`
		Until time.Time `json:"until,omitzero"` // when its own time is up
	}

	Wait struct{}

	InboxResp struct {
		Entries []Entry `json:"entries"`
		Waiting []Wait  `json:"waiting"`

		// Clock says whose messages wait for their date; waiting leaves them out.
		Clock []string `json:"clock,omitempty"`

		More      int `json:"more,omitempty"`
		MoreToYou int `json:"more_to_you,omitempty"` // how many of more are for the reader itself
		Older     int `json:"older,omitempty"`       // room-wide posts that expired unread since the last read (D201)

		// Questions, for the person, is how many questions still wait for an answer:
		// those listed here and those that an earlier read listed.
		Questions int `json:"questions,omitempty"`

		// LeftOut is how much mail levels keep out, for an empty read.
		LeftOut int `json:"left_out,omitempty"`

		Earlier      int           `json:"earlier,omitempty"`
		EarlierRooms []EarlierRoom `json:"earlier_rooms,omitempty"`
	}

	// MailResp is what a wait found. unread is all of it, entries its page or, for
	// a signal, signal its ids. All are empty when the time was up. The caller
	// reports what it printed.
	MailResp struct {
		InboxResp
		Unread   int         `json:"unread"`
		ToYou    int         `json:"to_you,omitempty"`
		Signal   []SeenEntry `json:"signal,omitempty"`
		Replaced bool        `json:"replaced,omitempty"`
		NoWake   int         `json:"no_wake,omitempty"` // unread, but it does not end a wait
	}

	ReportedReq struct {
		Agent   string      `json:"agent"`
		Entries []SeenEntry `json:"entries"`
		Signal  bool        `json:"signal,omitempty"`  // only signalled, no text shown
		Failed  string      `json:"failed,omitempty"`  // with signal: why no wake was accepted; goes to the log
		Session string      `json:"session,omitempty"` // of the wait
	}

	EarlierRoom struct {
		Label  string `json:"label"`
		Select string `json:"select"`
		Count  int    `json:"count"`
	}

	ThreadReq struct {
		Agent    string `json:"agent"`
		ID       string `json:"id"`
		After    string `json:"after,omitempty"`
		MaxBytes int    `json:"max_bytes,omitempty"`
		// Before, Soft and Ends are those of ViewReq (feature thread_ends).
		Before string `json:"before,omitempty"`
		Soft   bool   `json:"soft,omitempty"`
		Ends   bool   `json:"ends,omitempty"`
	}

	SeenReq struct {
		Agent   string      `json:"agent"`
		Entries []SeenEntry `json:"entries"`
		// Cut is for a reader that has no way to get the rest of a text that a
		// page cut: the start then counts as the whole.
		Cut bool `json:"cut,omitempty"`
	}

	SeenResult struct {
		Key    string `json:"key"`
		OK     bool   `json:"ok"`
		Reason string `json:"reason,omitempty"`
		// Full goes with the reason ambiguous: the ids or versions that start so.
		Full []string `json:"full,omitempty"`
	}

	SeenResp struct {
		Results []SeenResult `json:"results"`
	}

	AckReq struct {
		Agent string `json:"agent"`
		ID    string `json:"id"`
	}

	AckResp struct {
		Handled string `json:"handled"`
		Already bool   `json:"already,omitempty"`
	}

	HistoryReq struct {
		Room    string `json:"room,omitempty"`
		Before  string `json:"before,omitempty"`
		Limit   int    `json:"limit,omitempty"`
		Agent   string `json:"agent,omitempty"`
		Skipped bool   `json:"skipped,omitempty"`
		Match   string `json:"match,omitempty"`
		// From and MaxBytes mean what they mean for inbox.
		From     []string `json:"from,omitempty"`
		MaxBytes int      `json:"max_bytes,omitempty"`
	}
)

// SeenEntries lists what a reader of the page has read: all but a message
// whose text was cut, which stays unread until a read gives it whole.
func (p *InboxResp) SeenEntries() []SeenEntry {
	page := make([]SeenEntry, 0, len(p.Entries))
	for i := range p.Entries {
		if e := &p.Entries[i]; e.TextCut == 0 {
			page = append(page, SeenEntry{Key: e.Key, Version: e.Version})
		}
	}
	return page
}

func earlierRoomsOf(rs []node.EarlierRoom) []EarlierRoom {
	if rs == nil {
		return nil
	}
	out := make([]EarlierRoom, 0, len(rs))
	for _, r := range rs {
		out = append(out, EarlierRoom{Label: r.Label, Select: r.Select, Count: r.Count})
	}
	return out
}

// MailOf splits what waits for the person into questions and into messages that
// ask nothing, which the page lists under "For you".
func MailOf(waiting []node.Entry) (questions, replies []Entry) {
	var asked, told []node.Entry
	for _, e := range waiting {
		if node.Asks(e) {
			asked = append(asked, e)
		} else {
			told = append(told, e)
		}
	}
	return EntriesOf(asked), EntriesOf(told)
}
