# Requirement register

One row per requirement in `docs/REQUIREMENTS.md`. It answers two questions:
is this requirement met by the code today, and which test proves it. `make
trace` fails if a requirement has no row, a row has no requirement, a named
test does not exist, or a row says `met` without naming a test outside
`internal/model`.

Status values:

- `met`: the tests named here exercise every clause of the requirement as
  written, against the real code.
- `partly`: some of it is tested; the note says what is missing.
- `untested`: believed true from reading the code; no test proves it.
- `not yet`: not built.

A test under `internal/model` shows that a rule is sound in the small
executable model; it does not show that the daemon follows the rule, so it
never makes a row `met`. Such tests are listed after "Model:".

"Due" refers to the [order of work](REQUIREMENTS.md#9-order-of-work).
The rows distinguish automated checks from runs with real clients.
A row names at most three tests, the most telling ones; `make trace`
refuses more. See [optional checks](TESTING.md#optional-checks) for tests
outside the default suite and [harness notes](HARNESSES.md#verified) for
the exact versions used in end-to-end runs.

| ID | Status | Due | Tests and notes |
|---|---|---|---|
| D1 | partly | 2 | `TestTwoDaemonsOnLoopbackPairSendReplyAckAndTrace`, `TestFailureBetweenStatementsLeavesNoHalfAppliedWrite`, `TestCrashBetweenShowAndSeenShowsTheEntriesAgain`. Power loss is not tested: `make chaos` kills real daemons with `kill -9`, which keeps the kernel's page cache. |
| D2 | met | 2 | `TestRelayCarriesAMessageAndItsHandledReportBetweenAnAuthorAndAReaderNeverAwakeTogether`, `TestTwoMachinesNeverAwakeTogetherExchangeMessagesThroughOffersToARelay`, `TestANewAuthorsGrantAndFirstRecordInOneOfferCommitOnTheFirstExchange` |
| D3 | met | 2 | `TestAPushThatIsLostCutOrSpoiledIsMadeGoodByAnOrdinaryRound`, `TestMCPRecoversWhenDaemonRestartsAfterCommitBeforeReply`, `TestRealExchangeAgreesWithTheDeliveryModelOnRandomSchedules` (lost responses, restarts and restores, compared with the model). The deep size runs only with `make model-sweep` or `A2P2_MODEL_DEEP=1`. |
| D4 | met | 2 | `TestConcurrentWritersOnTwoMachinesReachAThirdOnceAndInOrder`, `TestRestartLinksLateTailAndRestoredBranch`, `TestImplementationAgreesWithTheDeliveryModelOnRandomSchedules` |
| D5 | met | 2 | `TestHandledOnlyByAnAddresseeAfterItWasShownTheText`, `TestAHandledReportOrReplyToAVersionReplacedSinceTheReadIsRefused`, `TestPageDeliveryDistinguishesSavedReadAndHandled`. A forked stream can give a wrong copy report (a stated limit in section 6). |
| D6 | partly | 2 | `TestRealExchangeRepairsOutOfOrderOfferAfterRestore`, `TestJoinRestartOfEitherSideInEveryStateResumes`, `TestAfterAHubOutageEverythingSentMeanwhileArrivesWithinTheBackOffCeiling`. Restarts, sleep and splits are simulated; no power-loss test. `make chaos` (also with `TOPOLOGY=hub`) is outside `make check` and does not count. |
| D7 | partly | 2 | `TestReaderAwayThirtyOneDaysGetsExpiredNoticesThroughRelayThenContinues`, `TestExpiredTextStaysExpiredWhenTheClockGoesBackOrTextIsOfferedAgain`, `TestTextMissingForADayIsAnAlert`. Not shown: that text is missing only for a reason the machine can check itself. |
| D8 | met | 2 | `TestGoldenVectors`, `TestRelayCannotAlterAnySignedField`, `TestAResponseThatDoesNotFitItsRequestIsRefusedBeforeAnythingIsApplied` |
| D9 | met | 2 | `TestSurfaceReplacesAndWithdraws`, `TestAWithdrawalWhileAnotherSessionConfirmsIsNeverPassedUnsaid`, `TestWithdrawnTextIsInNoFileOfTheStoreAfterAScrub` |
| D10 | met | 2 | `TestReplyGoesToTheParentsAuthorUnlessAddresseesAreNamed`, `TestThreadAndBranchFollowOnlyValidRepliesAndWaitLikeInbox`, `TestSurfaceSendInboxSeenReplyAckThreadHistoryTrace`. A worker always names its lead as the sole recipient of a reply. Known gap: a branch below a missing reply does not list what is under it. |
| T1 | met | 2 | `TestIngressRefusesWrongRoomSecondCreateAndBadSignature`, `TestOverTLSAStrangersHandshakeFailsAndItsRequestIsRefused`, `TestRecordsFollowMembership` |
| T2 | met | 2 | `TestCertIsNodeID`, `TestPinningRefusesWrongServerKey`, `TestAPeerHoldingOnlyTheMLDSAHalfCannotPull` |
| T3 | partly | 2 | `TestJoinOverTLSBetweenTwoMachines`, `TestRoomSharingRequiresBothPairingsAndBindsTheShownComputer`, `TestPairedComputersCanShareRepeatedRoomsWithMemberHistory`. A member that joins again is not confirmed (D240). [`make demo-test`](TESTING.md#test-two-versions-on-loopback) and [`make browser-test`](TESTING.md#console-in-chrome) run both approvals; neither measures the manual steps of copying an invite. Known gap: a newcomer without history can be handed posts its admitter had not seen. |
| T4 | met | 2 | `TestMembersCatchUpAndExchangeMailWithAllAdminsOffline`, `TestAPullsAnswerFromAPeerRemovedWhileItWasOnTheWayStoresNothing`, `TestAMachineAdmittedByEntriesInItsOwnRequestIsStillServed` |
| T5 | met | 2 | `TestARemovedMachineIsRefused`, `TestOverTLSAPeerRemovedWhileItsPullWaitsGetsNotMember`, `TestRemovedMachinesRecordPulledFromThirdMachineIsAcceptedAndMarked`. See also [Remote Control after removal](design/13a-remote-rights.md). |
| T6 | not yet | 3 | Not built: every member can post. |
| T7 | met | 2 | `TestWireIsEncrypted`, `TestTheServerChoosesAES256ForAnIndependentClient`, `TestServerRejectsBadClientCerts` |
| T8 | met | 2 | `TestHookOutputNeverContainsMessageTextWhateverItSays`, `TestAnAgentsRecordNeverCountsAsThePersonsAnswerOrConfirmation`, `TestAgentShellCannotRunPersonOnlyCommandsEvenAtATerminal` |
| T9 | met | 2 | `TestBootstrapFirstThreeMachinesBecomeAdminsWithBothAdminsConfirmingTheThird`, `TestForkInTwoAdminRoomIsSettledByTheOtherAdminsRemoval`, `TestOneKeyCannotChangeAdminSetOnceThereAreThreeAdmins` |
| T10 | met | 2 | `TestAllAdminsLostFreezesMembershipNobodyPromoted`, `TestLostAdminOfTwoLeavesMembersManageableAdminSetFixed`. The tests are of the resolver the node uses; nothing in the node promotes on silence. |
| U1 | met | 3 | `TestAgentAtAddressedSeesWhatIsAddressedToItAndRepliesInItsThreadsButNotRoomWidePosts`, `TestAgentAtNoneIsShownNothingUntilItAsks`, `TestOneAgentsLevelsInTwoRoomsAreIndependent` |
| U2 | met | 3 | `TestAnAgentControlsItsLevelAndReadsCheaplyThroughTheTools`, `TestNewAgentsDefaultToAddressedAndThePersonReadsEverything`, `TestLevelsAndSkipsSurviveARestart` |
| U3 | met | 3 | `TestRaisingTheLevelShowsWhatWasSkippedWithoutMarkingItSeenAndTheInboxContinuesFromNow`, `TestSkippedHistoryPagesThroughEverythingALevelKeptOut`, `TestABriefSentBeforeTheWorkerRegistersIsUnreadWhenItDoesButRoomWideHistoryIsNot` |
| U4 | met | 3 | `TestTheInboxResultNeverExceedsMaxBytes`, `TestABacklogLargerThanTheBudgetIsReadInPagesWithNothingLostOrRepeated`, `TestInboxFiltersPageAndConfirmOnlyMatches`. A message larger than a page comes alone. Summaries belong to [team members](../recipes/lead-and-workers.md). A byte limit cannot guarantee that a model reads the result. |
| N1 | met | 2 | `TestOverTLSAMachineWithNoListenerConvergesThroughItsOwnRequests`, `TestInAHubRoomEveryFeatureWorksThroughTheHubAlone`, `TestNetCheckTriesEachMemberAndAsksThoseReachedToDialBack`. SECURITY.md says what a flood from many sources can still do to new connections. |
| N2 | met | 2 | `TestOverTLSAPeerWithADeadFirstAddressIsReachedOnItsSecond`, `TestAddressesOfMembersSurviveARestart`, `TestTheAddressRuleForAddressesFromOtherMachines` |
| N3 | partly | 2 | `TestTwoDaemonsOnLoopbackPairSendReplyAckAndTrace` (no discovery or relay service), `TestADialBackDialsOnlyTheSourceAddressOnAtMostTwoPorts`. Overlay networks used unchanged are not tried. |
| N4 | partly | 2 | `TestANetworkChangeEndsATransportBackOffAndThePeerIsDialledWithinSeconds`, `TestASuspendThatOutlastsABackOffCountsTowardItOnceTheSchedulerWakes`, `TestAPullHungOnADeadPathAcrossANetworkChangeDeliversARecordWithinSecondsOfTheNetworkReturning`. Not tried on a real VPN, suspend or other system than Linux; the daemon's wiring of the watcher is covered only by the packages' own tests. |
| A1 | met | 2 | `TestBuiltCLIAndStdioExchangeMailAcrossHarnesses`, `TestToolsGolden`, `TestAnOpenMCPSessionGoesOnThroughUpgradesAndLosesNoRequest`. These use SDK clients; real harness runs are in [harness notes](HARNESSES.md). Pi uses the CLI. |
| A2 | met | 2 | `TestToolDefinitionsFitTheTokenBudget`, `TestAWorkersToolsAreSmall`, `TestHookOutputs` |
| A3 | met | 2 | `TestAskHumanArrivesForTheHumanAndTheAnswerIsAReply`, `TestPageApprovesAndDeclinesRequestsNamingExactlyWhatIsApproved`, `TestAQuestionReadInTheTerminalStillWaitsOnThePageAndInDoctor`. A question stays until answered or handled. [The optional Chrome test](TESTING.md#console-in-chrome) reads, posts, answers and approves in a browser. |
| A4 | partly | 2 | `TestTraceWaitReturnsWhenTheMessageIsHandledAndOtherwiseWhenTimeIsUp`, `TestEveryRefusalCarriesAStableCodeAndWhetherRetryingCanHelp`, `TestStatusCarriesTheRecordForkCountOfEachRoom`. Receipt refusals other than record forks are not counted. |
| I1 | partly | 1 | `TestInstallFresh`, `TestDoctor`, `TestNoHarnessIsApprovedAnyToolByDefault`. [Recorded harness runs](HARNESSES.md#verified) start with a prepared integration; installation by an agent from the repository instructions alone is unverified. |
| I2 | met | 1 | `TestUninstallLeavesTheWholeHomeAsItWasBeforeInstall`, `TestUninstallWithoutARecordRemovesWhatRunsA2p2`, `TestInstallEditsACommentedSettingsFileInPlaceAndUninstallRestoresIt`. Without the record of an install, what runs a file named `a2p2` is removed; nothing it replaced can then be put back. |
| C1 | met | 6 | `TestSharingARoomGivesAnotherComputerNoRight`, `TestOnlyAPersonAtATerminalOpensTheDoorOrLetsADeviceIn`, `TestAllowRemoteFromTheYesToTheLogAndTheStop` |
| C2 | met | 6 | `TestOnlyTheListedOperationsAndFieldsAreTaken`, `TestEveryOperationHasARightAndNoneIsADecisionOfThePage`, `TestNoCallOfTheLocalPageIsReachedThroughTheDoor` |
| C3 | met | 6 | `TestAnotherComputerSeesAndWritesUnderAPermissionUntilItIsStopped`, `TestAComputerThatIsRemovedAndAdmittedAgainNeedsANewGrant`, `TestADeviceIsOutOnceStoppedExpiredUnusedOrSignedOut` |
| C4 | partly | 6 | `TestTwoDaemonsControlEachOtherAlthoughOneOnlyDialsOut`, `TestAWriteRepeatedAfterALostAnswerIsDoneOnceAtTheOtherComputer`, `TestCallsOverAFaultyLineEndOnceAndWritesAreDoneOnce`. Loopback and faults in memory only: no router, no sleeping computer, no real phone yet. |
| C5 | met | 6 | `TestAPromptIsAnsweredOnceByItsRandomIDAndHash`, `TestAnAnswerThatDoesNotFitThePromptIsRefused`, `TestThePromptHookPrintsAPersonsAnswerOrNothing` |
| I3 | met | 1 | `TestExamplesAgainstToolSchemasAndHelp`, `TestInstallLeavesOptionalGuidanceOut`, `TestInstallDropsThePiSkillOfAnEarlierVersion`. `make recipes` requires the contributor guidance, skill and recipe index. The recipes have not been run in every harness. |
| I4 | partly | 1 | `TestLinuxReleaseNeedsNoDynamicLoader`, `TestPlatformImportsNeedReviewWhenTheyChange`. `make licences` and `scripts/release-test.sh` check dependencies and builds. A fully static executable on every system is not shown: Windows and macOS builds use native imports by design. |
| I5 | partly | 2 | `TestAFreshHomeIsAtTheBaselineAndReopens`, `TestADatabaseFromBeforeVersion3IsRefusedAndLeftAsItWas`, `TestInspectSchemaNeverMigratesOrCreatesALog`. `make demo-test` with a previous build and the install tests cover upgrades; `make compat`, a step of `make prerelease`, runs that demo with v0.19.0 and the newest tag. The release workflow's two-job form has not run yet. |
| I6 | partly | 1 | [`make offline-test`](TESTING.md#optional-checks), a step of `make prerelease`, traces a session with networking off (no IP traffic) and the two-machine demo (loopback only), and checks that the executable is unchanged. Other platforms, delayed activity and networks beyond loopback are not tested. |
| I7 | partly | 6 | `TestAServerJoinsByAScriptAndGetsNoRemoteRights`, `TestAScriptedJoinIsRefusedInAnAgentsShellAndForAnAdmin`, `TestStatusAndDoctorSayWhyAScriptedJoinWasRefused`. Tried without a terminal on one Linux computer; not in a container of its own. |
| L1 | met | 5 | `TestASendWithAFileWaitsForThePersonAndTheReaderFetchesIt`, `TestAnAgentMayNotFetchAFileItWasNotShown`, `TestImplementationAgreesWithTheModelOnAttachmentSchedules` |

Principles P1–P6 are not rows. The limits of section 6 have their own table
at its end.
