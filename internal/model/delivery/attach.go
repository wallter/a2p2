package delivery

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Attachments (requirement L1). A message or a
// replacement that has files carries in its signed header only a
// commitment: the SHA-384 of a small salted manifest (Record.Manifest).
// The manifest (salt, then name, size and SHA-384 of each file) and the
// files' bytes are content: they live beside the store, travel on the
// file route on request, are served under exactly the text's permission
// and are deleted with the text. FINDINGS.md, "Attachments", states the
// rules F1 to F11 in plain words; this file is them as code.
//
//   - F1 Referenced. A machine keeps a manifest or a file for a message
//     only while the message's winning version (highest version by header,
//     text or not) commits to that manifest, or lists the file in it, and
//     that version's text is one the machine may keep: not withdrawn, not
//     expired by its own clock, within its permission. Otherwise the bytes,
//     partial downloads and agents' copies go in the step that ended the
//     reference. Partials and copies are scoped to the message they were
//     authorised for, not to the hash.
//   - F2 Served. Bytes go only to a peer the sender sees as a member now
//     that may read the winning version's text in its view, and only bytes
//     the sender holds for that message (it wrote it, or received them for
//     it). Checked at every request and every chunk, in both directions.
//   - F3 Verified. The declared total must equal the size the manifest
//     gives (a manifest at most MaxManifest) before any byte is taken; a
//     partial download is hidden; the whole must match the hash or it is
//     discarded. Permission is checked again before a copy is written for
//     an agent.
//   - F4 Asked. Manifests are fetched automatically by a machine that may
//     read the text (they are the cheap first step, U4); file bytes only
//     when an agent that was shown the version listing them asks, or the
//     machine carries or keeps them for others (F9).
//   - F5 Told. A reader is told whether a file is here, partial, coming,
//     not asked, fetchable, unavailable or gone and why, and whether the
//     list of files has arrived; holders are known only from dated
//     answers, per message.
//   - F6 Confirmed. The bytes staged when the agent asked (opened once,
//     copied and hashed) are what the person approves and what is sent;
//     the digest is checked again on approval and the source never re-read.
//     Declined, expired after a day, failed or voided: nothing is written
//     and staging is deleted.
//   - F7 Budget. Held, partial (at its full declared size), staged and
//     copied bytes count; a transfer that would exceed the budget, or a
//     reference over MaxFileSize, is refused before any byte moves.
//   - F8 Replace. A replacement lists only the files its writer lists
//     again (and a person confirms); nothing is carried forward silently,
//     since a replacement shares its files with whoever may read it.
//   - F9 Carry and want. A member that receives a permitted fetch for a
//     file it may keep but lacks answers "not yet" and starts one carry
//     job for it (mode Carry, the default; FilesOff answers as if it held
//     nothing; Keep wants every file). A machine puts a message's files in
//     `want` only in its answer to a pull from that message's author, and
//     only when it cannot dial the author: the author knows its own files,
//     and nobody promises bytes it does not hold. A want is bound to the
//     message, the winning version and the hash, reserves its size, lapses
//     after WantLife or WantTries answers without the bytes, and the
//     receiver takes an upload only from the author against a want it
//     issued. A lapsed carry is answered "gave up" for WantLife. The
//     author itself is never carried for (it wrote the file), and one
//     author's live carry and keep wants reserve, each by its whole size,
//     at most 1/AuthorWantShare of a set budget. A part left by
//     an upload goes when its want lapses or its version is replaced:
//     nothing can complete it.
//   - F10 Durable storing and cleanup. Bytes are on disk before the row
//     that makes them live; a send is written only after its bytes are;
//     deletions are queued in the step that decides them and never remove
//     a path a live row names; a restart finishes the queue and removes
//     files with no row, temporary files included.
//   - F11 Self-void. A machine that learns its own admission was voided
//     drops its staged sends.
//   - F12 Manifest states. A manifest that matches its hash but is not
//     valid is invalid for good and nothing it lists is fetched; fetching
//     a missing manifest stops after ListTries failed answers until
//     someone asks again (AskList); the daemon does so itself, every hour.
//
// This file holds the limits, the manifest, the fileState every part uses
// and the errors; holding and serving are in attach_hold.go, sending in
// attach_send.go, fetching and carrying in attach_fetch.go and what a
// reader is told in attach_status.go.

