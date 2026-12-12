package store

// inviteCodesStep is migration 24 (D103): the short invite codes are
// removed. The code columns of room_invites, the unique index over them
// and the budget a resolve charged to go with them. The invites made for
// a code are ordinary invites — their secret, state, expiry and binding
// are all ordinary columns — and stay, usable as any invite is.
const inviteCodesStep = `
DROP INDEX room_invites_code;
ALTER TABLE room_invites DROP COLUMN code;
ALTER TABLE room_invites DROP COLUMN code_expires;
ALTER TABLE room_invites DROP COLUMN code_used;
ALTER TABLE room_invites DROP COLUMN code_addrs;
DELETE FROM meta WHERE key = 'short_budget_tat';
`
