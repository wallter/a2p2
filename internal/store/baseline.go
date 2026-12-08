package store

// baselineVersion is the schema version of every home that a2p2 0.5.0 or
// later made: the 18 steps that built it are gone, and baseline makes the
// same schema in one step on a fresh home.
//
// The baseline is version 18. Never edit it: a change to the schema is a
// new step appended to migrations, which then holds the steps after 18.
// TestBaselineEqualsAShippedHome compares it, table by table and column by
// column, with homes made by the real 0.5.0 and 0.6.0 releases.
const baselineVersion = 18

// baseline is what `sqlite3 a2p2.db .schema` printed for a home made by
// a2p2 0.5.0 (0.6.0 prints the same), without sqlite_sequence, which
// SQLite makes for the AUTOINCREMENT table. Columns that no code reads any
// more (agents.first_seen_at, registrations.at, rooms.joined_at,
// room_members.seen_at) and the refusals table are
// still here on purpose: the baseline is the shipped schema, and a physical
// removal is a later step in migrations.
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
//   - room_invites.code is the canonical short code (6 symbols, empty for
//     an invite without one); the unique index covers every retained row,
//     so a code is never reused while its invite row exists.
//   - cursors.early is where an agent's time began for messages addressed
//     to it (D73); NULL means start. agents.last_active_at is the last time
//     a call named the agent (D77); 0 means not recorded.
//   - file_copies.ident is the identity of the file a copy was published
//     as, carried into file_trash.ident, so a deletion removes only that
//     file. file_trash has kind, room, msg, sha256 (a SHA-384) and size, so
//     the queue can tell whether a live row names its path again.
//
// BaselineSQL is the baseline's SQL and its schema version, for the tests that
// compare it with the homes of the releases.
func BaselineSQL() (sqlText string, version int) { return baseline, baselineVersion }

const baseline = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL);
CREATE TABLE rooms (
  id TEXT PRIMARY KEY, label TEXT NOT NULL, create_id TEXT NOT NULL DEFAULT '', gen INTEGER NOT NULL DEFAULT 0, joined_at INTEGER NOT NULL DEFAULT 0, left_at INTEGER NOT NULL DEFAULT 0, arrivals INTEGER NOT NULL DEFAULT 0);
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
CREATE TABLE registrations (agent TEXT PRIMARY KEY, at INTEGER NOT NULL);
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
  admitted INTEGER NOT NULL, name TEXT NOT NULL, addrs TEXT NOT NULL DEFAULT '[]',
  seen_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (room, node));
CREATE TABLE requests (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, room TEXT NOT NULL, node TEXT NOT NULL,
  name TEXT NOT NULL, role TEXT NOT NULL, action TEXT NOT NULL, history INTEGER NOT NULL, seconds TEXT NOT NULL,
  created_at INTEGER NOT NULL, state TEXT NOT NULL, decided_at INTEGER NOT NULL DEFAULT 0,
  entries TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', admins INTEGER NOT NULL DEFAULT 0, not_caught_up INTEGER NOT NULL DEFAULT 0, draft TEXT NOT NULL DEFAULT '', terms TEXT NOT NULL DEFAULT '');
CREATE INDEX requests_room ON requests (room, state);
CREATE TABLE observed (
  room TEXT NOT NULL, peer TEXT NOT NULL, author TEXT NOT NULL,
  digest TEXT NOT NULL, detail TEXT, at INTEGER NOT NULL,
  PRIMARY KEY (room, peer, author));
CREATE TABLE refusals (
  room TEXT NOT NULL, peer TEXT NOT NULL, reason TEXT NOT NULL,
  count INTEGER NOT NULL, last_at INTEGER NOT NULL,
  PRIMARY KEY (room, peer, reason));
CREATE TABLE room_invites (
  secret_hash TEXT PRIMARY KEY, room TEXT NOT NULL, role TEXT NOT NULL, history INTEGER NOT NULL,
  created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL, bound_key TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '', addrs TEXT NOT NULL DEFAULT '[]',
  state TEXT NOT NULL, request TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '',
  shown_member INTEGER NOT NULL DEFAULT 0, shown_role TEXT NOT NULL DEFAULT '', shown_history INTEGER NOT NULL DEFAULT 0, secret TEXT NOT NULL DEFAULT '', bound_pub BLOB NOT NULL DEFAULT x'', code TEXT NOT NULL DEFAULT '', code_expires INTEGER NOT NULL DEFAULT 0, code_used INTEGER NOT NULL DEFAULT 0, code_addrs TEXT NOT NULL DEFAULT '[]');
CREATE INDEX room_invites_room ON room_invites (room);
CREATE INDEX room_invites_request ON room_invites (request);
CREATE TABLE joins (
  invite TEXT PRIMARY KEY, room TEXT NOT NULL, label TEXT NOT NULL, create_id TEXT NOT NULL,
  role TEXT NOT NULL, history INTEGER NOT NULL, member INTEGER NOT NULL, admin TEXT NOT NULL, addrs TEXT NOT NULL,
  gen INTEGER NOT NULL, expires_at INTEGER NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, pinned_gen INTEGER NOT NULL DEFAULT 0, admin_name TEXT NOT NULL DEFAULT '');
CREATE INDEX joins_room ON joins (room, state);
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
CREATE TABLE room_files (room TEXT PRIMARY KEY, mode TEXT NOT NULL, decided_at INTEGER NOT NULL);
CREATE UNIQUE INDEX room_invites_code ON room_invites (code) WHERE code != '';
`