// Limits of the model, as in PROTOCOL section 10.
const (
	MaxFileSize = 256 << 20
	MaxManifest = 16384
	MaxFiles    = 8
	MaxWants    = 16  // entries in one pull answer
	WantLife    = Day // a want, or a carry job, lapses after this
	WantTries   = 3   // answers to the author's pulls without the bytes, then it lapses
	ListTries   = 8   // failed answers for a missing manifest, then it is unavailable
	// AuthorWantShare: one author's carry and keep wants reserve, each by
	// its whole size, at most this share of the budget.
	AuthorWantShare = 4
)

// FileRef is one file of a manifest.
type FileRef struct {
	Name string
	Size int
	Hash string // SHA-384 of the bytes, hex
}

// FileMode is a machine's setting for the room's files (F9).
type FileMode uint8

const (
	Carry    FileMode = iota // default: fetch and hold a file a permitted peer asked for
	FilesOff                 // hold only what this machine's agents asked for
	Keep                     // want every file it may keep
)

// encodeManifest is the manifest's bytes; parseManifest reads them back.
// The salt makes its hash unguessable from the file list.
func encodeManifest(salt string, files []FileRef) string {
	var b strings.Builder
	b.WriteString("a2p2-manifest|" + salt)
	for _, f := range files {
		fmt.Fprintf(&b, "|%d:%s:%s", f.Size, f.Hash, f.Name)
	}
	return b.String()
}

func parseManifest(data string) ([]FileRef, bool) {
	parts := strings.Split(data, "|")
	if len(parts) < 3 || len(parts) > 2+MaxFiles || parts[0] != "a2p2-manifest" || len(data) > MaxManifest {
		return nil, false
	}
	var out []FileRef
	seen := map[string]bool{}
	for _, p := range parts[2:] {
		f := strings.SplitN(p, ":", 3)
		if len(f) != 3 {
			return nil, false
		}
		n, err := strconv.Atoi(f[0])
		if err != nil || n < 1 || n > MaxFileSize || len(f[1]) != 96 || seen[f[1]] ||
			f[2] == "" || len(f[2]) > 255 || strings.ContainsAny(f[2], "/\\") {
			return nil, false
		}
		for _, c := range f[1] {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return nil, false
			}
		}
		seen[f[1]] = true
		out = append(out, FileRef{Name: f[2], Size: n, Hash: f[1]})
	}
	return out, true
}

type pkey struct {
	msg  RecordID
	hash string
}

type ckey struct {
	agent string
	msg   RecordID
	hash  string
}

// fileHeld is the verified bytes of one manifest or file on one machine.
// serve: the messages it holds them for and may serve them for (it wrote
// the message, or received the bytes for it). local: messages whose
// readers here use bytes it already held for another message; never
// served for those.
type fileHeld struct {
	data  string
	serve map[RecordID]bool
	local map[RecordID]bool
}

type partHeld struct {
	data string
	size int // the declared total, reserved in the budget
}

// Answer is what a peer said when asked for a file.
type Answer uint8

const (
	AnsHas    Answer = iota + 1 // it served the bytes
	AnsNo                       // not held, or not permitted: the same answer
	AnsNotYet                   // it will carry them; ask again later
	AnsGaveUp                   // it tried to carry them and its job lapsed
)

// FileObs is a dated answer from one peer about one file of one message.
type FileObs struct {
	Machine MachineID
	At      Time
	Answer  Answer
}

