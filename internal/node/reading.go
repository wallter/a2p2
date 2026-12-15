package node

// Reading records [R7]: the inbox walk from each agent's cursors, Seen, and
// the thread and branch views. The rules are those of
// internal/model/delivery/inbox.go, over the store's records; the
// differential test in differential_test.go holds the two together.
//
// Expiry at read time [R6]: a read treats text as expired when its durable
// mark says so or when this machine's clock is at or past created + 30
// days. A read never writes; when it finds text expired only by the clock
// it sets PruneDue, and Prune then makes the mark durable: the daemon runs
// it at start, hourly and when PruneDue is set, and every write and Seen
// runs it first when it is due. Text shown as expired therefore stays
// expired when the clock is set back, unless the clock goes back before
// any of those runs (at most the daemon's prune interval).
//
// This file holds the vocabulary of what a read shows — Entry, Wait,
// InboxView and SeenResult — and mayHandle; Inbox and Seen, the thread
// views and the agent's reading state are in the reading_*.go files,
// named for what they read.

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// Entry kinds, as the local API shows them (PROTOCOL section 7).
const (
	EntryMessage   = "message"   // a message, with its current text
	EntryWithdrawn = "withdrawn" // a message you were shown was withdrawn
	EntryReplaced  = "replaced"  // a message you were shown has new text
	EntryExpired   = "expired"   // a message for you expired before you were shown it
	EntryVoided    = "voided"    // a message you were shown is gone: its author's admission never counted
)

// Parent states of a reply (PROTOCOL section 7).
const (
	ParentHere      = "here"
	ParentMissing   = "missing" // not held, or its text not here
	ParentExpired   = "expired"
	ParentWithdrawn = "withdrawn"
)

// Entry is one item an agent is shown.
type Entry struct {
	// Key is what Seen confirms, with Version.
	Key string
	// Version is the record whose text is shown (the message or a
	// replace); empty for notices without text.
	Version string
	// Edited, in a message entry or a replaced notice: the text shown is
	// its author's replacement, not the text first sent (Version is not
	// ID). In an expired entry: the message was replaced, and the newest
	// text held expired here, so no earlier text is shown as current.
	Edited bool
	Kind   string
	// ID is the message concerned; Record is the record at this position
	// (the same for a message; the withdraw or replace for a notice).
	ID     string
	Record string
	Room   string
	// RoomLabel is the room's label (filled in by Surface).
	RoomLabel string
	From      string // agent id, label@short node (the full key when shared)
	FromNode  string
	// ChangedBy: the agent of the author's machine that wrote the
	// replacement shown, or the replace or withdraw of a notice, when it
	// is not From's agent; written like From.
	ChangedBy string
	// Here: the author is this machine, by the full key (filled in by
	// Surface). IDShared: the author's or an addressee's short id is
	// another known machine's too, so it is written in full (From, ToIDs).
	Here     bool
	IDShared bool
	ToIDs    []string // with IDShared: the addressees as shown
	// AuthorRemoved: the author is not a member of the room now, in this
	// machine's view [RM1]. Always false in a room without a log.
	AuthorRemoved bool
	To            []core.Addressee
	// AskHandled: the message asked for handled reports.
	AskHandled  bool
	Parent      string
	Thread      string
	ParentState string // empty when there is no parent
	// ParentLine: the start of the parent's text as a reader here is shown
	// it (its newest text, cut to a few words), when ParentState is here
	// and the text is held; text names the message a reply answers.
	ParentLine string
	// IDsFull: the short id of ID, Parent or Thread is another message's
	// here too, so text shows this entry's ids in full (ShortID).
	IDsFull bool
	// Late: the agent already confirmed a record of this author that this
	// one does not follow in the author's history (a restored author that
	// wrote before catching up).
	Late    bool
	Created time.Time
	Text    string
	// TextCut, set by an inbox page (InboxOpts.page): Text is cut to fit
	// the page's budget, and this many bytes of its rendering were left
	// out (D70).
	TextCut int
	Choices []string
	// Skipped: in a history page read by an agent, the agent's level kept
	// this message out of its inbox and it has not confirmed it.
	Skipped bool
	Epoch   string
	Seq     int64
	// Files are the files the version shown lists, with what this machine
	// holds of each; FilesPending: the version has files whose list has
	// not arrived; FilesNote: why the list will not come (PROTOCOL 10.2).
	Files        []EntryFile
	FilesPending bool
	FilesNote    string
	// Request, RequestState and RequestReason, in an entry of kind
	// request: the send with files asked for, sent or declined, and why.
	Request       string
	RequestState  string
	RequestReason string
	// gen is the generation of Room the read that built the entry saw
	// (0: not known), so Showed writes no receipt into a later one.
	gen int64
}

