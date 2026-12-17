## 3. Room log

An entry is one of `create`, `add`, `remove`, `admin` [M14]; `create`
carries the room label (**not modelled**, display only). An `add`, or an
`admin` that also admits (its target was not a member in the signer's
view), carries `history` and `from`, the signer's per-author heads, with
`from` omitted for an empty frontier (PROTOCOL 3). Promoting an existing
member does not change its history permission.

**Not modelled: identity and chain.** A room's create entry is pinned when
the room is created or joined: its id is part of the room's identity and
comes from the invite preview, and any other create entry is refused. An
entry's chain (`prev` held, same author, `seq` one below) is validated
before its position is reserved or any fork evidence recorded, and the log
index allows both branches of a fork.

- Entries go through `members.Machine` [M11]: held until their parents are
  present; a second entry by one key at one position is refused with its
  dependants and kept as evidence. A fork by a key that was not an admin at
  either entry changes nothing
  (`TestForkByMemberWhoIsNotAnAdminChangesNothing`). A key's first
  entry is invalid unless it is the room's creator or had seen an admin
  grant naming it, so a key never named in one signs nothing that is
  kept beyond the room's bound on invalid entries
  (`TestEntriesOfAKeyNeverMadeAnAdminAreInvalid`,
  `TestEntriesOfAMemberNeverMadeAnAdminAreRefusedAndBounded`).
- `members.Resolve` gives members, admins and a reason for every entry
  without effect (A4) by [M2]–[M10] and [M12], with no timers [M14, T10].
  `admin` also grants membership; removing an admin removes the machine;
  a later add brings it back [M8]. The `members` table is a cache of it.
- **Fork evidence is a vote [M12].** Two entries one key signed at one
  position, one at least while it was an admin, count as its vote for its
  own removal; one other admin's vote completes it, except where that
  admin's role came from the key's grants as the only admin at or after
  the forked position (then that vote does not settle the fork, and in a
  room of two admins the key stays an admin); evidence alone removes
  nobody (`TestForkInTwoAdminRoomIsSettledByTheOtherAdminAlone`,
  `TestForkSettledByOneRemoverKeepsTheBranchItHadSeen`). A sole admin's
  fork never settles. A removal vote whose author's admin role rests on
  admin grants the forking key signed alone at or after the fork counts
  only within its branch: not with the evidence, not with votes on
  another branch, and it decides nothing about what stands
  (`TestAVoteWhoseRoleRestsOnAForkedBranchDoesNotPairWithTheEvidence`,
  `TestRemovalVotesRestingOnDifferentBranchesDoNotCombine`,
  `TestAForkedBranchWithAdminsOfItsOwnDoesNotSettleTheFork`). So a fork
  made where the key was the only admin, before the other admins' roles
  existed, never settles; machines holding the room keep its branch, and
  two admins there still remove the key
  (`TestTwoAdminsOnOneBranchRemoveTheForkingKey`). A machine settles a fork once a removal of its key
  took effect that neither branch had seen complete, by the resolver's own
  quorum (the fork counting as the key's vote): a re-admission and
  re-promotion arriving with the removal do not keep it open, a fork that
  completes a removal both branches saw pending is settled by it, and a
  fork signed after a removal it had seen waits for a later one, whatever
  late votes for the earlier one arrive
  (`TestForkSettledWhenRemovedAsAdminThoughRePromotedInOneBatch`,
  `TestAForkThatCompletesAPendingRemovalIsSettledByIt`,
  `TestALateVoteForAnOldRemovalDoesNotSettleANewFork`).
- **Parents.** A machine signs entries naming as parents only entries it
  has accepted, never one it refused as a fork, so the branch the settling
  admin had accepted stands [M11, M12]
  (`TestSettlingRemovalNamesOnlyAcceptedEntries`). One open fork does not
  hold back settling another (`TestOneOpenForkDoesNotHoldBackSettlingAnother`).
- Entries are passed on in causal order, evidence after them.
- **Not modelled: pull before signing.** Since starting, a daemon signs no
  entry for a room until an exchange with a current member has left it
  holding every log head that member advertised (rooms it created, and
  rooms where it is the only member, are exempt; a room it just joined is
  exempt only if the join's last page listed heads, all accepted here,
  from a machine that is a member here). The exchange may be one either
  side opened: a pull this machine makes, judged on the heads of the
  member's last response, or a pull request it serves, judged on the
  heads the request names once the request's own log entries are
  applied. The serving side decides where the response is released,
  after the release's checks: the member is the key the connection
  authenticated, never a field of the request, and is a member here
  then, in the generation the request was applied in. A request with no
  heads, or one refused (not a member, malformed, over a limit, rate
  limited, or refused at release because the member was removed or the
  room changed meanwhile), counts for nothing. So a hub that can dial
  none of its members catches up when one of them pulls from it
  (`TestARestartedHubWhoseMembersOnlyDialOutCanApproveAfterAMemberPullsFromIt`).
  On either side a list of exactly 64 heads, the most a message carries,
  may have been cut and counts for nothing. Either way a current member
  is trusted to name its heads honestly: a member that is itself behind
  (or lies) can catch this machine up with an old log, as a member it
  pulls from always could. A join's heads must also be
  exactly the heads of the log here (D64); a pull's need not, since while
  a fork is unsettled honest members advertise different heads and that
  rule could keep an honest admin from signing the settlement. It narrows
  the restore problem and cannot detect a restore. If no other member can
  be reached, the request fails with `not_caught_up`; the person may
  approve it again with an explicit, recorded override after a warning
  that names the risk (a machine restored from a backup may sign over a
  position it has already used). Without the override an admin whose
  peers are all gone could never remove them.
- **History permission.** A machine's current permission comes from the
  effective grants of its current membership period (after its latest
  effective removal). When they differ the more restrictive applies [RM2]:
  without history beats with history, and of two frontiers the one that
  hides more per author, the model's per-stream maximum (`restrict` in
  `membership.go`; `TestTwoGrantsThatDifferOnHistoryTheMoreRestrictiveApplies`).
  **Not modelled:** a frontier id that cannot be resolved fails closed (no
  history), and `members.Resolve` exposes these grants for each member.

Each transaction computes starting positions once per author. If any
admission head for that author is missing, none of their streams gets a
starting position yet. All records in a stream share the first record's
links, so the walk follows those links once and keeps the highest position
reached in each stream.

`a2p2 room list` and the page show members, admins, changes waiting for a
second admin [M4], entries without effect with reasons, fork evidence and
the section 6 limits for the admin count; an unsettled fork is an alert.