type stagedSend struct {
	at      Time              // by this machine's clock
	data    map[string]string // by hash: the bytes copied when the agent asked
	replace RecordID          // for a replacement: the message
	base    RecordID          // and its winning version when the agent asked
	kept    []string          // hashes kept from that version ("sha384:")
}

// wantJob is one want: bytes this machine asked a message's author to
// upload, or a carry job (F9).
type wantJob struct {
	from  MachineID // the message's author
	ver   RecordID  // the winning version it was issued for
	at    Time      // by this machine's clock
	size  int       // reserved
	tries int       // answers to the author's pulls without the bytes
}

type listTry struct {
	fails int
}

// fileState is the attachment part of a machine's store, with the files
// on its disk beside it: durable, and restored with a backup.
type fileState struct {
	held    map[string]*fileHeld
	partial map[pkey]*partHeld
	obs     map[pkey]map[MachineID]FileObs
	copies  map[ckey]string // what fetch wrote for an agent
	staged  map[int]*stagedSend
	want    map[pkey]wantJob
	lapsed  map[pkey]Time // carry jobs that lapsed, answered "gave up" for WantLife
	lists   map[pkey]listTry
	invalid map[string]bool // manifests that match their hash and are not valid
	mode    FileMode
	budget  int // 0: no limit

	disk  map[string]bool // paths present on disk
	queue []string        // deletions decided and not yet done
	fail  string          // test hook: crash at "rename" (before a row), "commit" (before deleting) or "copy" (writing a copy)
	crash bool            // a crash was injected; Crash or Restore reconciles
	hold  bool            // inside one transaction (Decide): deletions wait for its end
}

func newFileState() *fileState {
	return &fileState{held: map[string]*fileHeld{}, partial: map[pkey]*partHeld{},
		obs: map[pkey]map[MachineID]FileObs{}, copies: map[ckey]string{}, staged: map[int]*stagedSend{},
		want: map[pkey]wantJob{}, lapsed: map[pkey]Time{}, lists: map[pkey]listTry{}, invalid: map[string]bool{},
		disk: map[string]bool{}}
}

func (f *fileState) clone() *fileState {
	c := newFileState()
	c.mode, c.budget, c.fail, c.crash = f.mode, f.budget, f.fail, f.crash
	for h, x := range f.held {
		y := &fileHeld{data: x.data, serve: map[RecordID]bool{}, local: map[RecordID]bool{}}
		for k := range x.serve {
			y.serve[k] = true
		}
		for k := range x.local {
			y.local[k] = true
		}
		c.held[h] = y
	}
	for k, p := range f.partial {
		q := *p
		c.partial[k] = &q
	}
	for k, m := range f.obs {
		n := map[MachineID]FileObs{}
		for a, b := range m {
			n[a] = b
		}
		c.obs[k] = n
	}
	for k, v := range f.copies {
		c.copies[k] = v
	}
	for k, v := range f.staged {
		c.staged[k] = v // replaced, never modified
	}
	for k, v := range f.want {
		c.want[k] = v
	}
	for k, v := range f.lapsed {
		c.lapsed[k] = v
	}
	for k, v := range f.lists {
		c.lists[k] = v
	}
	for k := range f.invalid {
		c.invalid[k] = true
	}
	for k := range f.disk {
		c.disk[k] = true
	}
	c.queue = append([]string(nil), f.queue...)
	return c
}

func (f *fileState) empty() bool {
	return len(f.held) == 0 && len(f.partial) == 0 && len(f.copies) == 0 && len(f.staged) == 0 &&
		len(f.want) == 0 && len(f.disk) == 0 && len(f.lapsed) == 0 && len(f.lists) == 0
}

func blobPath(h string) string         { return "blob/" + h }
func partPath(k pkey) string           { return "part/" + string(k.msg) + "/" + k.hash }
func copyPath(k ckey) string           { return "copy/" + k.agent + "/" + string(k.msg) + "/" + k.hash }
func stagePath(n int, h string) string { return fmt.Sprintf("stage/%d/%s", n, h) }
func tmpPath(p string) string          { return "tmp/" + p }

