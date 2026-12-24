## 10. Known gaps and limits

These are the design review's findings. See
[Requirements section 6](../REQUIREMENTS.md#6-limits-in-plain-words) for the
user-facing limits.

| Skipped test | Response |
|---|---|
| `TestAuthorLearnsOfCopiesOnMachinesItNeverMet` (G1) | Accept: copies only from direct contact |
| `TestNewcomerWithoutHistoryIsNotHandedPostsItsAdmitterHadNotSeen` (G2) | Accept as the stated T3 exception |
| `TestBranchUnderAMessageIncludesRepliesBelowAMissingReply` (G3) | Accept for stage 1; the thread view lists them |
| `TestWithholderThatUnderstatesWhatItHoldsIsDetected` (G4) | Accept; rotation narrows it |
| `TestCopyReportsDoNotOutliveAHolderRestoredToBeforeTheCopy` (G5) | Accept; reports carry dates |
| `TestWithdrawThatOnlyTheRemovedAuthorHoldsStillReachesMembers` (G6) | Accept: what a removed machine wrote that no member still allowed to relay fetched is lost |
| `TestAMoreRestrictiveGrantLearnedLaterDoesNotTakeBackTextAlreadyShown` (G7) | Accept; a notice is to be modelled next |
| `TestStolenKeyCanSecondAVoidedPromotionVoteAndThenJoinTheRemoval`, `TestStolenKeyCanSecondAForkingKeysVoidedRemovalAndThenJoinTheRemoval` (members gap 4) | Accept; no rule can refuse it |

Members gap 1 is closed by [M12]; gaps 2, 3 and 5 are passing tests of
stated limits; gap 6 is open (below).

What remains partly resolved, as REQUIREMENTS section 6 limits:

| Finding | Limit |
|---|---|
| Removed machine's posts relayed by a stale member, marked; offers before a removal is known | "Removal is not instant" |
| Restored admin pulls from a stale peer and reuses a position | "An admin machine restored from backup must catch up…" |
| A sole admin's fork never settles, nor does a fork at a position where the key was the only admin when the other admins' roles rest on its grants from there (members rule 12) | "While a room has had only one admin, that key is the room" |
| A database holding a kept entry by a key never named in an admin grant (an earlier version accepted one; no honest machine signs one) replays it as invalid, and `Rooms.replay` sets the room aside. During a rolling upgrade an older peer still accepts such entries, passes them on, advertises them as log heads and names them as parents: a newer machine refuses them, so an entry the older peer signs naming one is invalid here, and the older peer's heads do not let this machine catch up from it (pull before signing) | The room must be rejoined; no migration rewrites the stored dispositions. Upgrade every machine of a room before relying on the rule |
| A member that has seen an admin grant naming it (one waiting for a second admin's vote, or a removed admin) can sign entries without effect along its chain, any number at a settled position of its own fork, and so enough accepted heads that an admin's next entry would name more than 64 parents and cannot be signed (members gap 6) | Open. Keeping at most 8 at such a position, and signers leaving such entries out of their parents, were both rejected (machines diverge; a readmission is refused; pull pages stall). Every batch is also decided under the daemon-wide `Rooms.mu`, so per-room locks are the follow-up that limits its cost to that room |
| A database where an earlier version settled such a fork replays it differently: `Rooms.replay` finds a disposition other than the stored one and sets the room aside (quarantine) | No migration rewrites the stored dispositions. The room's messages can still be read here, and the version that stored it (same schema) opens it as before. Otherwise leave it and join again with a new invite: `room leave` deletes the room's data on this machine, including messages held nowhere else ([storage](05-storage.md), [leaving](07-trust-changes.md)) |
| Repeated restores leave too many branches | [Section 6](../REQUIREMENTS.md#6-limits-in-plain-words) gives the write and admission limits. The delivery model has no link limit. |
| A machine restored to a copy in which the peer asking it is not yet a member refuses that peer until it has caught up by its own pulls; if it knows no current member, it cannot | It joins again with a token (`TestARestoredServerPagesTheLogFromAMemberThenServesANewPeer`). See section 6 |
| Two records signed by one author at one position look equal in summaries, so machines can hold different branches unnoticed and a copy report for that author can be wrong | Only a faulty or dishonest author machine can do it, since a restore starts a new stream (`TestKnownGapForkedStreamsLookEqualAndGiveAWrongCopyReport`) |
| A removed machine is not told; its pulls are refused with an answer that says nothing | It sees refusals from every member; `poll` on its invite says `removed` (PROTOCOL 5.3) |

Open: P3 against a same-user agent, which can also use or give a setup
permission (D98); stream state grows until compaction is
designed (1,920 streams per 64-machine room after 30 days, from 64
machines of the delivery model, not real nodes;
`TestStreamCostForSixtyFourMachinesOverThirtyDays`, which runs with
`A2P2_MODEL_DEEP=1`; the real-node size test seeds 62 authors, 1,860 streams); one pull per peer for
all shared rooms may be needed at 100 rooms; posting policy (T6) is
deferred to stage 3 and needs a new entry kind [M14].

Whoever can edit the home is the user: editing the recorded networking
decision by hand can widen the listener, and no check here is meant to
stop that.

The loopback web page caps concurrent TCP connections (`uiMaxConns`, 64):
another local user on a shared host can hold all 64 slots and stall the web
page while they hold them, without affecting the Unix socket API or peer
networking (D154).

A receiver that holds 16 heads of an author stores a branch only with the
merge that links it in one page or offer (D155). If the branch is longer
than one page (512 records), it is cut before its merge and stays missing.
Honest writers link what they hold, so this takes about 16 unmerged
restores of one machine. A later fix would stage records across pages.

A send with files copies, hashes and syncs each staged file while it holds
`Machine.mu`, which every local send needs, so other sends wait: about a
second for each 268 MB sent. Accepted for now. A safe fix copies to a
uniquely named temporary file and hashes it with no lock held, then takes
`Machine.mu`, then `fileMu`, renames the file and writes the record.
Putting the blob at its final name before those locks is not safe: the
trash pass can delete it before the database names it. The architecture
test that finds these functions by name must then fail when one is missing.

The store keeps one SQLite connection on purpose. `Store.tx` moves the
version counters before it commits, so with a second connection a reader
could see the new version, read the old rows and miss the change.

**Tested sizes.** Synthetic homes on one computer (`internal/scale`): 3 machines, 500 rooms,
400 agents and 50,000 messages. There a send takes about 0.1 s, an empty inbox 0.1 to 0.3 s,
a search 1 s, and the web page 1.7 s after each message. The daemon uses 120 MiB of memory.
The database has 1.2 GB, of which 750 MiB are read positions (agents times streams). A new
machine fetches a room of 50,000 messages in about 15 s on a fast link. With 50 quiet rooms
a machine uses 20 s of processor time an hour among 3 machines, about a minute among 30.
Larger homes are not tested.
