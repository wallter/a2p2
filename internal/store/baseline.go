package store

const baselineVersion = 28

const baseline = `
CREATE TABLE rooms (
  id TEXT PRIMARY KEY, label TEXT NOT NULL, create_id TEXT NOT NULL DEFAULT '', gen INTEGER NOT NULL DEFAULT 0, left_at INTEGER NOT NULL DEFAULT 0, arrivals INTEGER NOT NULL DEFAULT 0);
CREATE TABLE agents (
  id TEXT PRIMARY KEY, label TEXT NOT NULL, harness TEXT NOT NULL, cwd TEXT NOT NULL,
  first_seen_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL, last_active_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE records (
  room TEXT NOT NULL, id TEXT NOT NULL, author TEXT NOT NULL, epoch TEXT NOT NULL,
  seq INTEGER NOT NULL, kind TEXT NOT NULL, ref TEXT NOT NULL, parent TEXT NOT NULL,
  thread TEXT NOT NULL, agent TEXT NOT NULL, created INTEGER NOT NULL,
  hdr BLOB NOT NULL, sig BLOB NOT NULL, body BLOB,
  reason TEXT NOT NULL, effect TEXT NOT NULL,
  PRIMARY KEY (room, id), UNIQUE (room, author, epoch, seq));
CREATE INDEX records_ref ON records (room, ref);
CREATE INDEX records_parent ON records (room, parent);
CREATE INDEX records_thread ON records (room, thread);
CREATE INDEX records_expiry ON records (created) WHERE reason IN ('live', 'missing');
CREATE INDEX records_missing ON records(created, id, room) WHERE reason = 'missing';
CREATE TABLE streams (
  room TEXT NOT NULL, author TEXT NOT NULL, epoch TEXT NOT NULL,
  contig INTEGER NOT NULL, known INTEGER NOT NULL DEFAULT 0, known_at INTEGER NOT NULL DEFAULT 0, known_from TEXT NOT NULL DEFAULT '', linked INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (room, author, epoch));
CREATE TABLE forks (
  room TEXT NOT NULL, author TEXT NOT NULL, epoch TEXT NOT NULL, seq INTEGER NOT NULL,
  id TEXT NOT NULL, hdr BLOB NOT NULL, sig BLOB NOT NULL, at INTEGER NOT NULL,
  PRIMARY KEY (room, id));
CREATE INDEX forks_position ON forks (room, author, epoch, seq);
CREATE TABLE registrations (agent TEXT PRIMARY KEY);
CREATE TABLE cursors (
  agent TEXT NOT NULL, room TEXT NOT NULL, author TEXT NOT NULL, epoch TEXT NOT NULL,
  start INTEGER NOT NULL, pos INTEGER NOT NULL, early INTEGER,
  PRIMARY KEY (agent, room, author, epoch));
CREATE TABLE reads (
  agent TEXT NOT NULL, room TEXT NOT NULL, key TEXT NOT NULL, version TEXT NOT NULL,
  msg TEXT NOT NULL,
  PRIMARY KEY (agent, room, key));
CREATE INDEX reads_msg ON reads (agent, room, msg, key);
CREATE TABLE read_heads (
  agent TEXT NOT NULL, room TEXT NOT NULL, author TEXT NOT NULL, record TEXT NOT NULL,
  PRIMARY KEY (agent, room, author, record));
CREATE TABLE log (
  room TEXT NOT NULL, id TEXT NOT NULL, author TEXT NOT NULL, seq INTEGER NOT NULL,
  bytes BLOB NOT NULL, sig BLOB NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL,
  batch INTEGER NOT NULL, batch_pos INTEGER NOT NULL, arrival INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (room, id));
CREATE UNIQUE INDEX log_arrival ON log (room, batch, batch_pos);
CREATE TABLE room_members (
  room TEXT NOT NULL, node TEXT NOT NULL, member INTEGER NOT NULL, admin INTEGER NOT NULL,
  admitted INTEGER NOT NULL, name TEXT NOT NULL,
  PRIMARY KEY (room, node));
CREATE TABLE requests (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, room TEXT NOT NULL, node TEXT NOT NULL,
  name TEXT NOT NULL, role TEXT NOT NULL, action TEXT NOT NULL, history INTEGER NOT NULL, seconds TEXT NOT NULL,
  created_at INTEGER NOT NULL, state TEXT NOT NULL, decided_at INTEGER NOT NULL DEFAULT 0,
  entries TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', admins INTEGER NOT NULL DEFAULT 0, not_caught_up INTEGER NOT NULL DEFAULT 0, draft TEXT NOT NULL DEFAULT '', terms TEXT NOT NULL DEFAULT '', allowance TEXT NOT NULL DEFAULT '', allowed_by TEXT NOT NULL DEFAULT '');
CREATE INDEX requests_room ON requests (room, state);
CREATE TABLE observed (
  room TEXT NOT NULL, peer TEXT NOT NULL, author TEXT NOT NULL,
  digest TEXT NOT NULL, detail TEXT, at INTEGER NOT NULL,
  PRIMARY KEY (room, peer, author));
CREATE TABLE room_invites (
  secret_hash TEXT PRIMARY KEY, room TEXT NOT NULL, role TEXT NOT NULL, history INTEGER NOT NULL,
  created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL, bound_key TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL, request TEXT NOT NULL DEFAULT '',
  shown_member INTEGER NOT NULL DEFAULT 0, shown_role TEXT NOT NULL DEFAULT '', shown_history INTEGER NOT NULL DEFAULT 0, secret TEXT NOT NULL DEFAULT '', bound_pub BLOB NOT NULL DEFAULT x'', allowance TEXT NOT NULL DEFAULT '', allowed_by TEXT NOT NULL DEFAULT '');
CREATE INDEX room_invites_request ON room_invites (request);
CREATE INDEX room_invites_allowance ON room_invites (allowance) WHERE allowance != '';
CREATE TABLE joins (
  invite TEXT PRIMARY KEY, room TEXT NOT NULL, label TEXT NOT NULL, create_id TEXT NOT NULL,
  role TEXT NOT NULL, history INTEGER NOT NULL, member INTEGER NOT NULL, admin TEXT NOT NULL, addrs TEXT NOT NULL,
  gen INTEGER NOT NULL, expires_at INTEGER NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, pinned_gen INTEGER NOT NULL DEFAULT 0, admin_name TEXT NOT NULL DEFAULT '', allowance TEXT NOT NULL DEFAULT '');
CREATE INDEX joins_room ON joins (room, state);
CREATE INDEX joins_allowance ON joins (allowance) WHERE allowance != '';
CREATE TABLE peer_addrs (
  node TEXT NOT NULL, addr TEXT NOT NULL, source TEXT NOT NULL,
  seen_at INTEGER NOT NULL, failed_at INTEGER NOT NULL DEFAULT 0, fails INTEGER NOT NULL DEFAULT 0,
  good INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (node, addr));
CREATE TABLE levels (
  agent TEXT NOT NULL, room TEXT NOT NULL, level TEXT NOT NULL,
  PRIMARY KEY (agent, room));
CREATE TABLE skips (
  agent TEXT NOT NULL, room TEXT NOT NULL, msg TEXT NOT NULL,
  PRIMARY KEY (agent, room, msg));
CREATE INDEX records_reading ON records (room, kind, created, author, seq, id);
CREATE TABLE shown (
  agent TEXT NOT NULL, room TEXT NOT NULL, key TEXT NOT NULL, version TEXT NOT NULL, msg TEXT NOT NULL, how INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (agent, room, key));
CREATE INDEX shown_msg ON shown (agent, room, msg);
CREATE TABLE allowances (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, room TEXT NOT NULL, machines TEXT NOT NULL,
  places INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0, net TEXT NOT NULL, listen TEXT NOT NULL,
  net_base TEXT NOT NULL, net_request TEXT NOT NULL DEFAULT '', net_off TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL, expires INTEGER NOT NULL, seen INTEGER NOT NULL, ended INTEGER NOT NULL DEFAULT 0,
  why TEXT NOT NULL DEFAULT '', invites INTEGER NOT NULL DEFAULT 0, refusals INTEGER NOT NULL DEFAULT 0,
  refusal TEXT NOT NULL DEFAULT '', let_in TEXT NOT NULL DEFAULT '[]', label TEXT NOT NULL DEFAULT '',
  rev INTEGER NOT NULL DEFAULT 1, dismissed INTEGER NOT NULL DEFAULT 0);
CREATE TABLE client_refs (
  agent TEXT NOT NULL, ref TEXT NOT NULL, digest TEXT NOT NULL,
  room TEXT NOT NULL, record TEXT NOT NULL,
  created INTEGER NOT NULL, at INTEGER NOT NULL,
  PRIMARY KEY (agent, ref));
CREATE INDEX client_refs_at ON client_refs (at);
CREATE TABLE room_files (room TEXT PRIMARY KEY, mode TEXT NOT NULL, ask INTEGER NOT NULL DEFAULT 0);
CREATE TABLE file_sets (
  room TEXT NOT NULL, record TEXT NOT NULL, manifest TEXT NOT NULL, ok INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (room, record));
CREATE INDEX file_sets_manifest ON file_sets (room, manifest);
CREATE TABLE file_items (
  room TEXT NOT NULL, record TEXT NOT NULL, n INTEGER NOT NULL, sha256 TEXT NOT NULL,
  name TEXT NOT NULL, size INTEGER NOT NULL, type TEXT NOT NULL,
  PRIMARY KEY (room, record, n));
CREATE INDEX file_items_hash ON file_items (room, sha256);
CREATE TABLE files (
  room TEXT NOT NULL, sha256 TEXT NOT NULL, size INTEGER NOT NULL, state TEXT NOT NULL,
  PRIMARY KEY (room, sha256));
CREATE TABLE file_parts (
  room TEXT NOT NULL, msg TEXT NOT NULL, sha256 TEXT NOT NULL, size INTEGER NOT NULL, have INTEGER NOT NULL,
  at INTEGER NOT NULL, PRIMARY KEY (room, msg, sha256));
CREATE TABLE file_for (
  room TEXT NOT NULL, sha256 TEXT NOT NULL, msg TEXT NOT NULL, how TEXT NOT NULL,
  PRIMARY KEY (room, sha256, msg));
CREATE INDEX file_for_msg ON file_for (room, msg);
CREATE TABLE file_obs (
  room TEXT NOT NULL, msg TEXT NOT NULL, sha256 TEXT NOT NULL, peer TEXT NOT NULL, answer TEXT NOT NULL,
  at INTEGER NOT NULL, PRIMARY KEY (room, msg, sha256, peer));
CREATE TABLE file_wants (
  room TEXT NOT NULL, msg TEXT NOT NULL, version TEXT NOT NULL, sha256 TEXT NOT NULL, author TEXT NOT NULL,
  size INTEGER NOT NULL, at INTEGER NOT NULL, tries INTEGER NOT NULL DEFAULT 0, lapsed_at INTEGER NOT NULL DEFAULT 0,
  list INTEGER NOT NULL DEFAULT 0, sent_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (room, msg, sha256));
CREATE INDEX file_wants_author ON file_wants (room, author);
CREATE TABLE file_lists (
  room TEXT NOT NULL, record TEXT NOT NULL, state TEXT NOT NULL, fails INTEGER NOT NULL DEFAULT 0,
  next_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (room, record));
CREATE TABLE file_copies (
  room TEXT NOT NULL, msg TEXT NOT NULL, sha256 TEXT NOT NULL, agent TEXT NOT NULL, path TEXT NOT NULL,
  state TEXT NOT NULL, size INTEGER NOT NULL, tmp TEXT NOT NULL DEFAULT '', ident TEXT NOT NULL DEFAULT '', PRIMARY KEY (room, path));
CREATE INDEX file_copies_msg ON file_copies (room, msg, sha256, agent);
CREATE TABLE file_trash (
  path TEXT PRIMARY KEY, at INTEGER NOT NULL, kind TEXT NOT NULL, room TEXT NOT NULL DEFAULT '',
  msg TEXT NOT NULL DEFAULT '', sha256 TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL DEFAULT 0, ident TEXT NOT NULL DEFAULT '', unlinked INTEGER NOT NULL DEFAULT 0);
CREATE TABLE sessions (session TEXT PRIMARY KEY, label TEXT NOT NULL, named INTEGER NOT NULL, used_at INTEGER NOT NULL);
`

