package store

// The reference rule [F1] over the rows, the staging expiry and failure of
// [F6] and [F8], and self-void [F11]: SweepFiles decides, in one
// transaction, which bytes, parts, copies, wants, list states and answers
// a room may keep, drops the rest and queues their paths. This file
// holds the reference rule over the rows and the sweep's entry points;
// the transaction is in files_sweep_tx.go, the send's draft in
// files_staging.go and the Reader's file records in files_read.go.

import (
	"context"
	"database/sql"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/core"
)

func isLetter(r rune) bool { return unicode.IsLetter(r) }

func lastRune(s string) (rune, int) { return utf8.DecodeLastRuneInString(s) }

// FileVersion is one version of a message as the file rules see it.
type FileVersion struct {
	ID       string
	Version  int64
	Manifest string // the header's files, or ""
	Keep     bool   // its text is one this machine may keep: not withdrawn, not expired by this clock, permitted
	ListOK   bool   // its manifest is here and valid
	Items    []core.FileRef
}

// MessageFiles is what the file rules need of one message: its author,
// whether it is gone (not held, not a message, withdrawn, or its author's
// admission voided), the winning version by header, and the other
// versions that count.
type MessageFiles struct {
	Msg      string
	Author   string
	Gone     bool
	Winner   *FileVersion
	Versions []*FileVersion
}

// newerVersion: the higher version wins, then the higher id.
func newerVersion(a, b *FileVersion) bool {
	if a.Version != b.Version {
		return a.Version > b.Version
	}
	return a.ID > b.ID
}

// MessageFiles reads what the file rules need of message msg of room, as
// this machine (self) holds it at now.
func (rd *Reader) MessageFiles(room, msg, self string, now time.Time) (*MessageFiles, error) {
	return messageFiles(rd.tx, room, msg, self, now, false)
}

// messageFiles is MessageFiles; aside leaves out the member cache (a room
// set aside: its membership is not known), so only the records decide.
func messageFiles(tx *sql.Tx, room, msg, self string, now time.Time, aside bool) (*MessageFiles, error) {
	rd := &Reader{tx: tx}
	mf := &MessageFiles{Msg: msg}
	h, ok, err := rd.Record(room, msg)
	if err != nil {
		return nil, err
	}
	if !ok || h.Record.Fields().Kind != core.KindMessage {
		mf.Gone = true
		return mf, nil
	}
	// A withdrawn message is gone, and keeps its author: the agent that
	// sent it is answered gone, not not_shown (files_fetch.go, shownAny).
	mf.Author = h.Record.Author()
	if h.Reason == ReasonWithdrawn {
		mf.Gone = true
		return mf, nil
	}
	hidden := false
	if !aside {
		if hidden, err = authorHidden(tx, room, mf.Author, self); err != nil {
			return nil, err
		}
	}
	if hidden {
		mf.Gone = true
		return mf, nil
	}
	hs := []Held{h}
	reps, err := rd.query(`WHERE room = ? AND ref = ? AND kind = 'replace' AND author = ?`, room, msg, mf.Author)
	if err != nil {
		return nil, err
	}
	for _, r := range reps {
		if r.Reason != ReasonWithdrawn {
			hs = append(hs, r)
		}
	}
	for _, x := range hs {
		f := x.Record.Fields()
		v := &FileVersion{ID: x.Record.ID(), Manifest: f.Files,
			Keep: (x.Reason == ReasonLive || x.Reason == ReasonMissing) && !TextExpired(f.Created, now)}
		if f.Kind == core.KindReplace {
			v.Version = f.Version
		}
		if v.Manifest != "" {
			if _, v.ListOK, err = rd.FileSet(room, v.ID); err != nil {
				return nil, err
			}
			if v.ListOK {
				if v.Items, err = rd.FileItems(room, v.ID); err != nil {
					return nil, err
				}
			}
		}
		mf.Versions = append(mf.Versions, v)
		if mf.Winner == nil || newerVersion(v, mf.Winner) {
			mf.Winner = v
		}
	}
	return mf, nil
}