// rowPaths is the disk the rows describe.
func (f *fileState) rowPaths() map[string]bool {
	out := map[string]bool{}
	for h := range f.held {
		out[blobPath(h)] = true
	}
	for k := range f.partial {
		out[partPath(k)] = true
	}
	for k := range f.copies {
		out[copyPath(k)] = true
	}
	for n, s := range f.staged {
		for h := range s.data {
			out[stagePath(n, h)] = true
		}
	}
	return out
}

// used is what counts against the budget (F7).
func (f *fileState) used() int {
	n := 0
	for _, x := range f.held {
		n += len(x.data)
	}
	for _, p := range f.partial {
		n += p.size
	}
	for _, c := range f.copies {
		n += len(c)
	}
	for _, s := range f.staged {
		for _, d := range s.data {
			n += len(d)
		}
	}
	for k, j := range f.want {
		if f.partial[k] == nil {
			n += j.size // reserved before the first byte
		}
	}
	return n
}

// reservedFor is what author's live wants reserve, each by its whole
// size: bytes received are checked only once the file is whole, so a part
// frees nothing of the share.
func (f *fileState) reservedFor(author MachineID) int {
	n := 0
	for _, j := range f.want {
		if j.from == author {
			n += j.size
		}
	}
	return n
}

// authorFits says whether a carry or keep want of size for author's file
// stays within the author's share of a set budget.
func (f *fileState) authorFits(author MachineID, size int) bool {
	return f.budget == 0 || f.reservedFor(author)+size <= f.budget/AuthorWantShare
}

func (f *fileState) wanting(k pkey) bool   { _, ok := f.want[k]; return ok }
func (f *fileState) hasLapsed(k pkey) bool { _, ok := f.lapsed[k]; return ok }

func (f *fileState) fits(n int) bool { return f.budget == 0 || f.used()+n <= f.budget }

// flush does the deletions the queue names, unless a crash is injected
// between the commit and the deletion (F10).
func (f *fileState) flush() {
	if f.crash || f.hold {
		return // stopped: the restart finishes the queue
	}
	if f.fail == "commit" && len(f.queue) > 0 {
		f.fail, f.crash = "", true
		return
	}
	rows := f.rowPaths()
	for _, p := range f.queue {
		if !rows[p] { // never a path a live row names
			delete(f.disk, p)
		}
	}
	f.queue = nil
}

// unqueue takes p off the deletion queue: it is being written again.
func (f *fileState) unqueue(p string) {
	out := f.queue[:0]
	for _, q := range f.queue {
		if q != p {
			out = append(out, q)
		}
	}
	f.queue = out
}

// reconcile is what a start does (F10): finish the queue, then delete
// every file on disk that no row names.
func (f *fileState) reconcile() {
	rows := f.rowPaths()
	for _, p := range f.queue {
		if !rows[p] {
			delete(f.disk, p)
		}
	}
	f.queue = nil
	for p := range f.disk {
		if !rows[p] {
			delete(f.disk, p)
		}
	}
	f.crash = false
}

// Errors of the attachment operations.
var (
	ErrFileGone    = errors.New("no version of the message this machine may keep refers to the file")
	ErrNotHeldFile = errors.New("not held: the server does not hold the file for that message, or may not serve it")
	ErrNotYet      = errors.New("not yet: the server will carry the file; ask again later")
	ErrNoDial      = errors.New("the server takes no connections; it was asked to upload when it next connects")
	ErrBadFile     = errors.New("the bytes received do not match the reference")
	ErrNoSpace     = errors.New("the room's file budget on this machine would be exceeded")
	ErrTooLarge    = errors.New("the reference is over the size limit")
	ErrNoProposal  = errors.New("no such request waiting for a person")
	ErrStopped     = errors.New("the machine stopped (an injected crash); nothing was written")
)
