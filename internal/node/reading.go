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
	Choices []string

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

	Earlier int

	EarlierRooms []EarlierRoom

	LevelsSet []RoomLevel

	Filtered []RoomLevel

	ThreadNew bool

	ThreadHead string

	OtherNew  bool
	OtherHead string

	ThreadEntries []Entry

	Newest *Entry

	Unread int

	Mark string

	Oldest time.Time

	Batch string

	Overlap bool

	levels map[string]string
}

type EarlierRoom struct {
	Label  string
	Select string
	Count  int
}

const (
	SeenNotShown       = "not_shown"
	SeenVersionChanged = "version_changed"
)

type SeenResult struct {
	Key       string
	Version   string
	Confirmed bool
	Reason    string
}

func mayHandle(e Entry, self, agent string) bool {
	if len(e.To) == 0 {
		return e.AskHandled && !(e.FromNode == self && e.From == core.AgentID(agent, self))
	}
	return slices.Contains(e.To, core.Addressee{Node: self, Agent: agent})
}
