package store

// baselineVersion is the schema version a2p2 makes a fresh home at (D110):
// the schema the code uses, and nothing else. Never edit the baseline: a
// change to the schema is a step appended to migrations, which brings a
// home of the oldest version a2p2 opens (oldestVersion, store.go) up to
// the version the last step ends at.
const baselineVersion = 25

// baseline is the schema of a fresh home, made in one step. The tables are
// what the code reads and writes, and nothing else (D110): what no code
// used any more went with the step from version 24 (dropDeadStep below).
//
// What the tables hold, for those who read the SQL below (the wire side is
// PROTOCOL section 8):
//
//   - room_members is the member cache of the room log. It has rows for
//     machines that were admitted but are not members now (member = 0,
//     admitted = 1), which the reading rules need [RM1].
//   - log has a reason column (why an entry is held, refused or invalid)
//     and keeps entries the membership machine found invalid (state
//     invalid, bounded), so that a replay judges their dependants as
//     before. Every stored entry has an arrival, a position in its room
//     allocated once and never reused (from rooms.arrivals), which the
//     join exchange pages by.
//   - requests has action (exactly what a person approves), seconds (the
//     entry by another admin a request would match), reason (why a
//     confirmation failed) and admins (how many admins the room had when a
//     request that makes an admin was raised: making an admin takes one
//     admin's entry or two [M4], so a request raised under one count is
//     not approved under another).
//   - observed holds, per room, peer and author, the digest the peer last
//     reported, its detail (PROTOCOL 4.3, as JSON) when known, and when
//     this machine learned it. detail is NULL while unknown. The row with
//     an empty author holds the peer's last log heads and held or refused
//     entry ids as JSON, so a request carries only the entries the peer
//     lacks. streams.known_from is the peer whose report set a stream's
//     known position, so the same peer's later report can lower it.
//   - forks holds fork evidence (at most MaxForksPerPosition refused
//     records per position). reads.msg names the message an entry concerns,
//     indexed, so a reader finds an agent's confirmations of one message.
//   - joins is the joiner's durable record of every invite it previewed and
//     a person here approved. It is written before the accept is sent and
//     kept after the join ends, so an invite is used once. The admin keeps
//     an invite's secret (room_invites.secret, hex) only while the invite
//     can be opened or accepted (D78); bound_pub is the composite public
//     key the bound joiner proved in its TLS handshake.
//   - relays are the labels the person reserved at a terminal as relays of
//     their answers (D95); relay_marks are the records this machine wrote
//     as a reserved relay, decided in the transaction that stored each.
//   - client_refs is a program's key for one send (D90), so a send
//     repeated after a lost answer writes no second message.
//   - allowances is a permission a person allowed in advance (D98), kept
//     after it ended as the record of what it was used for; the allowance
//     columns of room_invites, requests and joins name the permission one
//     was made, decided or accepted under. room_files.ask is whether the
//     person is asked before agents here send files (D102).
//   - cursors.early is where an agent's time began for messages addressed
//     to it (D73); NULL means start. agents.last_active_at is the last time
//     a call named the agent (D77); 0 means not recorded.
//   - file_copies.ident is the identity of the file a copy was published
//     as, carried into file_trash.ident, so a deletion removes only that
//     file. file_trash has kind, room, msg, sha256 (a SHA-384) and size, so
//     the queue can tell whether a live row names its path again.
const baseline = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL);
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
CREATE TABLE streams (
  room TEXT NOT NULL, author TEXT NOT NULL, epoch TEXT NOT NULL,
  contig INTEGER NOT NULL, known INTEGER NOT NULL DEFAULT 0, known_at INTEGER NOT NULL DEFAULT 0, known_from TEXT NOT NULL DEFAULT '',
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
CREATE INDEX log_position ON log (room, author, seq);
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
  name TEXT NOT NULL DEFAULT '', addrs TEXT NOT NULL DEFAULT '[]',
  state TEXT NOT NULL, request TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '',
  shown_member INTEGER NOT NULL DEFAULT 0, shown_role TEXT NOT NULL DEFAULT '', shown_history INTEGER NOT NULL DEFAULT 0, secret TEXT NOT NULL DEFAULT '', bound_pub BLOB NOT NULL DEFAULT x'', allowance TEXT NOT NULL DEFAULT '', allowed_by TEXT NOT NULL DEFAULT '');
CREATE INDEX room_invites_room ON room_invites (room);
CREATE INDEX room_invites_request ON room_invites (request);
CREATE INDEX room_invites_allowance ON room_invites (allowance) WHERE allowance != '';
CREATE TABLE joins (
  invite TEXT PRIMARY KEY, room TEXT NOT NULL, label TEXT NOT NULL, create_id TEXT NOT NULL,
  role TEXT NOT NULL, history INTEGER NOT NULL, member INTEGER NOT NULL, admin TEXT NOT NULL, addrs TEXT NOT NULL,
  gen INTEGER NOT NULL, expires_at INTEGER NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, pinned_gen INTEGER NOT NULL DEFAULT 0, admin_name TEXT NOT NULL DEFAULT '', allowance TEXT NOT NULL DEFAULT '');
CREATE INDEX joins_room ON joins (room, state);
CREATE INDEX joins_allowance ON joins (allowance) WHERE allowance != '';
CREATE INDEX log_arrival_position ON log (room, arrival);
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
  agent TEXT NOT NULL, room TEXT NOT NULL, key TEXT NOT NULL, version TEXT NOT NULL, msg TEXT NOT NULL,
  PRIMARY KEY (agent, room, key));
CREATE INDEX shown_msg ON shown (agent, room, msg);
CREATE TABLE relays (label TEXT PRIMARY KEY, added INTEGER NOT NULL);
CREATE TABLE relay_marks (
  room TEXT NOT NULL, record TEXT NOT NULL, label TEXT NOT NULL,
  PRIMARY KEY (room, record));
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
CREATE TABLE room_files (room TEXT PRIMARY KEY, mode TEXT NOT NULL, decided_at INTEGER NOT NULL, ask INTEGER NOT NULL DEFAULT 0);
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
`

// dropDeadStep is the step from version 24 to 25 (D110): what no code
// reads or writes any more goes. The refusals table (nothing has written
// it since D89; rows of a home of 0.5 or 0.6 go with it), rooms.joined_at,
// registrations.at, the addrs and seen_at of room_members, and the three
// columns of a file permission that was tried and dropped before any
// release (D102). No index covers any of them, so none is dropped first.
// It also takes the text out of file sends that ended while version 24
// still kept it (draftDone).
const dropDeadStep = `
DROP TABLE refusals;
ALTER TABLE rooms DROP COLUMN joined_at;
ALTER TABLE registrations DROP COLUMN at;
ALTER TABLE room_members DROP COLUMN addrs;
ALTER TABLE room_members DROP COLUMN seen_at;
ALTER TABLE allowances DROP COLUMN bytes_limit;
ALTER TABLE allowances DROP COLUMN bytes_used;
ALTER TABLE allowances DROP COLUMN members;
UPDATE requests SET ` + draftDone + ` WHERE kind = 'send_files' AND state != 'pending';
`
