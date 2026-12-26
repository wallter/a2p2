## 5. Storage

**Not modelled: schema.** [Protocol 8](../protocol/08-schema.md) has the
versions, the tables and what the last step did. A new database is made at the
baseline and brought up by the steps after it; an older one that this version still opens is brought up
by steps, all in one transaction, after a copy (below). One that is older is refused, and so is
every database made before wire version 3 (and an older home's key); the
refusal says what to do. If an older WAL-mode database has
no write-ahead log, the header suffices to refuse it without creating
an empty log. With a log, a read-only SQLite connection sees committed
migrations that the header alone would miss.

**The way back (D222).** Before a step the daemon writes the database as
`before-upgrade-N.db` (`N` the old schema): SQLite's online backup into a
temporary file, mode 0600, synced, then renamed. It is one file with what the
write-ahead log held, and copies pages as they are (never `VACUUM`, which may
renumber rowids). If that fails, nothing is migrated and the daemon exits 6. One
transaction for all steps means a crash leaves the old schema, so the next
start copies the same state again. Only the newest copy is kept;
`store.UpgradeCopyKeep` (14 days) after it was made, the daemon removes it. It keeps text withdrawn or expired since, so it is short-lived;
the start's log line and `doctor` name it.

**Backup (D222).** `a2p2 backup` needs no daemon call: it takes the same kind
of snapshot beside a running one, then puts it, `config.json`, the bytes under
`blobs/` (without partial downloads) and last `identity.key` into one tar
file. The bytes are read after the snapshot and never change once named, so
one that is gone by then had its text withdrawn or expired, and a restored
daemon drops it too. `--restore` takes the home's lock, wants a home with no
database, log, key, config or bytes, unpacks beside them, checks the database
and the key, and moves the key in last; the next restore undoes one that died
before that. A restored home needs no flag to be safe: every start begins a new
record stream [R2] and signs no room change before it has caught up, unless the
person overrides that (section 3).

The explicit `version --check-schema` check (D130) shares the startup reader.
Both require an existing database path to be a regular file. It accepts a
missing database, refuses an unsupported schema (D131) and leaves migration
to the daemon.

Check for a log before and after reading a WAL-mode header.
If a checkpoint removed a log during the read, consult SQLite for the
committed version and application ID in a single read transaction.

The daemon checks both limits before opening for writes. It exits 4
for an older schema and 5 for a newer one, 6 without a copy before an upgrade, and 7 if
another daemon holds the lock (`daemon.ExitCode`). The client that started it
reports the reason as soon as it exits, for any other failure with the last line it
wrote to the log. Only after 7 the client waits on: the other one may be about to
answer. The client does not read the database. The identity
file, the database and its write-ahead log are left unchanged (SQLite may
make its `-shm` index, derived from the log). In stage 1,
the machine keeps signed headers and read state for the room's life.
`DECISIONS.md` entries justify the tables.

Each send, response application, request log and offer application, Seen,
log entry signing and pruning pass takes one transaction. On startup the
daemon rebuilds `members.Machine` by replaying `log` in arrival batches.
The result is deterministic. A stored entry is checked for its form and
signature only, not for the content rules a received entry meets (such as
what a room label or a name may contain), so a rule added to receipt later
does not reject a log stored before it. The replay compares each entry's
disposition with the stored one, not its reason: a reason is an
explanation whose wording may change, and the stored text is left as it
is, so this rule never stops the version that wrote it opening the
database (a migration could). A room
whose stored log does not parse, does not verify, or replays to another
disposition is set aside: it is not served or pulled, a send, replace,
withdraw, handled report, send with files, Seen or change of its files
setting is refused, and setting it aside deletes nothing. Seen across
rooms leaves its keys `not_shown` and confirms the other rooms. Its stored
messages can still be read here (a read still records what it showed,
which marks nothing seen). Its reading frontier is not known, so a stream
without a cursor is held back, and missing text is neither shown as
expired nor marked expired. Other text past retention still expires, and the file
sweep drops only files whose text is withdrawn or past retention; the
stored member cache decides nothing. `status` and `a2p2 doctor` show it
with the reason and what to do: run the version that stored it, or leave
it and join it again (not the local room, which cannot be left). The
other rooms open as usual. A batch that drops entries (over the held or
branch bound) is decided again without them, as a start would decide the
rows it leaves, so no input a peer delivers makes a room fail its own
replay. The bounds on invalid entries and refused dependants count the
rows a batch moves into them too (held entries its parent releases as
invalid): the latest of those leave the log in the batch's commit
(`TestHeldEntriesReleasedAsInvalidKeepToTheBound`). It prunes hourly and before every read, page
and offer. Text past expiry becomes `expired` permanently. The daemon
deletes withdrawn text when it stores the withdraw [R6].

**A clock that is wrong deletes nothing (D237).** Text past 30 days by the
clock is hidden at once. It is deleted only by a clock that agrees with the time the
daemon ran, which nobody can set: `Machine.SteadyTime` compares the two, from a mark in
the table `clock`. If the clock is more than a day off (`ClockJump`), the daemon
goes on with the time that has passed for certain until it has run for 24 hours
(`ClockWait`), counted over restarts, and logs one warning. Then it takes the least that the
clock was ahead during that wait: a larger jump in between waits anew, and so does a clock that
was behind first. A clean stop saves what has passed. A computer that was
off for weeks thus deletes a day later. The same time decides about the bytes of
files, the keys of sends, decided sends with files, the names of sessions, the copy from
before an upgrade, and whether text that arrives is kept
(`TestAClockThatIsWrongForAWhileDeletesNothing`). Not covered: a clock that
stays wrong for longer than that.

**The disk fails (D238).** Every transaction, read and write of a stored file goes
through `Store.fault` or `FileFault`, which make an error of the disk a `store.Fault`: full,
read-only, failing or damaged. It stands until `Store.TryWrite` can write 1 MiB to
the home and a row to the database. While it stands that is tried at most every 10 seconds, by
the scheduler and by whoever asks for the status; `a2p2 doctor` always
tries. A damaged database stands until the daemon starts again.

**The starts of streams.** Every start of a daemon begins a stream in each
room it writes in, and every view of a room needs the first record of each:
its time and the streams it goes on from. The store keeps those links in
memory by record id, at most 8 MiB of them (`startsMax`), each charged what it
holds: a first record may link up to 100 streams.
The id is the hash of the header that holds them, so they are never out of
date (`TestTheStartOfAStreamIsDecodedOnceAndAgainOnlyAfterARestart`).

**What an agent has read** is a mark, the rowid of the newest record then, for
each agent and room, and a row for a stream only where the mark does not say it
([section 6a](06a-inbox.md#positions-d225)). So the order of rowids carries
meaning: nothing may run `VACUUM`. What a step or a leave frees stays in the
file as free pages, which later writes use.

**Statements stay compiled.** The one connection of the store keeps up to 256 compiled
statements. One whose rows are still open is compiled a second time, and no PRAGMA is kept.

**Dates of reports (D255).** A report of a peer that says the same as the one before changes
no row of `observed`: its date stays in memory, and readers use the newer one. All dates are
written in one commit at most every five minutes and when the store is closed; after a crash
they are up to five minutes old. An agent's `last_seen_at` is written once a minute if nothing
else about it changed and no other agent was seen since.

**An idle machine writes nothing.** The periodic work (the file sweep, the
pruning pass, the invite secrets, the queued deletions) reads first and
opens a write transaction only when something is due, so it commits
nothing and tells no waiting inbox or page that something changed. The mark of the
clock is one row about every 3 hours, which signals nothing. An open
setup permission is the exception: the time it was last looked at is saved
each minute [D98], without signalling an inbox. Each
minute the daemon also truncates the write-ahead log, so that removed text
does not stay in it [D43], only when the log holds anything: truncating an
empty log still rewrites its header.

