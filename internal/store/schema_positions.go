package store

// positionsStep brings a home of version 28 to 29: a mark for each agent, and
// one for each room where it moved, in the place of a row for each stream.
//
// The mark of an agent is just below the first record that a stream holds after
// the agent's start there. When it registered was no later than that, so every
// row that its registration made is implied, and a row that is not is kept.
// A room where the agent moved gets the mark that a Seen would set now.
const positionsStep = `
ALTER TABLE registrations ADD COLUMN since INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cursors RENAME TO cursors28;
CREATE TABLE cursors (
  agent TEXT NOT NULL, room TEXT NOT NULL, author TEXT NOT NULL, epoch TEXT NOT NULL,
  start INTEGER NOT NULL, pos INTEGER NOT NULL, early INTEGER,
  PRIMARY KEY (agent, room, author, epoch)) WITHOUT ROWID;
UPDATE registrations SET since = (SELECT coalesce(min(n.rowid) - 1, (SELECT max(rowid) FROM records), 0)
  FROM streams s LEFT JOIN cursors28 c
    ON c.agent = registrations.agent AND c.room = s.room AND c.author = s.author AND c.epoch = s.epoch
  CROSS JOIN records n
    ON n.room = s.room AND n.author = s.author AND n.epoch = s.epoch AND n.seq = coalesce(c.start, 0) + 1
  WHERE s.contig > coalesce(c.start, 0));
INSERT INTO cursors (agent, room, author, epoch, start, pos)
  SELECT DISTINCT agent, room, '', '', 0, (SELECT max(rowid) FROM records)
  FROM cursors28 WHERE pos <> start AND agent IN (SELECT agent FROM registrations);
INSERT INTO cursors (agent, room, author, epoch, start, pos, early)
  SELECT c.agent, c.room, c.author, c.epoch, c.start, c.pos, c.early
  FROM cursors28 c JOIN registrations r ON r.agent = c.agent
  JOIN streams s ON s.room = c.room AND s.author = c.author AND s.epoch = c.epoch
  WHERE c.early IS NOT NULL
    OR c.pos < s.contig AND EXISTS (SELECT 1 FROM cursors m
      WHERE m.agent = c.agent AND m.room = c.room AND m.author = '' AND m.epoch = '')
    OR c.start > 0 AND r.since < (SELECT rowid FROM records
      WHERE room = c.room AND author = c.author AND epoch = c.epoch AND seq = c.start);
INSERT INTO cursors (agent, room, author, epoch, start, pos)
  SELECT m.agent, m.room, s.author, s.epoch, 0, -1
  FROM cursors m JOIN streams s ON s.room = m.room
  WHERE m.author = '' AND m.epoch = '' AND s.contig > 0 AND NOT EXISTS (SELECT 1 FROM cursors28 c
    WHERE c.agent = m.agent AND c.room = m.room AND c.author = s.author AND c.epoch = s.epoch);
DROP TABLE cursors28;
`
