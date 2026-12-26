package store

import "database/sql"

// The person's open questions are rows of shown: the message under a key of its
// own, with the version that the person read last.

const (
	questionMarkPrefix = "w:"
	questionMarkEnd    = "w;" // sorts after all of them
)

func markQuestions(tx *sql.Tx, room string, open []Read, closed []string) error {
	for _, msg := range closed {
		if _, err := tx.Exec(`DELETE FROM shown WHERE agent = ? AND room = ? AND key = ?`, PersonLabel, room, questionMarkPrefix+msg); err != nil {
			return err
		}
	}
	for _, r := range open {
		if _, err := tx.Exec(`INSERT INTO shown (agent, room, key, version, msg) VALUES (?,?,?,?,?)
			ON CONFLICT DO UPDATE SET version = excluded.version`, PersonLabel, room, questionMarkPrefix+r.Msg, r.Version, r.Msg); err != nil {
			return err
		}
	}
	return nil
}

// OpenQuestions lists the questions that the person read and did not answer: the
// message, and the version that was read.
func (rd *Reader) OpenQuestions(room string) (map[string]string, error) {
	rows, err := rd.tx.Query(`SELECT msg, version FROM shown WHERE agent = ? AND room = ? AND key >= ? AND key < ?`,
		PersonLabel, room, questionMarkPrefix, questionMarkEnd)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var msg, version string
		if err := rows.Scan(&msg, &version); err != nil {
			return nil, err
		}
		out[msg] = version
	}
	return out, rows.Err()
}

// RoomsWithOpenQuestions calls visit for each of the rooms that has one.
func (rd *Reader) RoomsWithOpenQuestions(rooms []string, visit func(room string)) error {
	rows, err := rd.tx.Query(`SELECT value FROM json_each(?) WHERE EXISTS
		(SELECT 1 FROM shown WHERE agent = ? AND room = value AND key >= ? AND key < ?)`,
		jsonText(rooms), PersonLabel, questionMarkPrefix, questionMarkEnd)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var room string
		if err := rows.Scan(&room); err != nil {
			return err
		}
		visit(room)
	}
	return rows.Err()
}
