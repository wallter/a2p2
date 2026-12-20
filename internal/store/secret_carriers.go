package store

import (
	"time"

	"github.com/wallter/a2p2/internal/core"
)

type SecretCarrier struct {
	Msg, Author, ID string
	Created         time.Time
	Withdrawn       bool
}

func (rd *Reader) SecretCarriers(room string, since time.Time) ([]SecretCarrier, error) {
	return rd.secretCarriers(room, since, false)
}

func (rd *Reader) SecretCarriersWithWithdrawn(room string, since time.Time) ([]SecretCarrier, error) {
	return rd.secretCarriers(room, since, true)
}

func (rd *Reader) secretCarriers(room string, since time.Time, withdrawn bool) ([]SecretCarrier, error) {
	where, args := `reason = ? AND created >= ?`, []any{room, string(core.KindMessage), ReasonLive, ms(since)}
	if withdrawn {
		where, args = `(reason = ? AND created >= ? OR reason = ?)`, append(args, ReasonWithdrawn)
	}
	rows, err := rd.tx.Query(`SELECT `+heldCols+` FROM records WHERE room = ? AND kind = ?
		AND `+where, args...)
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
			out = append(out, SecretCarrier{Msg: h.Record.ID(), Author: h.Record.Author(), ID: f.Secret, Created: f.Created, Withdrawn: h.Reason == ReasonWithdrawn})
		}
	}
	return out, rows.Err()
}
