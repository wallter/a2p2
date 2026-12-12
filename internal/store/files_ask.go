package store

import (
	"database/sql"
	"time"
)

// unusedStep is migration 22: columns of a permission to send files that
// was tried and dropped before any release (D102). Two homes have them, so
// the step stays; nothing reads or writes them.
const unusedStep = `
ALTER TABLE allowances ADD COLUMN bytes_limit INTEGER NOT NULL DEFAULT 0;
ALTER TABLE allowances ADD COLUMN bytes_used INTEGER NOT NULL DEFAULT 0;
ALTER TABLE allowances ADD COLUMN members TEXT NOT NULL DEFAULT '';
`

// filesAskStep is migration 23 (D102): whether the person is asked before
// agents here send files into a room. Permissions of step 22 go: files need
// none any more.
const filesAskStep = `
ALTER TABLE room_files ADD COLUMN ask INTEGER NOT NULL DEFAULT 0;
DELETE FROM allowances WHERE kind = 'files';
UPDATE requests SET ` + draftDone + ` WHERE kind = 'send_files' AND state != 'pending';
`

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
