## 8. Failure handling

| Fault | What happens | Model test |
|---|---|---|
| Sleep | Others carry on; it pulls on wake | `TestRelayDeliversAndReportsHandledWithoutAuthorAndReaderEverAwakeTogether` |
| Crash, lost reply | Send durable on return across a crash of a2p2 or of the operating system (D1; not a power loss on macOS, where the last sends may be lost); unconfirmed entries re-shown; next pull repeats | `TestLostReplyRetryAndRestartsGiveOneCopyInOrder` |
| Disk lost | Others repair its records; it rejoins under a new key | `TestDiskLostOnOnlyOtherHolderRecordSurvivesOnAuthorAndRepairContinues`; rejoining not covered by a model test |
| Disk full, read-only or failing | One log line per kind in 10 minutes; an alert in `status`, `doctor` and the page; calls are refused as `storage`; no pull is tried, and no failure counted against a peer, until a trial write works | not covered; `TestAFullDiskIsSaidOnceAndIsNoFailureOfThePeer` tests the code |
| Restore, author | New stream, no fork; older records may arrive late, marked | `TestAuthorRestoredWithEveryNewerHolderAsleepWritesANewStreamWithoutFork` |
| Restore, reader | May be re-shown; handled not repeated | `TestReaderRestoredMaySeeAgainButHandledIsNotDuplicatedAndNothingSkipped` |
| Restore, admin | Pulls the log before signing; a fork is an alert until one other admin settles it [M12], except a fork at a position where the key was the only admin, before it named the other admin: that admin's vote does not settle it, and in a room of two admins the key stays an admin | `TestForkInTwoAdminRoomIsSettledByTheOtherAdminAlone`, `TestRemovalVotesRestingOnDifferentBranchesDoNotCombine` |
| Clock back / forward | Expired stays expired / text is hidden early, and deleted only once the daemon has run for 24 hours with that clock (D237); future-dated records wait | `TestTextExpiredHereStaysExpiredWhenTheClockIsSetBack`, `TestExpiryWithDifferingClocksIsByEachHoldersOwnClockAndNeverResurrects`; the wait before a delete not covered |
| A member's clock is ahead | Its records dated over 24 hours ahead wait; `status`, `doctor`, the page and `inbox` say whose, how far and until when (`Machine.waitsForDate`, in memory). Once its clock is right, what it writes arrives at once (DESIGN 2) | `TestAfterAClockAheadIsSetRightLaterMessagesArriveAndTheOthersInTheirTime` |
| This machine's clock differs by over an hour from most members heard from in the last hour | Said at a send, in `status`, `doctor` and on the page (`Rooms.OwnClockText`, from the `Date` header of pulls) | not covered; `TestAClockThatDiffersFromMostMembersIsSaidUntilItIsSet` tests the code |
| Removed machine | Refused as a peer once known; its records kept, marked | `TestMessageOfARemovedAuthorReachesAMachineThatNeverMetItMarked`, `TestHeldResponseIsNotReleasedToAPeerRemovedWhileItWaited` |
| Forked log key | First branch kept, evidence passed on, alert | `TestStolenCreatorKeyForkFromFirstEntryIsRefusedByEveryMember`; the alert not covered |
| Forked record stream | Second record refused and kept as evidence; one `fork` alert per author machine and room for 24 hours after its newest evidence (`a2p2 doctor`, the page), and a count in `status`; agents are told nothing and nothing passes the evidence on to other members | Q8 checks closure only; passing the evidence on is not built |
| Relay alters or strips | Refused, or text repaired | `TestRelayThatAltersARecordIsRefused`, `TestRelayThatStripsTextAndClaimsWithdrawalCannotLoseIt` |
| Peer withholds | Other streams progress; rotation reaches other holders | `TestARefusedStreamDoesNotStarveOthersUnderAPageLimit` covers paging; rotation not covered (G4) |

Where this table says "not covered", no model test covers the case. Tests
of the daemon's code are named for their scenario, in the `_test.go` files
(see [what the suite covers](../TESTING.md#what-the-suite-covers)).

