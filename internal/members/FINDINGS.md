# Membership model: findings

Written 2026-11-23 by the sub-agent that built this package (Claude Opus),
saved by the project lead. Built as `internal/model/members`; promoted to
`internal/members` in step 2 (docs/DESIGN.md section 9). The rules are
`resolve.go` (the pure function), `machine.go` (what one machine accepts),
`adapter.go` (verified `core` entries in, with the signed-bytes id
as its id function) and the tests beside them; `model_test.go` holds the
model's hash id. Below, `Resolve` and `ResolveRoom` mean the unexported
`resolve` (only the tests use it) and `resolveRoom`; the daemon calls
`members.ResolveRoom(root, []*core.VerifiedEntry)`.

## Rules as implemented

Revised after an independent review found that a second removal of a
re-appointed admin could empty the room (the review is kept in the
project's working notes, not in this repository).

1. A room starts with one create entry. Its author is the first admin and has
   no other lasting power. A machine is pinned to its room's create and
   refuses any other; `ResolveRoom(root, entries)` gives every other create,
   and what depends on it, no effect with a reason instead of an empty room
   (`TestSecondCreateIsRefusedAndDoesNotEmptyTheRoom`). `Resolve` without a
   root still finds no room in a set with several creates.
2. Every entry is judged against what its author had seen. The author must
   have been an admin there, and the change must make sense there.
3. One admin alone can add a machine or remove a non-admin.
4. Making or removing an admin needs matching entries from two different
   admins, unless the signer was the only admin in what it had seen. Removing
   a machine that is being made an admin at the same time also needs two.
5. A machine's vote on its own removal does not count. A fork it signed
   does (rule 12).
6. Removals that count are never cancelled. Simultaneous mutual removals that
   each have two signatures both stand.
7. A removal is one event. An entry has seen it once it has seen enough votes
   to complete it.
8. A machine is a member if some add of it had seen every removal of it that
   counts. So a removal beats a concurrent add, and an add made knowing of
   the removal brings the machine back.
9. A removal, once complete, is closed. A removed admin's adds and admin
   grants stand only if one of its removers had seen them take effect. Votes
   that had already seen the removal complete change nothing. A further
   vote made without knowledge of the completed removal can only add to what
   stands, never take away. A grant vote that was still waiting for a second
   admin when its signer was removed cannot be revived. A grant voided once
   stays void. The removed admin's own removals still count. Entries carry
   no cut-off field.
10. A grant counts only if its author's admin role came from grants that
    counted. Removals by such an author still count.
11. The local layer checks an entry's chain (its previous entry is its
    author's, one position back) before reserving its position, so a
    malformed entry reserves nothing, is not passed on and is never fork
    evidence (`TestMalformedChainEntryReservesNoPosition`). It keeps the
    first of two valid entries one key signed at one position. It refuses the second and everything that depends on it, and
    keeps and passes on both as evidence. Once the forking key has been
    removed as an admin, a machine accepts both branches and rule 9 decides.
    The removal is one that took effect and that neither fork entry had
    seen complete, as the resolver counts a quorum (the fork is the key's
    own vote, so a fork that completes a pending removal is settled by
    it, and late votes for an earlier removal settle nothing), so a re-admission and re-promotion arriving in the same batch
    does not keep the fork open
    (`TestForkSettledWhenRemovedAsAdminThoughRePromotedInOneBatch`), and a
    fork the key signs after a removal it had seen waits for a later one
    (`TestAForkSignedAfterReadmissionWaitsForANewRemoval`).
    A settled fork stays settled: what that key signs after being re-admitted
    counts normally. A fork by a key that was not an admin at either entry
    had no effect, and machines accept both branches at once. A key's
    first entry (it has no previous entry) is invalid unless its author
    is the room's creator or the entry had seen an admin grant naming its
    author, whether or not that grant had effect: such a key is not an
    admin in any past it can name, and each later entry it signs continues
    the first, so it is invalid too (`ReasonNoAdminGrant`,
    `TestEntriesOfAKeyNeverMadeAnAdminAreInvalid`). The check depends only
    on the entry's past, so every machine decides it alike, and it walks
    that past only for a key's first entry and only when a grant naming
    the key exists; the grant may be any ancestor, not only a parent
    (`TestAFirstEntryThatHadNotSeenTheGrantNamingItsKeyIsInvalid`,
    `TestAFirstEntryThatSawTheGrantThroughAnAncestorIsAccepted`). An
    honest machine signs only as an admin, so no correct room has such an
    entry. Such an invalid entry is no fork evidence (rule 12) against an
    entry its key signs at the same position once promoted; only that key
    can create the pair, so nobody else loses a way to remove it. Each fork
    settles on its own: an open fork by another key holds back only the
    entries that depend on its refused branch
    (`TestOneOpenForkDoesNotHoldBackSettlingAnother`). An admin signs a
    settling removal naming as parents only entries it has accepted, so its
    branch stands (`TestSettlingRemovalNamesOnlyAcceptedEntries`). A
    removal that names one branch of another open fork waits on machines
    holding that fork's other branch until it settles
    (`TestSettlingRemovalThatNamesAnotherOpenForkWaitsForIt`). Entries
    released when a fork settles go through the same chain and position
    checks as new ones, so a released entry reserves its position
    (`TestEntriesReleasedBySettlementReserveTheirPositions`). An entry's
    `prev` is checked against refused entries as well as accepted ones
    (`TestPrevIsCheckedAgainstRefusedEntries`). Of several entries waiting,
    the earliest arrival is decided first. `Receive` returns, in the order
    they were decided, every entry it touched (those released from waiting
    included) with its disposition (accepted, held, refused, invalid,
    dropped) and reason, for the store to persist. A machine offers accepted
    entries in causal order, so replaying them into a fresh machine holds
    nothing (`TestOfferReplaysIntoAFreshMachineWithNothingHeld`), then held
    and refused ones in arrival order, so a replay picks the same winner
    between competing held entries
    (`TestReplayOfHeldCompetingEntriesPicksTheSameWinner`). Bounds
    (`TestHeldEntriesAndBranchesAreBounded`): at most 1,024 entries and
    4 MiB of signed headers wait for missing parents, the oldest dropped
    first (`dropped`, may be received again); at most 8 entries are kept
    for one position, further ones dropped. Waiters are indexed by the
    entry they wait for. Settlement needs every branch at a position, not
    two: once settled, a machine accepts all of them, and machines that kept
    different branches would otherwise disagree. So a key that signs more
    than 8 entries at one position can make machines that saw different
    first 8 disagree (Inferred; not searched).
12. Fork evidence is a vote. Two different entries one key signed at one
    position, at least one while it was an admin, count as that key's vote
    for its own removal as an admin, in the period the fork was signed.
    Whether an entry has seen that evidence is a property of its own past:
    does it hold two such entries at one position. It never depends on
    which pair of a three-way fork is chosen, nor on id order
    (`TestForkEvidenceSeenDoesNotDependOnIDOrder`; every exhaustive and
    seeded history, and every sixteenth fork attack, is also resolved under
    a second id function and compared up to renaming). The
    evidence is part of the set `Resolve` sees, so P1 is unaffected: no
    separate input. One other admin's removal vote then completes the
    removal; evidence alone removes nobody, and the forking key cannot
    complete it alone, since its own removal vote does not count. What
    stands follows rule 9: the branch the remover had seen take effect
    stands, the other does not; a remover that had seen both keeps neither.
    Removals the forking key signed from the fork position on, which no
    remover had seen take effect, have no effect. The forking machine
    rejoins under a new key.
    A removal vote whose author's admin role rests on admin grants the
    forking key signed alone (as the only admin) at or after the fork
    position counts only within its branch: without those grants and
    everything that had seen them, its author would not be an admin in
    what it had seen. Such a vote does not pair with the evidence, is not
    counted with other votes, and decides nothing about what stands; it
    has no effect (`ReasonForkBranch`). The branches of such a fork cannot
    be told apart from the set, and the key that signed both could make
    admins alone on either. A role that also needed another admin's grant
    is not bound (`TestARoleThatAlsoNeededAnotherAdminsGrantIsNotBoundToTheFork`),
    and a fork after the other admins were named is settled as before
    (`TestAForkAfterTheOtherAdminsWereNamedIsSettledByOneOfThem`). So a
    fork at a position where the key was the only admin, made before the
    other admins' roles existed, never settles: machines holding the room
    keep its branch, and two admins there still remove the key, since the
    fork is not in what they accepted
    (`TestAVoteWhoseRoleRestsOnAForkedBranchDoesNotPairWithTheEvidence`,
    `TestRemovalVotesRestingOnDifferentBranchesDoNotCombine`,
    `TestTwoAdminsOnOneBranchRemoveTheForkingKey`,
    `TestAForkedBranchWithAdminsOfItsOwnDoesNotSettleTheFork`,
    `TestAForkSignedAfterTheKeysRemovalLeavesTheRemovalInPlace`).
13. `State.Admitted` lists every machine that has ever had an effective
    admission in the set: the creator and every target of an add or admin
    grant that took effect, even if later undone. Every member is in it.
    It is not monotone: more entries can show that an admission never took
    effect, so a machine can leave it (`TestAdmittedCanShrinkWhenMoreEntriesArrive`).
    Smallest cases: A adds B, then A's restored backup re-signs that
    position (the fork voids the add); or A adds and removes C while B,
    having seen neither, adds and removes C (B's removal beats A's
    concurrent add). A store must not drop a machine's records only
    because it left `Admitted`.
14. **History permission** (PROTOCOL section 3). `State.Permissions` gives
    each member the ids of the effective grants of its current membership
    period (adds, and admin grants that admitted it, that had seen every
    removal of it that counts; a promotion of an existing member is not
    one), and merges them: `All` if every one has `history`, otherwise the
    union per author of the `from` heads of those without, the more
    restrictive (`TestPermissionComesFromCurrentGrantsAndTheMoreRestrictiveApplies`,
    `TestGrantWithoutEffectContributesNoPermission`). The caller decides
    which records a head hides and fails closed on a head it does not
    hold. `Closed` marks a member with no such grant (its admission had no
    effect and it is a member through a later promotion): no history.
15. No timers, and no entry kinds beyond create, add, remove and make admin.
16. The package checks what it relies on. Entries enter only as
    `*core.VerifiedEntry`, which core returns only from
    `(*core.Entry).Verified` after checking the signature (G1); callers
    verify once, at ingress. A nil or zero `VerifiedEntry` is refused (`it
    is not a verified entry`): an invalid result from `Receive`, an error
    from `NewMachine` and `ResolveRoom`
    (`TestOnlyVerifiedEntriesReachTheMachine`). An entry signed for another
    room than the pinned create's is refused (`it is signed for another
    room`); an empty pin is an error
    (`TestSignedIngressChecksRoomPinAndSignature`). Sequence numbers are
    int64 throughout (`TestSequenceNumbersKeepSixtyFourBits`).

## Cost

The resolver numbers entries once in causal order, keeps each entry's
ancestors as a bitset, and computes the state of every entry's past once,
keeping only what later rules read (members, admins, periods, which
entries had effect). The rules are unchanged: the previous resolver is kept
in `reference_test.go` as an oracle, and every exhaustive and seeded
history, every sixteenth one-key attack and every fourth fork attack, and
every scenario test's state, is compared with it, effects included.

| Benchmark (Apple M5 Pro, `go test -bench`) | Before | After |
|---|---|---|
| Resolve a chain of 1,000 | 10.9 s, 6.7 GB | 16 ms, 24 MB |
| Resolve a chain of 3,000 | not run (minutes) | 122 ms, 218 MB |
| Receive one entry into a machine of 3,000 | 0.95 ms | 1.2 µs |

The "before" receive figure was taken with a fresh 3,000-entry machine per
iteration; the benchmark now extends one machine, so it is indicative.
A full resolve is still quadratic in the log (every entry's past is
resolved); `State()` pays it on each call, and `Receive` pays it only when
an accepted or refused removal or promotion may settle an open fork.
A removal vote against a key with fork evidence also resolves its
author's past once more without that key's grants as the only admin from
the fork on (rule 12), cached per vote and fork position, and only when
such a grant is in that past: other votes cost a scan of the key's own
entries (`TestRemovalVotesWithoutALoneGrantResolveNoPastAgain`;
`BenchmarkResolveForkedChainWith300Votes`, 87 ms before that check and
61 ms after, on this machine).

## What holds

Deep run (`A2P2_MODEL_DEEP=1`), passed in 33.0 minutes with the reference and renaming checks of the Cost section (attackers may also sign a second create):

| Search | Size | Holds |
|---|---|---|
| Honest histories, up to 5 entries after create | 109,198 | P1, P2, P4, P5, P6, P7, Admitted |
| One-key attacks on those, depth 2 | 46,002,156 | P3 |
| Larger rooms, depth 2 | 36,334 | P3 |
| One-key attacks with forks: every room 1 deep, rooms up to 2 entries 2 deep, also signing with keys the searched key made admins | 2,257,350 (1,590,045 with a fork) | P1, P3, settlement |
| The same from the rooms of two and three admins, 2 deep | 35,789 (33,089 with a fork) | P1, P3, settlement |
| The same from four seeded rooms of four and five admins, 1 deep | 2,802 (2,190 with a fork) | P1, P3, settlement |
| Seven seeded rooms (71,461 histories): 1 deep from every continuation, 2 deep from the seed | 12,365,383 attack sets | P1 to P7, Admitted on the histories |

The fork rows and the seeded row are from the deep run after rule 12's
branch rule (2026-12-16); the other rows did not change. Covered before
being stopped, with the rules before that change: fork attacks two deep
from rooms up to 3 entries after create (3,759,132 sets, 2,980,614 with a
fork, passed), and seeded attacks two deep from the first continuation step
in five of the seven seeds (5,557,035 sets, passed). Before rule 12 the
seeded search at that depth passed on all seven (32,786,313 sets).

The seeded rooms include a re-appointed admin removed again, a removal
completed and then voted on by a further admin (four and five admins), a
vote on one's own removal, and a settled fork followed by new entries.

P1 same set, same state. P2 a removal sticks. P3 one key cannot change the
admin set once there are three admins. P4 losing one admin of three is
survivable. P5 nothing is promoted without entries. P6 every entry without
effect has a reason, and no panic. P7 a fully informed change alters only its
target. P3 with forks: a key that also re-signs positions it has used, and
signs with keys its own grants made admins (`withMinted`), cannot change
the admin set on a machine holding the room, nor after another admin
votes to remove it, and every such set resolves the same in any order.
P3 excludes changes still waiting for a second signature
(gaps 3 and 4), and an unsettled fork, which counts as the forking key's
signed vote. The package's ordinary run takes about 19 s under the race
detector.

## What the search rejected

- **Counting a removal vote whose author's role rests on one branch of a
  fork,** with the evidence or with votes on another branch. The branches
  cannot be told apart from the set, and the key that signed both can make
  admins alone on either. Counting such votes per branch was rejected too:
  a branch can hold two such admins. Found once the fork search also
  signed with keys the forking key had made admins (rule 12).

- **A threshold of one signature while a room has two admins.** Smallest
  case: A makes D an admin; D makes C an admin; A's key, signing as if it had
  not seen C's promotion, makes X an admin alone. In the idle-key variant the
  thief removes A, the cut-off voids A's promotion of C, and the thief holds
  the room.
- **Judging a removal's target only in the author's own past.** A stale
  stolen key could remove a newly promoted admin as if it were a plain
  member. Rule 4 closes it.
- **Cut-offs named by the removers.** Two admins naming an empty cut-off
  voided the grants their own authority rested on, and the room emptied.
  Rule 9 uses what the removers had seen instead.
- **A removal counted vote by vote.** One key's late vote on an already
  completed removal undid a re-admission, and in a second form brought back
  an addition the removal had voided. Rules 7 and 9 close both.
- **Letting any remover that had seen a forking key's removal vote keep
  it.** A later vote that had seen the removal complete revived it. Rule
  12 keeps only what a remover had seen take effect.
- **Identifying a removal by how the entry's past classified it.** A
  backup's concurrent promotion turned an earlier member removal into an
  admin removal, and later grants lost track of it
  (`TestForkTurningAnEarlierRemovalIntoAnAdminRemovalKeepsLaterGrants`).
- **Settling a fork only on machines that saw the same branch.** The settling
  removal descends from one branch, so machines on the other refuse it.
  Rule 11 closes it.

## Known gaps

1. **Closed by rule 12: a fork by one of two admins now settles.** A
   alone, holding both branches, removes B, and machines that saw different
   branches agree (`TestForkInTwoAdminRoomIsSettledByTheOtherAdminAlone`).
2. **A fork inside a period when the creator was the only admin fools
   machines that missed the honest entry at that position**
   (`TestForkInsideSoleAdminPeriodFoolsOnlyMachinesMissingThatEntry`).
   Every machine that already holds the honest entry refuses the fork.
   Where the other admins' roles rest on the creator's grants from that
   position on, no removal settles it (rule 12): a fooled machine stays on
   its branch and rejoins under a new key, and in a room of two admins the
   second cannot remove the creator's key (as for a lost admin of two).
   Rule 12 does not help a room whose only admin forks: no other admin can
   vote, so the fork never settles. With one admin nobody else can change
   membership anyway.
3. **A stolen key can complete a change another admin started**, though
   never one aimed at itself
   (`TestStolenKeyCompletingAPendingRemovalDecidesTheTargetsUnseenEntries`,
   `TestStolenKeyCanCompleteAPromotionBeatenByAConcurrentRemoval`). When it completes
   a removal it decides whether the removed admin's grants that the first
   signer had not seen stand. It can also complete a promotion that a
   concurrent removal had beaten, which leaves the removal waiting for a
   second admin.
4. **A stolen key can second a removed admin's voided promotion vote and
   then join the removal**
   (`TestStolenKeyCanSecondAVoidedPromotionVoteAndThenJoinTheRemoval`,
   skipped). Stolen key D seconds C's vote, claiming not to have seen C's
   removal, then votes for the removal. The same entries arise honestly (D
   seconded in good faith, A and D removed C, a late vote arrives), and there
   the promotion must stand, so no rule can refuse it. Like gap 3 it needs a
   signature the removed admin made before its removal. The same holds for
   a forking key's removal vote voided by rule 12: a stolen key seconds it
   and joins the removal having seen it take effect
   (`TestStolenKeyCanSecondAForkingKeysVoidedRemovalAndThenJoinTheRemoval`,
   skipped).
5. **A removed key can still remove members it could see**, once per target,
   because its own chain blocks a repeat. It needs a current member willing
   to pass its entries on.
6. **A key that has seen an admin grant naming it can still sign entries
   without effect**: a member whose promotion waits for a second admin,
   or a removed admin (through a member that passes its entries on). It
   can sign one per position of its chain, and any number at a position
   once its fork there is settled, since neither entry had effect (rule
   11). Every machine keeps them all, so machines agree, but the log
   grows, and an admin's next entry names every accepted head: enough of
   them push it over the limit of 64 parents, and then no admin can sign
   a change, a removal of that key included. Refusing them would mean
   resolving each entry's past on arrival, and whether some of them have
   effect (rule 9) depends on removals the entry had not seen. The
   first-entry check has a cost here too (rule 11, machine rule 4): each
   first entry such a key signs, and it can sign any number at its first
   position, walks that entry's past under the daemon-wide `Rooms.mu`; a
   later fix caches the answer by parent. A key that never saw
   such a grant can sign nothing that is kept (rule 11). Open until a
   design judges the parents a signer names together with fork evidence
   and paging. Two approaches were tried and rejected:
   - *Keeping at most 8 entries at such a position.* Machines that saw
     different first 8 keep different ones, and a removal signed on one,
     naming one of its 8 as a parent, waits forever on the other, which
     keeps serving the removed member.
   - *Having signers name no entry whose author was not an admin there*
     (to make the cap safe and the parents few). Such an entry can still
     be fork evidence: a key that signs one branch while its promotion
     waits and another at the same position once promoted is removed by
     one admin's vote with that evidence, but the readmission, leaving the
     first branch out of its past, sees one vote only and is refused as
     `ReasonAlreadyMember`. And listing the entries left out in a pull's
     `log.extra` did not keep them off its pages: continuations resent
     them, and a later removal never made it onto a page.

## Limits a user must be told

- Two admins survive a loss but not a theft. Three survive either losing one
  or having one stolen.
- A stolen key can add machines, remove members, and complete changes others
  have started. What it let machines read cannot be recalled.
- A restored admin must catch up before signing. If it signs first, one
  other admin removes it, and it rejoins under a new key. Entries the
  remover had not seen on the restored machine's other branch are lost.
  If the backup is from before the other admins were named by it alone,
  their votes do not settle the conflict: two of them still remove it on
  every machine holding the room, and with two admins it stays an admin.

## What `docs/REQUIREMENTS.md` should change

- Keep T9 as written (two admins to change the admin set whenever there is
  more than one). A machine's vote on its own removal does not count.
- Say that a removal of an admin, or of a machine being made an admin, waits
  for a second admin and is shown with its reason until then.
- Add gaps 2, 3, 4 and 5, rule 12 and the restore rule to section 6. Entries carry no
  cut-off.
- The design must say that a machine sends accepted entries in causal order,
  fork evidence after them, and follows rule 11.

## "The first three machines are admins"

Workable. For the second admin a person confirms on the creator's machine and
on the joining machine. For the third, a person confirms on both admin
machines and on the joining machine; a daemon that co-signed automatically
would let one stolen key act as two. Until the third admin exists the room
has the two-admin weaknesses above.

## Requirement to test

| Requirement | Tests |
|---|---|
| T9 | `TestOneKeyCannotChangeAdminSetOnceThereAreThreeAdmins`, `TestOneKeyCannotChangeAdminSetInLargerRooms`, `TestIdleStolenKeyBackdatingCannotChangeAdminSet`, `TestNoRankAnyTwoAdminsRemoveTheThirdNoneAlone`, `TestCreatorKeyIsRemovableByTwoOtherAdmins`, `TestMutualRemovalWithTwoThreeAndFourAdmins`, `TestOwnVoteOnOwnRemovalDoesNotCount`, `TestSeededRoomsKeepEveryProperty`, `TestOneKeyCannotChangeAdminSetByForkingItsOwnChain`, `TestForkEvidenceNeedsTwoEntriesByOneKeyAtOnePosition`, `TestAVoteWhoseRoleRestsOnAForkedBranchDoesNotPairWithTheEvidence`, `TestRemovalVotesRestingOnDifferentBranchesDoNotCombine`, `TestTwoAdminsOnOneBranchRemoveTheForkingKey`, `TestAForkedBranchWithAdminsOfItsOwnDoesNotSettleTheFork`, the fork tests |
| T5 | `TestRemovedAdminsConcurrentRemovalOfCompromisedMachineStands`, `TestConcurrentAddAndRemoveOfSameMachineRemovalWins`, `TestCascadeFromVoidAdminVoidsItsGrantsKeepsItsRemovals`, `TestRemovedAdminKeepsSigningGrantsVoidRemovalsCountOncePerTarget`, `TestLateVoteOnCompletedRemovalDoesNotUndoReadmission` |
| T10 | `TestAllAdminsLostFreezesMembershipNobodyPromoted`, `TestLossOfAnyOneAdminIsSurvivable`, `TestLostAdminOfThreeIsReplacedByTheOtherTwo`, `TestLostAdminOfTwoLeavesMembersManageableAdminSetFixed` |
| A4 | `TestResolveGivesEveryEntryAReasonOnArbitraryInput`, `TestDaemonMachineRefusesEntriesWithoutASignedID`, `TestSignedIngressChecksRoomPinAndSignature`, `TestOnlyVerifiedEntriesReachTheMachine`, `TestSequenceNumbersKeepSixtyFourBits`, `TestHeldEntriesAndBranchesAreBounded`, `TestPrevIsCheckedAgainstRefusedEntries` |
| T3 | `TestFirstThreeMachinesBecomeAdminsWithTwoAdminConfirmations`, `TestSignedBootstrapMakesThreeAdmins` |
| D6 | `TestBackupRestoreForkIsSettledByRemovalOfTheForkingAdmin`, `TestSignedForkInTwoAdminRoomIsSettledByTheOtherAdmin`, `TestForkInTwoAdminRoomIsSettledByTheOtherAdminAlone`, `TestForkSettledByOneRemoverKeepsTheBranchItHadSeen`, `TestForkByMemberWhoIsNotAnAdminChangesNothing`, `TestMachinesReceivingSameEntriesInAnyOrderAgree`, `TestForkEvidenceSeenDoesNotDependOnIDOrder`, `TestEntriesReleasedBySettlementReserveTheirPositions`, `TestReplayOfHeldCompetingEntriesPicksTheSameWinner` |
| RM2 | `TestPermissionComesFromCurrentGrantsAndTheMoreRestrictiveApplies`, `TestGrantWithoutEffectContributesNoPermission`, `TestSignedBootstrapMakesThreeAdmins`, `TestPermissionCarriesTheGrantHeads`, `TestAnUnknownHeadHidesEverythingByItsAuthor` (in `internal/node`) |