// Wait is a stream the inbox cannot pass yet (PROTOCOL Wait).
type Wait struct {
	Room   string
	Author string
	Epoch  string
	Have   int64 // positions held
	Known  int64 // highest position known of
	Since  time.Time
	Reason string // "text", "link" or "gap"
	At     string // for "text": the record whose text is missing
}

// Streams is how many streams ws waits on: one stream can wait both for a
// record's text and for a gap behind it, and counts once.
func Streams(ws []Wait) int {
	type stream struct{ room, author, epoch string }
	seen := map[stream]bool{}
	for _, w := range ws {
		seen[stream{w.Room, w.Author, w.Epoch}] = true
	}
	return len(seen)
}

// Wait reasons.
const (
	WaitText = "text"
	WaitLink = "link"
	WaitGap  = "gap"
)

// InboxView is what Inbox returns.
type InboxView struct {
	expiry  inboxExpiry
	Entries []Entry
	Waiting []Wait
	// More (Surface.Inbox): the entries the inbox holds now that this
	// read left out, by its limit or its byte budget. They stay unread,
	// with no receipt.
	More int
	// Earlier (Surface.Inbox): the messages the room held before a label
	// registered a few minutes ago, at most MaxEarlier a room, when its
	// inbox is empty; 0 otherwise.
	Earlier int
	// EarlierRooms (Surface.Inbox): with every room read, where Earlier
	// is: the rooms holding earlier messages, most first, at most
	// maxEarlierRooms, each with its label as shown. Empty for a read
	// scoped to a room, whose caller knows the room.
	EarlierRooms []EarlierRoom
	// LevelsSet (InboxOpts.Level): the rooms whose level the read set,
	// with that level.
	LevelsSet []RoomLevel
	// ThreadNew (InboxOpts.Thread): the watched thread holds a message that
	// is new to the watch.
	ThreadNew bool
	// ThreadHead (InboxOpts.Thread): the baseline "new" is measured from,
	// fixed when the first call began: a message id, or ThreadNone.
	ThreadHead string
	// OtherNew (InboxOpts.Thread): unread mail that arrived after the wait
	// began passes the filters; Entries then holds all the other unread
	// mail, old included. OtherHead is the start point, as ThreadHead is.
	OtherNew  bool
	OtherHead string
	// ThreadEntries (InboxOpts.Thread): the thread view as of the answer.
	ThreadEntries []Entry
	// Newest (InboxOpts.Mark): the newest message reported, its text cut to
	// its first line; a marked read has no entries.
	Newest *Entry
	// Unread (InboxOpts.Mark): how many messages the wait reports.
	Unread int
	// Mark (InboxOpts.Mark): the token that commits this report (Surface.CommitMark).
	Mark string
	// Batch identifies the matching unread versions in a positive signal (D129).
	Batch string
	// Overlap means a previously reported version is still among the matches.
	Overlap bool
	// levels is the agent's reading level in each room the look read
	// (what wakes a waiting Inbox: touchWrite).
	levels map[string]string
}

// EarlierRoom is one room's count of a new label's earlier messages, with
// the room's label as shown (InboxView.EarlierRooms) and Select, what a
// command names the room by: the label when it is plain (letters, digits,
// '.', '_', '-', so a shell keeps it one word) and names this room alone,
// else the room's id. A label is chosen by a room's creator, on any
// machine; the id is not.
type EarlierRoom struct {
	Label  string
	Select string
	Count  int
}

// Why Seen refused one confirmation.
const (
	SeenNotShown       = "not_shown"       // no inbox listing showed this key and version, or Inbox would not show it now
	SeenVersionChanged = "version_changed" // it would, with other text: confirm what Inbox shows now
)

// SeenResult is the outcome for one confirmation given to Seen.
type SeenResult struct {
	Key       string
	Version   string
	Confirmed bool
	Reason    string // when not confirmed
}

// mayHandle is store.CanHandle over an entry: agent is an addressee, or
// the entry is a room-wide post by another that asked for handled reports.
func mayHandle(e Entry, self, agent string) bool {
	if len(e.To) == 0 {
		return e.AskHandled && !(e.FromNode == self && e.From == core.AgentID(agent, self))
	}
	return slices.Contains(e.To, core.Addressee{Node: self, Agent: agent})
}
