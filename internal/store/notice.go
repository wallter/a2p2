package store

// schemaDropV02 is migration 10: the v0.2 delivery tables go. Before they
// do, meta records (v02_removed) whether they held any messages or rooms,
// for a one-time notice that version 3 no longer shows: it refuses every
// database made before it (checkNotOld), so no database it opens ever had
// v0.2 rows to remove. The
// v0.2 rooms are the rows without a create entry (empty create_id) that the
// next version never wrote to (gen 0); the v0.2 message counter goes from
// meta, and the v0.2 columns of rooms and agents with it. agents stays.
const schemaDropV02 = `
INSERT OR IGNORE INTO meta (key, value)
  SELECT 'v02_removed', 1
  WHERE EXISTS (SELECT 1 FROM messages) OR EXISTS (SELECT 1 FROM rooms WHERE create_id = '' AND gen = 0);
DELETE FROM rooms WHERE create_id = '' AND gen = 0;
DELETE FROM meta WHERE key = 'seq';
DROP TABLE marks;
DROP TABLE deliveries;
DROP TABLE messages;
DROP TABLE members;
DROP TABLE invites;
ALTER TABLE rooms DROP COLUMN owner;
ALTER TABLE rooms DROP COLUMN version;
ALTER TABLE rooms DROP COLUMN created_at;
ALTER TABLE agents DROP COLUMN joined_n;
`
