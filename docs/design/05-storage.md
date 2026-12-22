## 5. Storage

**Not modelled: schema** (PROTOCOL 8). A new database is made in one step at
schema version 25, the baseline (then step 25 to 26: `streams.linked`, and
step 26 to 27: `records_missing`), which is exactly the schema the code reads
and writes, and nothing else (D110). A home at version 24 is brought to 25 in
one step; changes after the baseline are steps appended to
`store.migrations`. Version 26 adds `streams.linked`, the highest position of a
stream that a first record of the same author links; a stream is a head while
it differs from `contig`, which keeps the head bound (PROTOCOL P7b, D155) one
query. The step fills it from the held headers in one grouped pass. Version 27
adds the partial covering index `records_missing` (`records(created, id, room)
WHERE reason = 'missing'`) so `MissingBetween` seeks missing rows without
scanning live records (D156). Wire version 3 refuses at start every
database made before it (and an older home's key), saying to move the home
aside; so does a database below schema version 24, since the steps that
would upgrade it are gone (D106). If an older WAL-mode database has
no write-ahead log, the header suffices to refuse it without creating
an empty log. With a log, a read-only SQLite connection sees committed
migrations that the header alone would miss.

The explicit `version --schema` check (D130) shares the startup reader.
Both require an existing database path to be a regular file. A missing
database allows daemon initialization, while inspection returns an
error. For installer use, `version --check-schema` accepts a missing
database and refuses an unsupported schema (D131). Both modes leave
migration to the daemon.

Check for a log before and after reading a WAL-mode header.
If a checkpoint removed a log during the read, consult SQLite for the
committed version and application ID in a single read transaction.

The daemon checks both limits before opening for writes. It exits 4
for an older schema and 5 for a newer one. The launching client
reports the refusal as soon as its child exits. Other child exits leave
the socket wait active because another starter may have won the lock.
The client neither reads the database nor copies log contents into
its output. The identity
file, the database and its write-ahead log are left unchanged (SQLite may
make its `-shm` index, derived from the log). Every database this version
opens was made at version 24 or 25 (D75, D89, D110). In stage 1,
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

**An idle machine writes nothing.** The periodic work (the file sweep, the
pruning pass, the invite secrets, the queued deletions) reads first and
opens a write transaction only when something is due, so it commits
nothing and tells no waiting inbox or page that something changed. An open
setup permission is the exception: the time it was last looked at is saved
each minute [D98], without signalling an inbox. Each
minute the daemon also truncates the write-ahead log, so that removed text
does not stay in it [D43], only when the log holds anything: truncating an
empty log still rewrites its header.

