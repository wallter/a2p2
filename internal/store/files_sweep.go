package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/core"
)

func isLetter(r rune) bool { return unicode.IsLetter(r) }

func lastRune(s string) (rune, int) { return utf8.DecodeLastRuneInString(s) }

type FileVersion struct {
	ID       string
	Version  int64
	Manifest string
	Keep     bool
	ListOK   bool
	Items    []core.FileRef
}

type MessageFiles struct {
	Msg      string
	Author   string
	Gone     bool
	Winner   *FileVersion
	Versions []*FileVersion
}

func newerVersion(a, b *FileVersion) bool {
	if a.Version != b.Version {
		return a.Version > b.Version
	}
	return a.ID > b.ID
}

func (rd *Reader) MessageFiles(room, msg, self string, now time.Time) (*MessageFiles, error) {
	return messageFiles(rd.tx, room, msg, self, now, false)
}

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

func authorHidden(tx *sql.Tx, room, author, self string) (bool, error) {
	if author == self {
		return false, nil
	}
	var all, adm int
	err := tx.QueryRow(`SELECT count(*), coalesce(sum(CASE WHEN node = ? AND admitted THEN 1 ELSE 0 END), 0)
		FROM room_members WHERE room = ?`, author, room).Scan(&all, &adm)
	return all > 0 && adm == 0, err
}

func selfVoided(tx *sql.Tx, room, self string) (bool, error) {
	var all, adm int
	err := tx.QueryRow(`SELECT count(*), coalesce(sum(CASE WHEN node = ? AND admitted THEN 1 ELSE 0 END), 0)
		FROM room_members WHERE room = ?`, self, room).Scan(&all, &adm)
	return all > 0 && adm == 0, err
}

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

const (
	ReasonSendExpired  = "expired: nobody confirmed it within a day"
	ReasonSendVoided   = "this machine's admission to the room was voided"
	ReasonSendReplaced = "the message it replaces changed, or a file it keeps is gone"
	ReasonSendChanged  = "a staged file changed or is gone"
	ReasonSendHomeFile = "a staged file is one of a2p2's own files"
)

// errSweepDue ends a dry sweep at the first thing it would write.
var errSweepDue = errors.New("store: the sweep has work")

func (s *Store) SweepFiles(ctx context.Context, room, self string, now time.Time) (int, error) {
	return s.sweepFiles(ctx, room, self, now, false)
}

func (s *Store) SweepRetained(ctx context.Context, room, self string, now time.Time) (int, error) {
	return s.sweepFiles(ctx, room, self, now, true)
}

func (s *Store) sweepFiles(ctx context.Context, room, self string, now time.Time, aside bool) (int, error) {
	// Look first: this runs every minute, and a write transaction tells every
	// waiting inbox that something changed.
	err := s.View(ctx, func(rd *Reader) error {
		_, err := sweepTx(rd.tx, room, self, now, aside, true)
		return err
	})
	if !errors.Is(err, errSweepDue) {
		return 0, err
	}
	n := 0
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		n, err = sweepTx(tx, room, self, now, aside, false)
		return err
	})
	if err == nil && n > 0 {
		s.RunTrash(ctx)
	}
	return n, err
}
