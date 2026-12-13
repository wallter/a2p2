package store

import (
	"database/sql"
	"time"
)

// draftDone takes the message's text out of the draft of a send that is
// decided: a withdrawal or the expiry of the message must leave no copy.
const draftDone = `draft = json_remove(draft, '$.text')`

// pruneSends removes the requests to send files decided Retention or more
// before now.
func pruneSends(tx *sql.Tx, now time.Time) error {
	_, err := tx.Exec(`DELETE FROM requests WHERE kind = ? AND state != ? AND decided_at <= ?`,
		RequestSendFiles, RequestPending, ms(now.Add(-Retention)))
	return err
}
