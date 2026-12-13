## 10. Attachments (continued)

### 10.8 Where bytes live, names and schema

| Path (under `$A2P2_HOME`, directories 0700) | What |
|---|---|
| `blobs/<room id>/<sha384>` | verified bytes and manifests, 0600; never handed to agents |
| `blobs/<room id>/part/<message id>/<sha384>` | a download for that message |
| `blobs/.staging/<request id>/<n>` | a send waiting for a person |
| `files/<room id>/<name>` | the copy written for an agent, for one message, 0600 |

Staging is refused while the room has 32 requests of this machine
waiting, before any path is touched. Staging refuses, before any I/O, a
Windows path that is not a drive letter, a colon and a separator followed
by names: so a UNC path, a `\\?\`, `\\.\` or `\??\` namespace, a colon
after the drive (a stream, `NUL:`), a wildcard and a reserved device name
in any component (CON, PRN, AUX, NUL, COM0 to COM9, LPT0 to LPT9, the
superscript COM and LPT names, CONIN$, CONOUT$, CLOCK$). On Unix it
refuses by name a path under `/dev`, `/proc`, `/sys`, `/net` and, on
macOS, `/Network`, `/home` and their `/System/Volumes/Data` forms. It
walks the path one component at a time, each looked up in the directory
opened before it; it reads each link on the way and checks its target
the same way before looking at it; it opens the last component once,
only if it is a regular file and still the entry checked (non-blocking on
Unix); it refuses a walk through the home other than into `files/` and a
file that is the same file as one in the home outside `files/`; and it
copies and hashes from that handle. On Windows a handle path
`\\server\share\...` is taken only for a path that began with a drive
letter mapped to a network share. The same bytes listed twice are listed
once.
The path shown is the one the system reports for the open handle, with C0,
C1, U+200E, U+200F, U+061C, U+202A to U+202E and U+2066 to U+2069 written
as `\u{…}`. A copy's name is the manifest's `name` sanitised as before
(not Unicode-normalised; outside letters, digits, space and `._-+()`
becomes `_`, so a combining mark becomes `_`; no leading
or trailing dots or spaces; Windows reserved names prefixed; 200 bytes;
`O_EXCL` through an `os.Root`; ` (2)` for a clash). A copy is deleted with
its message only if the file at its path is the one a2p2 linked there
(the file identity recorded when it was published: device, inode and
modification time, or volume, file index and last write time; a copy the
agent changed is left alone). The same agent fetching again the same file
of the same message gets its existing copy back while it is still there
and unchanged — its size and recorded identity both still match, looked
at and never opened until known a regular file (10.8) — instead of a new
` (2)` copy; otherwise each fetch writes a new copy and the agent's
earlier copy of that file is queued for deletion.

Staged bytes are counted from the pending request's draft, and a request
being staged holds an in-memory reservation; no `files` row is made for
them.

Storing [F10]: bytes are written under a temporary name
(`.a2p2-tmp-<random>` in the same directory), synced, renamed, and the
directory synced, before the row that makes them live commits. A send's
record, its `file_sets` row and its `files` and `file_for` rows commit in
one transaction after its bytes are safe; if they are not, the send is
not published and the request still waits. A copy's row commits first,
marked `writing`; the copy is written under a temporary name, synced,
then published as a hard link to its final name (which never replaces an
existing file, on any system), and the row is marked done, with the
permission asked again in that transaction. A file system
without hard links cannot take copies. On Windows a directory cannot be
synced from Go: a2p2 relies on NTFS's metadata journal there and repairs
at start what a crash can lose. Deletion is by rows and runs in its own sweep (`SweepFiles`) after each
pull, each replace or withdraw written here, each background tick and at
start, not inside the record's transaction. Serving, fetching, uploading
and publishing a copy each decide under one view of the membership and
the rows, hold that decision while they run and ask again before every
read of at most 64 KiB once anything was committed, so a sweep that has
not run yet widens nothing. The sweep drops the rows that the rules no
longer allow and queues their paths in `file_trash`; the queue runs after
commit and on each file tick, keeps an entry whose removal or lookup
failed, and skips, and removes from the queue, any path a live row names
again (bytes acquired again for another message are never unlinked). A
start drops every `file_parts` row and its file (a transfer cut by a
restart starts again from zero), runs the queue, removes every
`.a2p2-tmp-` file, every file under `blobs/` with no row and every copy
still `writing`.

**Schema (migration 13).**

| Table | Columns | Keys |
|---|---|---|
| `file_sets` | `room`, `record`, `manifest` (the header's hash), `ok`; filled when a record is stored and by the migration from records already held | (`room`,`record`) |
| `file_items` | `room`, `record`, `n`, `sha384`, `name`, `size`, `type`; filled when the manifest is verified | (`room`,`record`,`n`) |
| `files` | `room`, `sha384`, `size`, `state` (`held`) | (`room`,`sha384`) |
| `file_parts` | `room`, `msg`, `sha384`, `size` (reserved), `have`, `at` | (`room`,`msg`,`sha384`) |
| `file_for` | `room`, `sha384`, `msg`, `how` (`sent`, `received`, `local`: usable here, never served) | (`room`,`sha384`,`msg`) |
| `file_obs` | `room`, `msg`, `sha384`, `peer`, `answer`, `at` | (`room`,`msg`,`sha384`,`peer`) |
| `file_wants` | `room`, `msg`, `version`, `sha384`, `author`, `size` (reserved), `at`, `tries`, `lapsed_at`, `list` (the want is for a manifest), `sent_at` (when it last went out, to pace repeats); a want or a carry job (10.4, 10.5) | (`room`,`msg`,`sha384`) |
| `file_lists` | `room`, `record`, `state` (`invalid`, `unavailable`), `fails`, `next_at` | (`room`,`record`) |
| `file_copies` | `room`, `msg`, `sha384`, `agent`, `path`, `state`, `size`, `tmp` (so a start removes only files a row shows a2p2 wrote) | (`room`,`path`) |
| `file_trash` | `path`, `at`, `kind`, `room`, `msg`, `sha384`, `size` (so the queue can tell whether a live row names the path again and whether a copy is still the file written) | `path` |
| `room_files` | `room`, `mode`, `decided_at` | `room` |
| `requests` | adds `draft` (text, to, reply_to, replaces, files) and `terms` | |

Migration 14 adds `file_copies.ident` and `file_trash.ident` (the
published copy's file identity) and `file_trash.unlinked` (removed, its
directory not yet synced; retried at a start, as on Windows).

### 10.9 Threats

| Threat | Answer |
|---|---|
| Names, sizes or hashes reaching a machine that may not read the text | only a salted commitment is in the header; the manifest is served under the text's permission and deleted with it (F1, F2) |
| A member serves or uploads wrong bytes | declared total checked first; whole-file hash (F3); deleted, `bad_file`, next holder |
| An unasked upload, or one from a machine that is not the author | 404, nothing stored, decided before the body is read (F9) |
| Wants disclosing a file to a machine that may not read it | a want goes only to the message's author (F9) |
| Two carriers waiting on each other | a carry job wants only from the author, and lapses (F9) |
| A huge, slow or never-ending transfer | refused over the limits before scheduling; budget reserved; 8 MiB a response; 120 s per response and 64 KiB/s; one transfer per peer per direction, 8 in all; limits separate from pulls |
| Telling refusals apart | one 404, one body, decided from rows (10.3) |
| Path tricks in `name` | never a path (10.8) |
| Swapping the file during confirmation | staged from one open handle; approval checks the staged digest, never the source |
| An agent told to attach a2p2's own key or database | refused at staging, by a walk through the home and by file identity, a hard link to a nested file included; a request staged by an older binary is refused at approval |
| A path that makes the machine connect out before approval | refused by name before any I/O, links on the way included (10.8) |
| An author that never uploads, or uploads part of each file, holds a carrier's budget | its own requests start no carry job; one author's live wants, each counted at its full size, reserve at most a quarter of the room budget; a part goes when its want lapses or an edit ends it (10.5) |
| A path that hides its end | shown in full, controls and bidi characters escaped |
| A member lists a hash it may not read in its own message | served only for the message the bytes are held for (F2) |
| A withdraw after others fetched | every member that learns deletes bytes, parts and copies; active transfers stop (F1, F2) |
| A crash during a write or a deletion | bytes before rows, one transaction for a send, a trash queue that skips live paths, a start-up sweep (F10) |
| An agent sends a file without the person | not through `files` (F6); as a guard rail only (DESIGN 12, limits) |
| Archive bombs, malicious documents | out of scope: a2p2 opens nothing |

### 10.10 Tests

Model tests (`internal/model/delivery/attach_test.go`):
`TestAFileIsSentOnlyAfterAPersonApprovesTheBytesStagedWhenTheAgentAsked`,
`TestAStagedSendExpiresAfterADayAndASelfVoidDropsIt`,
`TestAReaderGetsTheListAtOnceAndTheBytesOnlyWhenItsAgentAsks`,
`TestAReaderIsToldAMessageHasFilesBeforeTheirListArrives`,
`TestAMemberServingWrongBytesIsRefusedAndAnHonestHolderStillServes`,
`TestAResumedFetchContinuesFromAnotherHolderAndChecksTheWhole`,
`TestAFileWhoseOnlyHolderIsGoneIsUnavailableAndTheReaderIsToldSo`,
`TestAMachineSetToKeepFilesServesThemAfterTheAuthorIsGone`,
`TestInARoomWithOneListenerAFileFromAnOutboundOnlyAuthorReachesAnOutboundOnlyReader`,
`TestAReaderThatListensGetsAFileFromAnOutboundOnlyAuthorByUpload`,
`TestWithCarryOffTheListenerAnswersNotHeldAndTheFileStaysUnavailable`,
`TestAListenerOverItsBudgetDoesNotCarryAFile`,
`TestAListenerThatMayNotReadTheTextNeitherCarriesNorReceivesTheFile`,
`TestAnUploadNobodyAskedForIsRefused`,
`TestWithdrawDeletesAFileItsListAndAnyPartOrCopyOnEveryMachineThatLearnsOfIt`,
`TestAWithdrawBetweenTwoPartsOfAFetchStopsTheRest`,
`TestAReplacementListsOnlyTheFilesItsWriterListsAgain`,
`TestAnAgentMayNotFetchAFileOfAReplacementItWasNotShown`,
`TestAFileExpiresWithItsTextByEachHoldersClock`,
`TestANewcomerWithoutHistoryGetsNeitherTheListNorTheBytesOfAnEarlierFile`,
`TestANewReferenceToAKnownHashDoesNotWidenWhoIsServed`,
`TestARemovedMachineIsNotServedAFile`,
`TestAFetchOverTheRoomsBudgetIsRefusedBeforeAnythingMoves`,
`TestAManifestThatMatchesItsHashButIsInvalidIsInvalidForGoodAndNothingIsFetched`,
`TestAManifestThatDoesNotArriveIsUnavailableAfterBoundedTries`,
`TestAVoidedAuthorsFilesAreDeleted`,
`TestANarrowerGrantLearnedLaterDropsTheFilesItHides`,
`TestACrashBetweenWritingAFileAndItsRowLeavesNothingAfterTheRestart`,
`TestACrashBetweenDroppingAFileAndDeletingItCompletesTheDeletionAtTheRestart`,
`TestAWantGoesOnlyToTheMessagesAuthorNeverToAnotherHolder`,
`TestAnUploadFromAMachineThatIsNotTheAuthorIsRefused`,
`TestAWantTheAuthorDoesNotAnswerLapsesAndTheReaderIsToldUnavailable`,
`TestACrashBeforeASendsBytesAreStoredPublishesNothing`,
`TestAQueuedDeletionNeverRemovesBytesALiveRowNames`,
`TestACrashWhileWritingAnAgentsCopyLeavesNoTemporaryFile`,
`TestKeepingAFileFailsIfTheReplacedVersionChangesBeforeApproval`,
`TestBytesKeptForAPendingReplacementEndWithTheOldVersionsExpiry`,
`TestRandomSchedulesWithFilesKeepTheAttachmentRules` (every transfer is
checked against the sender's view and the true grants when it happens,
and every upload came from the author).

Code tests are in `internal/node` (`files_test.go`, `files_compat_test.go`,
`files_differential_test.go`, `files_memnet_test.go`, `files_review_test.go`),
`internal/store` (`files_test.go`, `stage_unix_test.go`) and
`internal/mcpshim` (`TestToolsGolden`, `TestToolDefinitionsFitTheTokenBudget`
at 3,976 bytes). The scenarios above run there over the in-memory
transport and are compared with the model by a differential test. Fault
matrix rows are in [TESTING.md](../TESTING.md) and rows in
[TRACE.md](../TRACE.md).

### 10.11 Properties of the implementation

These are properties of the code, not of the model; each is listed once
with the test that holds it.

| Property | Test |
|---|---|
| Every refusal on the file route is the same status and body whatever its reason | `TestEveryNotHeldAnswerIsTheSameBytes` |
| A response or upload in progress stops when the sender commits a withdraw, replacement, removal, narrower grant or void that ends it | `TestARevocationStopsATransferInProgress` |
| Staging opens the path once, refuses a non-regular file after opening (a FIFO, a device, a directory), and copies from that handle | `TestStagingCopiesFromTheHandleItOpenedAndRefusesAFifo` |
| Staging reads and checks each link before following it, and opens only the entry it checked (on Unix without following a link at the open) | `TestStagingNeverFollowsALinkAtTheLastComponentWhenItOpens`, `TestADirectorySwappedOnTheWayAfterItsCheckIsRefused`, `TestALinkSwappedInAfterTheLookIsNeverOpened`, `TestAPathUnderAnAutomountOrDevicePointIsRefusedBeforeAnyIO`, `TestAFileOnADriveLetterMappedToAShareIsStagedAsALocalFile` (the rule; Windows unverified) |
| The Windows name rule refuses every form but a drive and plain names | `TestAWindowsPathOfAnyFormButADriveAndPlainNamesIsRefusedByNameBeforeAnyIO` (the rule, run on every system; the open is unverified on Windows) |
| a2p2's own files are never staged, nor sent from a request staged before this rule | `TestASendCannotAttachTheMachineKeyOrDatabaseEvenThroughAHardLink`, `TestAnAgentCannotAttachTheMachineKeyOrTheDatabase`, `TestARequestStagedFromTheMachineKeyBeforeTheFixIsNotPublished` |
| The approval display shows the resolved path in full with controls and bidirectional characters escaped, and the replaced message | `TestTheRequestEscapesBidiCharactersInThePathAndNamesTheReplacedMessage`, added with the surfaces (10.6) |
| One transfer per peer per direction, 8 in all | `TestFileTransfersAreLimitedPerPeerAndInAll` |
| 120 seconds per response and 64 KiB/s over 30 seconds | `TestASlowTransferIsCut` |
| Offsets are parsed and checked before arithmetic | `TestAnOffsetPastTheSizeIsRefusedBeforeArithmetic` |
| File transfers never delay pulls | `TestPullsAreAnsweredWhileFilesTransfer` |
| Bytes and directory synced before the row; a send published only with its bytes; temporary files swept at start | `TestAStartRemovesTemporaryFilesAndFilesWithoutRows` |

