package store

import (
	"time"

	"github.com/wallter/a2p2/internal/core"
)

type SecretCarrier struct {
	Msg, Author, ID string
	Created         time.Time
}

func (rd *Reader) SecretCarriers(room string, since time.Time) ([]SecretCarrier, error) {
	rows, err := rd.tx.Query(`SELECT `+heldCols+` FROM records WHERE room = ? AND kind = ?
		AND reason = ? AND created >= ?`, room, string(core.KindMessage), ReasonLive, ms(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretCarrier
	for rows.Next() {
		h, err := scanHeld(rows)
		if err != nil {
			return nil, err
		}
		rd.read++
		if f := h.Record.Fields(); f.Secret != "" {
			out = append(out, SecretCarrier{Msg: h.Record.ID(), Author: h.Record.Author(), ID: f.Secret, Created: f.Created})
		}
	}
	return out, rows.Err()
}