// authorHidden is the reading rule's hidden author (node roomView.hidden):
// the room has a member cache and author, not this machine, is not in its
// Admitted set (a voided admission).
func authorHidden(tx *sql.Tx, room, author, self string) (bool, error) {
	if author == self {
		return false, nil
	}
	var all, adm int
	err := tx.QueryRow(`SELECT count(*), coalesce(sum(CASE WHEN node = ? AND admitted THEN 1 ELSE 0 END), 0)
		FROM room_members WHERE room = ?`, author, room).Scan(&all, &adm)
	return all > 0 && adm == 0, err
}

// selfVoided: this machine is in the member cache of room as not admitted.
func selfVoided(tx *sql.Tx, room, self string) (bool, error) {
	var all, adm int
	err := tx.QueryRow(`SELECT count(*), coalesce(sum(CASE WHEN node = ? AND admitted THEN 1 ELSE 0 END), 0)
		FROM room_members WHERE room = ?`, self, room).Scan(&all, &adm)
	return all > 0 && adm == 0, err
}

// Listed is whether the winning version commits to sha as its manifest or
// lists it in a verified manifest, and its text is one to keep: what
// serving, fetching and carrying require. It returns the file (a
// manifest's Size is 0) and whether sha is the manifest.
func (mf *MessageFiles) Listed(sha string) (core.FileRef, bool, bool) {
	v := mf.Winner
	if mf.Gone || v == nil || !v.Keep || v.Manifest == "" {
		return core.FileRef{}, false, false
	}
	if sha == v.Manifest {
		return core.FileRef{SHA384: sha}, true, true
	}
	for _, f := range v.Items {
		if f.SHA384 == sha {
			return f, false, true
		}
	}
	return core.FileRef{}, false, false
}

// earlierLists: a version other than the winner, whose text may still be
// kept, commits to sha as its manifest or lists it (the bound on keeping
// bytes while the winner's manifest is pending).
func (mf *MessageFiles) earlierLists(sha string) bool {
	for _, e := range mf.Versions {
		if e == mf.Winner || !e.Keep || e.Manifest == "" {
			continue
		}
		if e.Manifest == sha {
			return true
		}
		for _, f := range e.Items {
			if f.SHA384 == sha {
				return true
			}
		}
	}
	return false
}

// Referenced is F1: whether this machine may keep sha for the message.
// While the winning version's list is not here, what is held for the
// message stays, unserved (Listed says no), as long as an earlier version
// that lists it may be kept. heldAny says whether something is held,
// partial or copied for the message and sha.
func (mf *MessageFiles) Referenced(sha string, heldAny bool) bool {
	if _, _, ok := mf.Listed(sha); ok {
		return true
	}
	v := mf.Winner
	if mf.Gone || v == nil || !v.Keep || v.Manifest == "" || v.ListOK {
		return false
	}
	return heldAny && mf.earlierLists(sha)
}

// Reasons a staged send ended without a person approving it.
const (
	ReasonSendExpired  = "expired: nobody confirmed it within a day"
	ReasonSendVoided   = "this machine's admission to the room was voided"
	ReasonSendReplaced = "the message it replaces changed, or a file it keeps is gone"
	ReasonSendChanged  = "a staged file changed or is gone"
	ReasonSendHomeFile = "a staged file is one of a2p2's own files"
)

// SweepFiles applies [F1], the staging rules of [F6] and [F8], and [F11]
// to room in one transaction, as this machine (self) at now, then runs the
// deletion queue. It reports how many rows it dropped, a staged send it
// decided (expired, voided or replaced) counting as one.
func (s *Store) SweepFiles(ctx context.Context, room, self string, now time.Time) (int, error) {
	return s.sweepFiles(ctx, room, self, now, false)
}

// SweepRetained is SweepFiles for a room set aside, whose membership and
// reading frontier are not known: it drops only what retention requires.
// Files go when their message's text is not kept here (withdrawn, or past
// retention by this clock), and a staged send goes when its staging life
// is over. The member cache, wants, and a staged send's other checks
// (voided, replaced) are left alone.
func (s *Store) SweepRetained(ctx context.Context, room, self string, now time.Time) (int, error) {
	return s.sweepFiles(ctx, room, self, now, true)
}

func (s *Store) sweepFiles(ctx context.Context, room, self string, now time.Time, aside bool) (int, error) {
	n := 0
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		n, err = sweepTx(tx, room, self, now, aside)
		return err
	})
	if err == nil && n > 0 {
		s.RunTrash(ctx)
	}
	return n, err
}
