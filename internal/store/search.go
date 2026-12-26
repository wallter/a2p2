package store

import (
	"bytes"
	"database/sql"
	"fmt"

	"github.com/wallter/a2p2/internal/core"
)

const (
	placeColumns = `SELECT created, author, seq, id, `
	searchStart  = placeColumns + messageColumns + historyWhere + historyOrder
	searchBefore = placeColumns + messageColumns + historyWhere + historyPast + historyOrder
)

// SearchHistory is ReadHistory for the messages whose text may hold want, a
// word in small letters. It tells passed the place of each other one, whose text
// surely does not: those it does not decode.
func (rd *Reader) SearchHistory(room string, p Place, limit int, want string, passed func(Place), visit func(ReadRecord, bool)) error {
	if !plainWord(want) {
		return rd.ReadHistory(room, p, limit, visit)
	}
	query, args := historyArgs(room, p, limit, searchStart, searchBefore)
	rows, err := rd.tx.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var (
		created      int64
		at           Place
		author, id   sql.RawBytes
		header, body sql.RawBytes
		sigLen       int
		r            ReadRecord
		referenced   bool
		decoder      core.StoredRecordDecoder
		word, small  = []byte(want), []byte(nil)
	)
	for rows.Next() {
		if err := rows.Scan(&created, &author, &at.Seq, &id, &header, &sigLen, &body, &r.Reason, &r.Effect, &referenced); err != nil {
			return err
		}
		// An edited message has its text elsewhere.
		if !referenced && !mayHold(body, word, &small) {
			at.Created, at.Author, at.ID = fromMS(created), string(author), string(id)
			passed(at)
			continue
		}
		if r.Fields, r.ID, r.Author, err = decoder.Decode(header, sigLen, body); err != nil {
			return fmt.Errorf("stored record does not parse: %w", err)
		}
		rd.read++
		visit(r, referenced)
	}
	return rows.Err()
}

// plainWord reports whether JSON writes the word as it is, or with \u.
func plainWord(want string) bool {
	for i := range len(want) {
		if c := want[i]; c < ' ' || c > '~' || c == '"' || c == '\\' || c == '/' {
			return false
		}
	}
	return want != ""
}

// smallByRune are the letters beyond ASCII whose small letter is in ASCII.
var smallByRune = [][]byte{[]byte("\u212a"), []byte("\u0130")}

// mayHold is false only if the text of the JSON body surely does not hold the
// plain word in small or capital letters. It keeps its room to work in small.
func mayHold(body, word []byte, small *[]byte) bool {
	if bytes.Contains(body, []byte(`\u`)) {
		return true
	}
	for _, c := range smallByRune {
		if bytes.Contains(body, c) {
			return true
		}
	}
	b := append((*small)[:0], body...)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	*small = b
	return bytes.Contains(b, word)
}