// levelsStep brings a home of version 27 to 28. An agent registered before
// D165 has no default level and follows a held room without a row at `all`,
// but gets `addressed` in each room that comes later: both become its rows.
// Then only the exceptions from an agent's default stay. An activity time
// equal to a registration's was never a call (versions before v0.19.0).
const levelsStep = `
INSERT INTO levels (agent, room, level)
  SELECT r.agent, o.id, 'all' FROM registrations r, rooms o
  WHERE o.left_at = 0 AND lower(r.agent) <> 'human'
    AND NOT EXISTS (SELECT 1 FROM levels l WHERE l.agent = r.agent AND l.room IN ('', o.id));
INSERT INTO levels (agent, room, level)
  SELECT agent, '', 'addressed' FROM registrations
  WHERE lower(agent) <> 'human' AND agent NOT IN (SELECT agent FROM levels WHERE room = '');
DELETE FROM levels WHERE room <> ''
  AND level = (SELECT d.level FROM levels d WHERE d.agent = levels.agent AND d.room = '');
UPDATE agents SET last_active_at = 0 WHERE last_active_at = last_seen_at;
DROP TABLE meta;
DROP TABLE relays;
DROP TABLE relay_marks;
DROP INDEX log_position;
DROP INDEX log_arrival_position;
DROP INDEX room_invites_room;
ALTER TABLE room_invites DROP COLUMN name;
ALTER TABLE room_invites DROP COLUMN addrs;
ALTER TABLE room_invites DROP COLUMN reason;
ALTER TABLE joins DROP COLUMN updated_at;
ALTER TABLE room_files DROP COLUMN decided_at;
ALTER TABLE shown ADD COLUMN how INTEGER NOT NULL DEFAULT 0;
CREATE TABLE sessions (session TEXT PRIMARY KEY, label TEXT NOT NULL, named INTEGER NOT NULL, used_at INTEGER NOT NULL);
`
