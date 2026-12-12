package store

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
`
