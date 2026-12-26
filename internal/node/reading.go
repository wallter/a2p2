package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

const (
	EntryMessage   = "message"
	EntryWithdrawn = "withdrawn"
	EntryReplaced  = "replaced"
	EntryExpired   = "expired"
	EntryVoided    = "voided"
)

const (
	ParentHere      = "here"
	ParentMissing   = "missing"
	ParentExpired   = "expired"
	ParentWithdrawn = "withdrawn"
)

type Entry struct {
	Key string

	Version string

	Edited bool
	Kind   string

	ID     string
	Record string
	Room   string

	RoomLabel string
	From      string
	FromNode  string

	ChangedBy string

	Here     bool
	IDShared bool
	ToIDs    []string

	// ToYou: this unread entry names the agent that reads it.
	ToYou bool

	// OnlyYou: it names nobody else, so an answer is this agent's alone to give.
	OnlyYou bool

	AuthorRemoved bool
	To            []core.Addressee

	AskHandled  bool
	Parent      string
	Thread      string
	ParentState string

	ParentLine string

	IDsFull bool

	Late    bool
	Created time.Time
	Text    string

	TextCut int

	// Completes, in a view that is no inbox page, is the key of the unread entry
	// whose text a page cut and this one gives whole. The reader reports it with
	// seen once it has the text.
	Completes string
	Choices   []string

	// Asked, in the person's mail: it came by ask_human.
	Asked bool

	Skipped bool
	Epoch   string
	Seq     int64

	Files        []EntryFile
	FilesPending bool
	FilesNote    string

	Request       string
	RequestState  string
	RequestReason string

	gen int64
}

type Wait struct {
	Room   string
	Author string
	Epoch  string
	Have   int64
	Known  int64
	Since  time.Time
	Reason string
	At     string
}

func Streams(ws []Wait) int {
	type stream struct{ room, author, epoch string }
	seen := map[stream]bool{}
	for _, w := range ws {
		seen[stream{w.Room, w.Author, w.Epoch}] = true
	}
	return len(seen)
}

const (
	WaitText = "text"
	WaitLink = "link"
	WaitGap  = "gap"
)

type InboxView struct {
	expiry  inboxExpiry
	Entries []Entry
	Waiting []Wait

	More int

	// MoreToYou is how many of More are for the agent itself.
	MoreToYou int

	// Older is how many room-wide posts whose time ended unread this read moved
	// the agent's cursors past.
	Older int

	Earlier int

	EarlierRooms []EarlierRoom

	// Questions is how many questions still wait for the person, for a read of
	// the person: those it lists and those listed before.
	Questions int

	// LeftOut is how much mail the agent's levels keep out, for an empty read.
	LeftOut int

	allGone bool // what the page held was settled before it was shown
	levels  map[string]string
}

type EarlierRoom struct {
	Label  string
	Select string
	Count  int
}

const (
	SeenNotShown       = "not_shown"
	SeenAlready        = "already_seen" // this version, or a newer one
	SeenVersionChanged = "version_changed"
	SeenCut            = "cut"       // the page gave only the start of the text
	SeenAmbiguous      = "ambiguous" // a short key or version that several share
	SeenWaits          = "waits"     // a question to the person: read, and open until it is answered
)

type SeenResult struct {
	Key       string
	Version   string
	Confirmed bool
	Reason    string
	Full      []string // with SeenAmbiguous: those that start so
}

func mailFor(e Entry, self, agent string) bool {
	if len(e.To) == 0 {
		return e.FromNode != self || e.From != core.AgentID(agent, self)
	}
	return slices.Contains(e.To, core.Addressee{Node: self, Agent: agent})
}
