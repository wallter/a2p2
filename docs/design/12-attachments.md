## 12. Attachments

How a message carries files (requirement L1), added in 0.2.0. **[F1]** to
**[F12]** are rules of the
[delivery model](../../internal/model/delivery/FINDINGS.md#attachments)
(`attach.go` and the `attach_*.go` files) that the code is tested
against; formats are in
[Protocol section 10](../protocol/10a-transfer.md#10-attachments).

1. **The header says only that there are files.** A `message` or `replace`
   with files has one optional top-level header field, `files`: the
   SHA-384 of its manifest. Nothing else, not even a count. The manifest
   (a random salt, then name, size, SHA-384 and media type of each file)
   is content, like the text. Why: a machine admitted without history
   holds earlier headers, and headers outlive a withdrawal, so names,
   sizes and hashes in a header would reach machines that may not read
   the text. The salt keeps the hash from confirming a guessed file list.
   A malformed `files` is stored like any unknown field, kept in the id,
   and ignored when read, so machines never disagree about the room (D27).
2. **The manifest travels like a file, at once [F4, F12].** A machine that
   may read the text fetches the manifest (at most 16 KiB) after the pull
   that brought the header, on either side of it (the exchange asks the
   files part at once rather than waiting for its one-minute tick): it is
   U4's cheap first step. The first ask that finds no list is not a failed
   answer and is repeated once after 5 s, since a member may be getting
   it from an author only it can reach. A want ends a pull of its author
   held here, so it travels at once, and an agent's fetch with a wait
   keeps waiting while the file is coming. Until it arrives a
   reader sees "has files; list not here yet"; a waiting inbox holds back
   up to 1.5 s for it ([section 6](06a-inbox.md)). After 8 failed answers,
   with backoff, it is `unavailable`, and still retried every hour. A
   manifest that matches its hash but breaks a rule is `invalid` for good,
   since no holder can have other bytes, and nothing it lists is fetched.
   File bytes move only when an agent that was shown the version listing
   them asks (on the author's machine too, except the agent that wrote
   the version fetched), or the machine carries or keeps them (item 5). A download an agent asked for is
   the machine's, one per message and file: it goes on when the agent's
   wait ends or its call is cut, for at most two hours (`DownloadLife`),
   and later fetches join it; it ends with the daemon's run, so turning
   networking off stops it (`TestNoDownloadOutlivesTheDaemonsRun`). When
   no member served the file and its author only dials out, the download
   leaves a want for the author, though the fetch that asked has returned
   (`TestAnAuthorThatOnlyDialsOutIsAskedThoughTheFetchReturnedBeforeTheOthersAnswered`).
   The first download attempt gets at least a second, even for a zero
   wait. After requesting an upload, the reader subscribes to changes
   in the resolved room before it checks for the bytes again. This
   avoids a retry triggered by its own request and catches a concurrent
   upload even when the agent supplied only a hash. While a copy is
   pending, the daemon checks on room changes or every two seconds.
   Polling and retries share the original deadline.
   When the wait runs out the daemon returns the last state. An active
   download can still finish in the background.

   A relay can also report that it does not have the bytes yet. For that
   reason `coming` promises no particular sender or delivery time. The CLI
   and MCP share advice for fetches that return without a path. Only
   `fetching` says a background download is active.
   With networking off a fetch dials nobody: it leaves a want, which is
   acted on when networking is on again. At
   most 64 run or wait their turn (`TestDownloadsWaitingAreBounded`). One file moves from a machine at a time, so
   a second waits for the first (D97,
   `TestADownloadOutlivesTheWaitOfTheFetchThatStartedItAndTheNextFetchJoinsIt`,
   `TestASecondFileOfTheSameMachineWaitsForTheFirst`).
   Files that nobody waits for (a room set to `keep`, a want whose author can be
   dialled now) come at most two at a time, one from each author, beside the
   background loop: a slow computer holds up no list, want or clean-up of
   another room (`TestASlowDownloadHoldsUpNoOtherRoom`).
   While others wait, a place is given back after each file and goes to the author
   who had one the longest ago (`TestAComputerThatAnswersNothingKeepsNoPlaceForItsNextFile`).
   A holder's 429 or 503 delays requests to that holder by at most
   one hour (`HolderDelayMax`). Both `peer.retryAfter` and the download loop
   clamp remote `Retry-After` values to `HolderDelayMax`, and when a download
   is waiting only on remote back-off (no local transfer slot is full) it
   sleeps for the earliest holder's wait without waking on unrelated local
   transfer completions.
   If no holder serves a file list, a busy local slot calls for a prompt
   retry even if another holder was skipped or failed. A skipped holder
   alone also keeps a remote failure from counting against the list.
   The page fetches as
   the person's own id, so it serves a file only of a message one of its
   views (inbox, history, thread) has shown; those views mark it shown
   without marking it seen. The line of a file not fetched yet ends with
   the exact command that gets it, `a2p2 fetch` and the first 12 characters of its hash, with
   ` --as <label>` when an agent reads it and never for the person, so
   the argument is never guessed; the sha384 stays on its own line, as
   for every file, and is not repeated (D109).
3. **Content lives while the text may [F1, F8].** A machine keeps the
   manifest and the files for a message while the message's winning
   version (by header) commits to them and its text is one the machine may
   keep: not withdrawn, not past 30 days by its own clock, within its
   permission. Storing a withdraw, a replacement that does not list a
   file, passing the 30 days, learning a narrower grant or a voided
   admission deletes the bytes, partial downloads and agents' copies, which
   are scoped to the message they were authorised for (D43). The deletion
   runs in its own sweep (`SweepFiles`) after each pull, each replace or
   withdraw written here, each background tick and at start, not inside the
   record's transaction. The background loop (`files.Run`) runs on its minute
   tick even with networking off (no peer listener or transport) so offline
   sweeps, expiries and queued deletions still execute. Serving, fetching, uploading and publishing a copy
   each ask the rules again from rows when they act, and a response or
   upload asks before every read of at most 64 KiB, so a sweep that has not
   run yet widens nothing (D49). A
   replacement shares its files with whoever may read it, exactly as it
   shares its text, so nothing is carried forward silently: a replacement
   lists only files its writer lists again, and a person confirms them.
   Keeping a file means naming verified bytes held for the version being
   replaced; approval checks again that this version still wins, is still
   readable here and still lists the file, or the request fails and its
   staging goes. While a replacement's manifest is on its way, what the
   machine holds for the message stays, unserved, and never longer than an
   earlier version that lists it may be kept.
4. **Served under the text's permission [F2].** Bytes, manifests included,
   go only to a peer the sender sees as a member now that may read the
   winning version's text in the sender's view, and only bytes the sender
   holds for that message (it wrote it, or received them for it). Every
   refusal is the same 404 with the same body, decided from rows before
   any disk access. Each chunk is checked again, and an active transfer
   stops when the sender learns of a revocation. Why the second
   condition: a member that learned a hash elsewhere could list it in a
   message of its own (`TestANewReferenceToAKnownHashDoesNotWidenWhoIsServed`).
5. **Uploads from the author, and carry on request [F9].** A machine puts a
   message's files in `want` only in its answer to a pull from that
   message's author, and only when it cannot dial the author. The author
   knows its own files, so a want discloses nothing, and nobody promises
   bytes it does not hold. A want is bound to the message, the winning
   version and the hash, reserves its size, and lapses after a day or
   three answers without the bytes; the receiver takes an upload only
   from the author against a want it issued, and checks before reading
   the body. The author answers the wants of a pull from one queue per peer, one
   worker at a time, so an answer that finds the slot taken waits for it
   (not past the repeat time of a want, after which the receiver asks again;
   a repeat of a want still waiting renews its wait);
   a want queued or running, by message, version and hash, is not queued
   twice, and wants beyond 16 queued per peer or 32 queued in
   all are dropped, expired ones first. The queue is bounded and every entry expires after the repeat time, so a member that sends wants for files that cannot be served holds places only briefly; the wants are checked when they reach the front, not when they arrive. The
   transfer deadline of 10 minutes starts when the slot is taken. In a room where laptops only dial out and one member
   listens, that member is the path: asked by a permitted peer for a file
   it may keep but lacks, it answers "not yet", starts one carry job (a
   want to the author), and holds the file within its budget while the
   text lives. A lapsed job is answered "gave up" for a day, and the
   reader is told `unavailable`. The author is never carried for: it
   wrote the file, and asking for it would only hold a member's budget.
   Carry jobs and `keep` wants of one author's files that are still
   live reserve at most a quarter of the room budget, each counted at
   its full size, since bytes received are checked only when the file is
   whole, so an author that uploads part of each file or none cannot
   hold the rest; a part left by an upload goes when
   its want lapses or an edit ends the want, since nothing can finish it
   then. A want this
   machine's own agent asked for is not capped. A per-room setting has three values:
   `off`, `carry` (default, since every member already carries the room's
   text for others) and `keep` (want every file); the CLI asks for a
   change at a terminal, as for any decision of the person.
6. **Nothing unverified is exposed [F3].** The declared total must equal
   the manifest's size (at most 16 KiB for a manifest) before a byte is
   taken; a partial download is hidden; the whole must match the SHA-384,
   or it is discarded and the peer counted (`bad_file`). Permission and
   "shown this version" are checked again before a copy is written for an
   agent.
7. **a2p2 never opens a file.** It writes the verified copy, mode 0600,
   under `$A2P2_HOME/files/<room id>/` with a sanitised name and never over
   an existing file. The copy is published as a hard link from a
   temporary file, so a file system without hard links cannot take copies.
   Names are not Unicode-normalised: a combining mark becomes `_`. It does not decompress, preview, render or run it.
   Tool results say a file is data from another machine. The same agent
   fetching again the same file of the same message gets its existing copy
   back while it is still there and unchanged — its size and recorded
   identity both still match, looked at and never opened until known a
   regular file (10.8) — instead of a new ` (2)` copy (D109).
8. **Files go out as messages do; a secret waits for the person [F6, F11,
   D102].** Every send with files is staged and recorded as a request, and
   then approved at once on the path of a person's approval, so each check of
   one still runs. It waits for the person instead when they ticked "ask me
   first" for the room (read again in the transaction that publishes), when
   a file looks as if it held a secret (`looksSecret`: its directory, its
   name or suffix such as `*.env` or `terraform.tfstate*`, AI-harness/cloud
   credential paths, or a full-file streaming scan for case-insensitive key
   headers and length-checked token prefixes), when a newly staged file has
   more than one name on disk (a hard link, `Links > 1`, whose other path
   could not be checked), or when publishing is refused. The request names
   every flagged file (or the hard-linked file) in its warning. What went out alone is on the page until
   the person has seen it. The rest of this item is the same for both.
   `send` with `files`
   is refused while the room's requests are full, or while any entry is
   malformed (a `sha384:` entry the replaced version does not list, a
   relative path), before any path is touched. A refusal after the paths
   are opened and before a byte is copied (unreadable, too large, over
   the budget) comes only after every path was opened and the budget
   read. Each refusal then says its own reason — there is no such file,
   no permission to read it, not a regular file, larger than the limit,
   a device or system path, one of a2p2's own files, too many symbolic
   links, empty, not enough space (how much is needed and free) — and names the path as the
   caller gave it, escaped, with the code a staging refusal always
   carried (D107); the reason also goes to the debug log as the
   operation and the code, never the path. Each path is checked by name before anything touches
   it: on Windows only a drive letter, a colon, a separator and plain
   names pass (no UNC path, namespace, stream or device name); on Unix
   nothing under `/dev`, `/proc`, `/sys`, `/net` or, on macOS, another
   automount point — the one exception is a regular file under
   `/dev/shm`, an ordinary file in memory (D107); a directory there is
   not a regular file. Every link on the way is read and its target checked
   the same way before it is looked at. Each component is looked up in
   the directory opened before it. The file is then opened once, only if
   it is a regular file and still the entry checked, and refused if it is
   one of a2p2's own: nothing under the home but agents' copies in
   `files/`, and no file that is the same file as one in the home outside
   `files/` (the machine key, the local key, the database, a blob), a hard
   link included. Approval checks a pending request again, by its path
   and by the bytes of the keys, so one an older binary staged from them
   is not sent. Sizes, the path shown and the bytes staged come from that
   handle. The same bytes listed twice are listed once. At most four sends
   stage files at a time. The request shows each path as resolved from the opened file, in full,
   with control, bidirectional and invisible characters escaped
   (`EscapeDisplay`, PROTOCOL 10.8), its size and
   SHA-384, the room, the recipients, and for a replacement which message
   it replaces. A file with several names on disk is said to have them:
   the path shown is only the name opened. The CLI and the page show the whole text, every line
   escaped. The page shows who asks, what is sent and to whom, and folds the request's
   sentence, the ids, the digests and the terms under Details. Both send back the terms digest they showed; an approval
   without it or with other terms is refused (`terms_changed`) and
   decides nothing. There is one way to approve a send with files
   (`Files.approveSend`, with the terms; `Surface.Confirm` also checks,
   inside the transaction that publishes, that the members its text was
   built from have not changed since it was shown); the general confirm
   path can only decline one. For "everyone" the terms bind the set of members
   when the agent asked (a digest of their sorted keys) and show its
   size; an implicit reply's terms name the parent's author it goes to;
   a replacement's terms and display name the audience of the message
   it replaces (a reply sent to everyone stays a send to everyone). If
   the member set, read in the publishing transaction, differs from the
   one approved, nothing is sent and the request ends `terms_changed`.
   The whole record is built and checked when the agent asks, before
   anything is staged, and again at approval before any byte is copied
   into place; a publication that still fails queues the blobs it wrote
   for deletion in the same step, counted against the budget until they
   are removed. Every queued blob, part of a dropped download, copy handed
   to an agent and staged send of a declined or failed request carries its
   size and counts until its file is known absent: from the removal itself where a removal is not
   known durable until a start, and again whenever a run or a start finds
   the file there and cannot remove it. The request's expiry is checked by
   the store's clock before any byte is copied into place and again in the
   publishing transaction. Fresh request listings hide file-send requests
   once their 24-hour staging life has elapsed, and expired file-send
   requests do not count toward the per-room pending request cap; a valid
   confirmation submitted from an earlier view before the periodic sweep
   runs can still settle the request as `declined` with reason `expired`
   (`expired: nobody confirmed it within a day`) after its shown text and
   approval terms validate. A replacement's eligibility is decided by the clock read
   in the publishing transaction. Approval re-checks the staged digests and sends them;
   the source is never read again. Declined, expired after 24 hours,
   failed, or after this machine's own admission is voided, nothing is
   written and staging is deleted. A send that waited leaves a result
   in the sender’s inbox until confirmed. An automatic send already
   returned its result. The person can review the 50 newest undismissed
   automatic sends and dismiss them independently.

   Reopening any part, held blob or staged file walks the store root
   component by component without descending symbolic links and opens the
   leaf without following links or blocking on non-regular files (such as
   FIFOs), so a link or FIFO planted in place of a part, blob or staged
   file goes unread and untouched.
9. **Bounds and cleanup [F7, F10].** At most 8 files per record, 256 MiB
   per file, 1 GiB of held, partial, staged and copied bytes per room and 4
   GiB per machine. A reference over a limit is refused before anything is
   scheduled; the budget is reserved at the declared size before the first
   byte. Text output from `a2p2 status` shows held bytes against the machine
   and each displayed room budget. At 90% or more it warns and points to
   `a2p2 help files`; a nearly full room stays visible even when quiet, also in `--json`.
   `a2p2 status --all` includes every room. The help topic covers sending,
   fetching, limiting future transfers and automatic cleanup. Send notes use the
   same threshold. Each computer accounts separately. A new download and
   its published copy can each need the full size. At `too_large` the reason
   names the step and, when available, the limiting budget and bytes needed
   and free. The page points to Details. The CLI and MCP point to file help.
   One transfer per peer per direction and 8 in all, with a total
   time limit and a minimum rate, under limits separate from pulls. Bytes
   and their directory are synced before the row that makes them live (on
   Windows a directory cannot be synced from Go, so a2p2 relies on NTFS's
   journal and repairs at start what a crash can lose); a
   send's record and its file rows commit in one transaction after its
   bytes are safe, so a send is never published without them. Temporary
   files have a recognisable name, `.a2p2-tmp-` and 24 lowercase
   hexadecimal characters; only a name of exactly that form counts as one.
   The snapshot a page download serves is such a file directly under
   `blobs/`, never in the system's temporary directory, so one a crash
   leaves is removed at the next start. At most `maxSnapshots = 4` snapshots
   are copied and verified concurrently; a fifth download waits until an active
   snapshot finishes copying (releasing the slot before streaming to the
   browser) or its request context is canceled, and a canceled copy stops and
   removes its temporary file. Deletions are by rows, queued in the
   sweep transaction that decides them (item 3), and never remove a path a live row
   names; a copy's deletion removes only the file a2p2 linked there (by
   its file identity), and an entry leaves the queue only after its
   directory sync succeeds, even when the path is already gone. A start
   completes the queue, drops every partial transfer, which starts again
   from zero, and removes only what carries a name a2p2 generates (a
   blob, a part, a request's staging, a temporary file) that no row
   names; where that removal of a blob or a part fails the file is queued
   like any other failed removal, with its size and room (a part, at least
   what its live want declared), so it counts against the budgets and the
   sweep retries it (D87); a temporary file or a numbered file of an orphan
   staging directory is not queued. Any other file under `blobs/` is left and
   counted in `status` as unknown, with the total of their sizes
   (`unknown_bytes` in `status --json`). An orphan staging directory loses only the files a2p2
   names there; if anything else is left, it and the directory stay and
   are counted. Where a directory cannot be synced (Windows), a removal
   stays queued until a start finds its path gone; an entry whose path
   holds a file a2p2 did not publish is finished at once. Bytes are never adopted unverified: a file already at a
   blob's path is hashed before it counts as that blob, and replaced by
   the verified bytes if it does not match; a start hashes every held
   blob and removes one that fails, to be fetched again. A held blob the
   start could not examine (any error but its absence) keeps its row and
   is hashed, through the handle that serves it, the first time it is
   opened; it is served only if it matches. Serving does not otherwise
   hash again. A request names the file's hash in its path, so a fetch,
   a list fetch and a carry go only to the author or a member this
   machine can affirm may read the message and its winning version, by
   the rule the serving side applies, asked again immediately before
   each request (a fetch holds a lease on it). The clock for a promotion,
   and for choosing the wants of a pull answer, is read inside the
   transaction; a want past its life is not advertised before the sweep
   lapses it. Answers from a machine that is no longer a member do not
   count in a fetch's state. Permission is decided once under one view
   of membership and rows, held by the transfer and asked again in the
   transaction that makes bytes or a copy live. A commit that changes a
   room's membership is counted from before the commit until its new
   state is published in memory, and a decision waits while one is in
   progress, so no lease is taken against membership older than the
   database; each fetch writes and checks a new copy.

**Who can reach whom.** Text and files take the same connections; what
files add is item 5.

| Author | Reader | How the file arrives |
|---|---|---|
| listens | listens or dials out | the reader fetches from the author |
| dials out | listens | the answer to the author's pull carries the reader's `want`; the author uploads (`TestAReaderThatListensGetsAFileFromAnOutboundOnlyAuthorByUpload`) |
| dials out | dials out, one member listens | the listener wants the manifest and then, asked by the reader, the file, from the author's next pull; the reader fetches from it (`TestInARoomWithOneListenerAFileFromAnOutboundOnlyAuthorReachesAnOutboundOnlyReader`) |
| dials out | dials out, no listener | no path, as for the text |
| asleep or gone | any | any member that fetched, carried or keeps it and can be dialled; otherwise `coming` until a want lapses, `unavailable` from every member asked (`TestAFileWhoseOnlyHolderIsGoneIsUnavailableAndTheReaderIsToldSo`) |
| any | asleep | asks when it wakes |
| networking off | any, or any and networking off | nothing moves to or from that machine |

The listener does not help when it is set `off`, when the file is over its
budget, or when it may not read the text; the reader is then told
`unavailable` (`TestWithCarryOffTheListenerAnswersNotHeldAndTheFileStaysUnavailable`,
`TestAListenerOverItsBudgetDoesNotCarryAFile`,
`TestAListenerThatMayNotReadTheTextNeitherCarriesNorReceivesTheFile`). A
copy held only by a machine nobody can dial, other than the author, is
not reachable (`TestAWantGoesOnlyToTheMessagesAuthorNeverToAnotherHolder`);
under `carry` the listener asked first already holds it. A reader is told
`here`, `partial`, `fetching`, `coming`, `not asked`, `fetchable`, `unavailable` (who
said no or gave up, when), `list pending`, `list unavailable`, `list
invalid` or `gone` and why.

**Replacements.** A replacement without files drops the files. Files
follow the winning header; when a newer header arrives without readable
text, the reader is told the files are gone (`why: live`).

**Limits, said plainly.** The confirmation, where it applies, is a guard
rail (P3): an agent running as the same user can call `confirm` itself, or
read a file and paste it as text, and the check for secrets finds only what
looks like one. A send with files that waits tells the agent only the request and
that it waits, and a path that cannot be staged is refused with the
reason it cannot and the path as the agent gave it (D107) — the agent
already gave the path, so it learns nothing it did not know; its other
tools could tell it a path can be staged at all anyway. Below the request limit, a
send that fits raises a request the person sees and one that does not
fit is refused, so an agent can learn roughly how large a file is, and
each guess that fits shows the person a request naming the file. Withdrawing after others
fetched removes the copies a2p2 keeps; a copy an agent moved or changed is
out of reach (a copy is known by its file number and modification time).
A removed machine keeps what it fetched (T5). F2 binds honest machines: a
member holding bytes can hand them to anyone. A member that may read a
message can tell from the answers ("not yet", "gave up") whether a
listener carries or keeps; machines that may not read it cannot. A
refusal's timing is not made equal: a member that may read a message can
tell from how long a `not_held` takes whether this machine holds its
header. After a revocation, one buffer may still be written in the 25 ms
the lease takes to cut a response: bounded, and less than a machine that
has not yet learned of the revocation serves (T5). Likewise a fetch asks
its rule immediately before each request; a removal that commits between
that check and the request's write is ordered as if it arrived a moment
later. Every version of one
message that carries the same commitment shares its list, since the hash
makes the content identical. A path to attach is walked one component
at a time, each looked up in the directory opened before it and opened
only if it is still the entry checked. On Unix each open is an `openat`
with `O_NOFOLLOW` (and `O_NONBLOCK`), and the handle's device and inode
are compared with the look before anything is read, so a directory or a
link swapped in on the way after its check is refused and its target is
never opened. On Windows the walk uses `os.Root`, which follows such a
link inside the directory before the identity check refuses it. Links are read and checked before they are followed; the person
is shown the path of the file actually opened. A network file system the
person mounted, or a drive letter mapped to a share, is used as any
local path: on Windows the handle of such a file reports
`\\server\share\...`, which is taken only for a path that began with a
drive letter the system reports as a network drive.
A cloud placeholder file can download its bytes when read. A process that can write inside the home can race a2p2's own
file operations: the home is the person's. On Windows a power loss can
undo a rename that was not flushed; a start reconciles, and a blob that
is gone is fetched again. An upload goes only to a machine that asked
for that file by hash, so a member removed at that instant learns nothing
from it. While an approved send is being published, its staged file is hashed and
gets a second name in the blob folder: a hard link, or, where the file
system has none, a copy that needs its size again (D256). Pulls may wait
until that finishes. The staged name goes when the record is stored. A send
declined or expired after approval's first check of its expiry can still
put its files in place, which are then removed; one already expired
when approval starts puts nothing there. On Windows a download's snapshot
still open at a start cannot be removed then and is left for a later
start.
Attacks on the program that later opens a file
are out of scope, since a2p2 opens nothing.
