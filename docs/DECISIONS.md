# Decision log

Append-only. One entry per decision: what, why, and what would change our mind.
Supersede an entry by adding a new one that names it; do not rewrite history.

The index lists every decision. The entries that still shape the code are in
full below the index; the others are in the [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md)
of v0.19.0, verbatim; it is no longer in the tree. The entries are dated history: file and package names in one are
those of its date and may since have moved or been renamed. Append a new
entry at the end of the file, with its index row. The archive takes no
new entries.

## Index

| Id | Decision | Date | Status | Text |
|---|---|---|---|---|
| D1 | Build a small new core; use existing projects as reference only | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d1) |
| D2 | Go, not Rust | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d2) |
| D3 | Mutual TLS over TCP with Ed25519 node keys; plain HTTP+JSON on top | 2026-11-22 | partly superseded by D75 | [here](#d3) |
| D4 | The node is the security principal; agents are labels | 2026-11-22 | current | [here](#d4) |
| D5 | Owner-authoritative room membership, no signatures | 2026-11-22 | partly superseded by D12 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d5) |
| D6 | Outbox retry is the only recovery mechanism | 2026-11-22 | partly superseded by D14 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d6) |
| D7 | Every room member receives every room message | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d7) |
| D8 | Delivery modes are `pull`, `next_turn`, `wake`; default is the first two | 2026-11-22 | current | [here](#d8) |
| D9 | Dependencies | 2026-11-22 | partly superseded by D17 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d9) |
| D10 | License: MIT (provisional) | 2026-11-22 | superseded by D23 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d10) |
| D11 | No self-update, no telemetry, no network calls except to room members | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d11) |
| D12 | Members pull the member list from the owner; nothing is pushed | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d12) |
| D13 | Dedup is keyed on the authenticated sender; local sends take a caller id | 2026-11-22 | partly superseded by D21 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d13) |
| D14 | `seq` is one counter per node, gaps allowed | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d14) |
| D15 | Reading is `inbox` then `seen`; only `handled` receipts cross the network | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d15) |
| D16 | Invites are bound to the first redeeming node key and are retry-safe | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d16) |
| D17 | No mDNS, no SSE | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d17) |
| D18 | One mailbox per harness and project; no process-tree matching | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d18) |
| D19 | Networking is off by default | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d19) |
| D20 | Message kinds are message, question, answer, receipt | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d20) |
| D21 | Message ids are scoped to their author | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d21) |
| D22 | Known gaps accepted for now | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d22) |
| D23 | License: Apache-2.0 with sign-off | 2026-11-23 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d23) |
| D24 | A requirement register checked by `make check` | 2026-11-23 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d24) |
| D25 | The delivery core will be reworked to the new requirements | 2026-11-23 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d25) |
| D26 | Rules are settled in executable models before the design | 2026-11-23 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d26) |
| D27 | Signed formats frozen in `internal/core` | 2026-11-23 | partly superseded by D75 | [here](#d27) |
| D28 | The membership model is the membership code | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d28) |
| D29 | Records in the store and the local path, beside the old code | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d29) |
| D30 | The room log, requests and membership-aware reading | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d30) |
| D31 | The pull exchange and its request forms | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d31) |
| D32 | Pairing: token, invites and the join exchange | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d32) |
| D33 | The pull endpoint, waiting pulls, the scheduler and addresses | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d33) |
| D34 | The surfaces run on the new path | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d34) |
| D35 | What five agents using a2p2 together changed | 2026-11-24 | partly superseded by D73 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d35) |
| D36 | What the research on agent teams puts in and keeps out of the core | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d36) |
| D37 | The working record is kept outside the repository | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d37) |
| D38 | The last core items before publishing | 2026-11-24 | partly superseded by D60 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d38) |
| D39 | Team conventions ship as an optional skill and recipes | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d39) |
| D40 | A team launcher as a separate layer on top of a2p2 | 2026-11-24 | superseded by D112 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d40) |
| D41 | Each agent chooses how closely it follows a room | 2026-11-24 | partly superseded by D45 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d41) |
| D42 | A chaos harness of real daemons in containers | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d42) |
| D43 | Dropped text leaves the store's files, not only its tables | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d43) |
| D44 | OpenCode, Hermes Agent and Pi, for agents on local models | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d44) |
| D45 | What counts as shown, receipts for Seen, and "@everyone" | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d45) |
| D46 | Versions, a changelog, a written release process, and small hosted CI | 2026-11-24 | partly superseded by D82 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d46) |
| D47 | a2p2 runs on Windows: the home's access list and a local key | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d47) |
| D48 | Reachability: `a2p2 net check`, a dial-back message, IPv6 and port mapping | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d48) |
| D49 | Attachments, built to DESIGN 12 and PROTOCOL 10 | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d49) |
| D50 | A faster gate, tests run in shards, and a release workflow that does not repeat them | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d50) |
| D51 | Attachments, the surfaces | 2026-11-24 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d51) |
| D52 | An install script | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d52) |
| D53 | The web page's script runs in Node in the gate, and `a2p2 ui --print` | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d53) |
| D54 | Clearer tool descriptions and a short server `instructions` string | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d54) |
| D55 | Release binaries carry a build attestation | 2026-11-25 | partly superseded by D216 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d55) |
| D56 | Lookups by one key read only their matches, without a new index | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d56) |
| D57 | Separate request budgets, and a stored log that does not load sets one room aside | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d57) |
| D58 | Text from other machines is escaped where it is shown | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d58) |
| D59 | Inbound slots by pool and join limits by source group | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d59) |
| D60 | Installers approve no a2p2 tool unless the person asks | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d60) |
| D61 | Pinned actions, a write job without repository code, and checks the installer can opt into | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d61) |
| D62 | Replaced text is marked, answers are tied to the text shown, and peer hints are bounded | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d62) |
| D63 | What may be staged, and what one author can reserve | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d63) |
| D64 | A join into a held room counts only from a member, and a joined room keeps the label approved | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d64) |
| D65 | What an agent reads says who wrote it and which room it is | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d65) |
| D66 | The CLI takes the person's identity only where a person is likely | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d66) |
| D67 | A one-time code opens the page, the daemon log is rotated, and a home under a shared directory is refused | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d67) |
| D68 | Port mapping checks what a host answering as the router says | 2026-11-25 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d68) |
| D69 | The team launcher keeps its state from other users and its options from manifest values | 2026-11-25 | superseded by D112 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d69) |
| D70 | The reader sets a byte budget on the inbox, and the daemon pages by it | 2026-11-26 | partly superseded by D119 | [here](#d70) |
| D71 | What a key that is not a member leaves behind, and what a member makes this machine dial | 2026-11-27 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d71) |
| D72 | The inbox's byte sizes follow measured tokens: 18,000 by default, 32,000 at most | 2026-11-27 | partly superseded by D152 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d72) |
| D73 | A message addressed to an agent before it registers is unread when it does | 2026-11-27 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d73) |
| D74 | Under Claude Code the inbox is capped at the harness's token limit, read as bytes | 2026-11-27 | partly superseded by D119 and D152 | [here](#d74) |
| D75 | Wire version 3: composite post-quantum signatures, a hybrid key exchange and SHA-384 | 2026-12-07 | current | [here](#d75) |
| D76 | An inbox page is confirmed when the model passes its seen token back | 2026-12-07 | superseded by D207 | [here](#d76) |
| D77 | Agents record when they were last active; the hook sends its session's name | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d77) |
| D78 | The join proves the invite secret instead of sending it; the joiner's key is kept with its invite | 2026-12-07 | current | [here](#d78) |
| D79 | A budget of failed handshakes per source; the binding extension's OID stays fixed | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d79) |
| D80 | Peer dials can go through an HTTP proxy that a person names | 2026-12-07 | superseded by D114 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d80) |
| D81 | An inspectable link: HTTPS that an intermediary can read, every message signed by machine keys | 2026-12-07 | superseded by D114 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d81) |
| D82 | The release run is sized to the machine and tests the hub deployment | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d82) |
| D83 | Short invite codes for people: a 6-character code resolved at a machine the joiner already pins | 2026-12-07 | superseded by D103 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d83) |
| D84 | Releases publish third-party notices and an SBOM | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d84) |
| D85 | A bounded memo of composite signatures that verified | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d85) |
| D86 | Two flags and a shorter answer for scripts: status --fingerprint, trace --wait, net on's result | 2026-12-08 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d86) |
| D87 | A record-stream fork is an alert; a failed start-up removal is queued; foreign files are sized | 2026-12-08 | current | [here](#d87) |
| D88 | Router port mapping removed | 2026-12-08 | current | [here](#d88) |
| D89 | One baseline schema at version 18; refusals are no longer counted | 2026-12-08 | partly superseded by D110 | [here](#d89) |
| D90 | `client_ref`: a key that makes a send safe to retry | 2026-12-08 | current | [here](#d90) |
| D91 | Local API version 2, checked in both directions | 2026-12-08 | superseded by D210 | [here](#d91) |
| D92 | Codex tool approvals and the `listen` config key removed | 2026-12-08 | current | [here](#d92) |
| D93 | Decisions are archived behind an index | 2026-12-08 | partly superseded by D215 | [here](#d93) |
| D94 | The personal Slack bridge: a nested module with two dependencies | 2026-12-08 | superseded by D112 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d94) |
| D95 | Relay labels: the person's answers relayed by a bridge, marked from a reservation | 2026-12-08 | superseded by D114 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d95) |
| D96 | A send names machines that have gone quiet, and listings leave out finished agents | 2026-12-12 | current | [here](#d96) |
| D97 | A download is the machine's and outlives the fetch that asked for it | 2026-12-12 | current | [here](#d97) |
| D98 | A person allows a setup in advance: two computers are connected with nobody present | 2026-12-12 | current | [here](#d98) |
| D99 | One background command waits for hours, and its end wakes the agent | 2026-12-12 | partly superseded by D207 | [here](#d99) |
| D100 | A service's daemon waits for one that runs already and takes over | 2026-12-12 | current | [here](#d100) |
| D101 | Replies to the person are listed apart from what needs them | 2026-12-12 | partly superseded by D243 | [here](#d101) |
| D102 | Agents send files as they send messages; only a secret asks | 2026-12-12 | current | [here](#d102) |
| D103 | Short invite codes removed | 2026-12-12 | current | [here](#d103) |
| D104 | Invite and join ask for what they need; help starts short | 2026-12-12 | partly superseded by D218 and D249 | [here](#d104) |
| D105 | A worker's tool server: two tools, one lead | 2026-12-12 | current | [here](#d105) |
| D106 | No support for older versions | 2026-12-12 | current | [here](#d106) |
| D108 | A name without its machine reaches the one agent that has it | 2026-12-12 | current | [here](#d108) |
| D107 | Refusals say why; too-large waits take the maximum | 2026-12-12 | current | [here](#d107) |
| D110 | The schema starts again at version 25 | 2026-12-12 | superseded by D209 | [here](#d110) |
| D109 | What first-time users stumbled on | 2026-12-12 | current | [here](#d109) |
| D111 | The local API carries only what its programs read | 2026-12-12 | current | [here](#d111) |
| D112 | The chat bridge, the team launcher, the end-of-turn hook and the Windows harness hooks removed | 2026-12-13 | current | [here](#d112) |
| D113 | An invite makes a member; a lost admin is left behind with a new room | 2026-12-13 | current | [here](#d113) |
| D114 | The inspectable link, the peer-dial proxy and the relay labels removed | 2026-12-13 | current | [here](#d114) |
| D115 | `whoami` takes an optional `name` for unpinned sessions, and tool definitions are tightened | 2026-12-13 | partly superseded by D208 | [here](#d115) |
| D116 | The daemon keeps what each local agent is doing, in memory only | 2026-12-13 | superseded by [D157](#d157) | [here](#d116) |
| D117 | `inbox` can wait for what matters: `--after`, `--from`, `--first`, a thread wait, exit status 3 and a `listening` flag | 2026-12-13 | partly superseded by D207 | [here](#d117) |
| D118 | `a2p2 wait`: waiting for mail is one command that survives daemon restarts and never reports the same mail twice | 2026-12-13 | superseded by D207 | [here](#d118) |
| D119 | Optional byte budgets for MCP history, threads and previews | 2026-12-14 | current | [here](#d119) |
| D120 | Commit watcher reports after adapter acceptance | 2026-12-14 | current | [here](#d120) |
| D121 | One local read for MCP identity and room counts | 2026-12-14 | current | [here](#d121) |
| D122 | Filter unread MCP mail by sender and first word | 2026-12-15 | current | [here](#d122) |
| D123 | Retry MCP sends under one local key per invocation | 2026-12-15 | partly superseded by D153 | [here](#d123) |
| D124 | Show the scope of open watcher waits per room | 2026-12-15 | current | [here](#d124) |
| D125 | Inspect a registered mailbox from the CLI | 2026-12-15 | current | [here](#d125) |
| D126 | Exercise the human console in Chrome | 2026-12-15 | current | [here](#d126) |
| D127 | Run a continuous adapter wait in the CLI | 2026-12-15 | current | [here](#d127) |
| D128 | Find one local agent by label | 2026-12-15 | current | [here](#d128) |
| D129 | Keep one accepted notification across daemon restarts | 2026-12-15 | current | [here](#d129) |
| D130 | Inspect the home schema before switching builds | 2026-12-15 | current | [here](#d130) |
| D131 | Check the staged binary before replacing an installation | 2026-12-15 | current | [here](#d131) |
| D132 | Keep quiet MCP inbox results small | 2026-12-15 | current | [here](#d132) |
| D133 | Return the next unread page with a confirmation | 2026-12-15 | superseded by D207 | [here](#d133) |
| D134 | Report the running local API and features during upgrades | 2026-12-15 | superseded by D210 | [here](#d134) |
| D135 | Check inbox features during registration | 2026-12-15 | superseded by D210 | [here](#d135) |
| D136 | Inspect an open wait without reading the mailbox | 2026-12-15 | current | [here](#d136) |
| D137 | Group repeated wakes while earlier mail remains unread | 2026-12-15 | current | [here](#d137)
| D138 | Wait for a daemon that answers during startup | 2026-12-15 | current | [here](#d138)
| D139 | Keep one broadcast report per watcher at 1,400 watchers | 2026-12-15 | current | [here](#d139)
| D140 | Report MCP and daemon version differences in whoami | 2026-12-15 | current | [here](#d140)
| D141 | Keep unrelated inboxes asleep during direct traffic | 2026-12-15 | current | [here](#d141)
| D142 | Stop automatic retries when adapter acceptance is unknown | 2026-12-15 | current | [here](#d142)
| D143 | Skip the wake pause when the previous messages are gone | 2026-12-15 | current | [here](#d143) |
| D144 | Let adapters stop retries when delivery is uncertain | 2026-12-15 | current | [here](#d144) |
| D145 | Sample the daemon’s open files only for doctor | 2026-12-15 | current | [here](#d145) |
| D146 | Recheck a grouped wake when the reader catches up | 2026-12-15 | current | [here](#d146) |
| D147 | Close a complete offer when the summaries match | 2026-12-15 | current | [here](#d147) |
| D148 | Distinguish reading a page from reporting work done | 2026-12-15 | current | [here](#d148) |
| D149 | Let workers retry an oversized inbox page | 2026-12-15 | current | [here](#d149) |
| D150 | Retry offers after a peer loses earlier records | 2026-12-15 | current | [here](#d150) |
| D151 | Count shared parent previews once for readers that support it | 2026-12-16 | current | [here](#d151) |
| D152 | Give unread messages the full requested budget up to the cap | 2026-12-16 | current | [here](#d152) |
| D153 | Let an MCP caller retry a text send across sessions | 2026-12-16 | superseded by D211 | [here](#d153) |
| D154 | Harden local listener bounds, full-file secret screening, and fail-closed public-check | 2026-12-16 | current | [here](#d154) |
| D155 | Bound the heads one author may hold in a room | 2026-12-16 | current | [here](#d155) |
| D156 | Partial covering index for missing-text alert scans | 2026-12-17 | current | [here](#d156) |
| D157 | Fold dormant AgentBoard activity reporting into listening tracker | 2026-12-17 | current | [here](#d157) |
| D158 | Retry promptly when the network changes or the machine wakes | 2026-12-18 | current | [here](#d158) |
| D164 | Repeatable `--room` (`rooms` / `inbox_rooms`) on `inbox` and `wait` | 2026-12-18 | current | [here](#d164) |
| D165 | New agent labels default to `addressed` and `a2p2 level` sets level without reading | 2026-12-18 | current | [here](#d165) |
| D199 | An early answer that wants a file is no spin | 2026-12-22 | current | [here](#d199) |
| D224 | The slot of a waiting pull follows the answer time of its peer | 2026-12-24 | current | [here](#d224) |
| D225 | Read positions are marks; which rooms are silent is asked once | 2026-12-24 | current | [here](#d225) |
| D226 | `wait --json` only signals | 2026-12-24 | current | [here](#d226) |
| D227 | Mail wakes a session that asks for no permission too (changes D195, settles D214) | 2026-12-24 | current | [here](#d227) |
| D228 | `a2p2 secret` is removed; the header field `secret` is an unknown field again (replaces D169, amends D171) | 2026-12-24 | current | [here](#d228) |
| D229 | `a2p2 sessions` lists the open agent sessions of this computer (command, call, package) | 2026-12-24 | current | [here](#d229) |
| D230 | Another computer sees and writes here only under a grant (tables, commands, config key, operations) | 2026-12-24 | current | [here](#d230) |
| D231 | Remote control has a path of its own, in both directions (`/p/v3/control`, link, limits) | 2026-12-24 | current | [here](#d231) |
| D232 | Another computer is used through the daemon here, one page for one computer (`a2p2 remote`, `/api/remote`) | 2026-12-24 | partly superseded by D244 | [here](#d232) |
| D233 | A phone uses the page through a door of its own, as if from another computer (`a2p2 remote door`, `a2p2 allow device`) | 2026-12-24 | current | [here](#d233) |
| D234 | A person answers permission prompts from the page or another computer (`approve`, hook, `remote prompts`, `remote answer`) | 2026-12-24 | partly superseded by D244 | [here](#d234) |
| D235 | Prompts of Codex and OpenCode through their own servers; allow only what is shown whole | 2026-12-24 | current | [here](#d235) |
| D236 | A server joins by `a2p2 join --person`, not by an entry in `config.json` | 2026-12-24 | current | [here](#d236) |
| D223 | `alerts` becomes part of `doctor`; `whoami` names unanswered messages (supersedes D218 in part) | 2026-12-24 | current | [here](#d223) |
| D222 | A copy before each upgrade, and `a2p2 backup` | 2026-12-24 | current | [here](#d222) |
| D221 | An open MCP server replaces itself with the installed version | 2026-12-24 | current | [here](#d221) |
| D220 | A waiting pull is answered with the new records; no runs, no wire 4 | 2026-12-24 | current | [here](#d220) |
| D219 | What an inbox walk may skip is kept in memory | 2026-12-24 | current | [here](#d219) |
| D218 | `join` turns networking on outbound only, short lists leave out quiet rooms, a refusal exits 1 (supersedes D104 and D190 in part) | 2026-12-24 | current | [here](#d218) |
| D217 | The page puts first what needs the person (amends D185) | 2026-12-24 | current | [here](#d217) |
| D216 | Release builds carry no VCS stamp, and one target is rebuilt to compare (supersedes D55 in part) | 2026-12-24 | current | [here](#d216) |
| D215 | Remove what costs upkeep and nobody runs (supersedes D93 in part) | 2026-12-24 | current | [here](#d215) |
| D214 | One wake command for all harnesses (builds on D195) | 2026-12-24 | partly superseded by D227 | [here](#d214) |
| D213 | No fault matrix; short registers and decisions | 2026-12-24 | current | [here](#d213) |
| D212 | Recipes are formations, and `a2p2 help team` prints them | 2026-12-24 | current | [here](#d212) |
| D211 | One send path; a reply goes to its author; the daemon says what the sender should know (supersedes D153, and D162 and D168 in part) | 2026-12-24 | current | [here](#d211) |
| D210 | One number for the local API (supersedes D91, D134, D135, D163) | 2026-12-24 | current | [here](#d210) |
| D209 | Schema 28 is the baseline, one level row per agent (supersedes D110, D167, D204) | 2026-12-24 | current | [here](#d209) |
| D208 | One session of a harness has one name (supersedes D115 and D166 in part) | 2026-12-24 | partly superseded by D246 | [here](#d208) |
| D207 | A message is read when its text was given whole; `wait` prints mail, and the next `wait` marks it read (supersedes D76, D118, D133, D160, D189) | 2026-12-24 | current | [here](#d207) |
| D206 | A name typed after @ on the page is addressed, or asked about | 2026-12-23 | current | [here](#d206) |
| D205 | A watcher is not the agent (amends D77, D187) | 2026-12-23 | current | [here](#d205) |
| D204 | `status` gives an old agent's levels as a default and its exceptions (builds on D197) | 2026-12-22 | superseded by D209 | [here](#d204) |
| D203 | A hook in a folder of several agents acts for none of them (amends D195, D200) | 2026-12-22 | current | [here](#d203) |
| D202 | Short confirmations, and small signs of who is asked (amends D161) | 2026-12-22 | current | [here](#d202) |
| D201 | For an agent, a room-wide post is unread for three days, and counts say what is for it | 2026-12-22 | current | [here](#d201) |
| D200 | One rule says which agent a folder belongs to | 2026-12-22 | current | [here](#d200) |
| D198 | What listens for an agent is shown, and a wake hook outlives the daemon (amends D195) | 2026-12-22 | current | [here](#d198) |
| D197 | Status lists are short (amends D185, D187) | 2026-12-22 | current | [here](#d197) |
| D196 | One rule for waits when the daemon goes away; tool calls start it (amends D99) | 2026-12-22 | current | [here](#d196) |
| D195 | A `Stop` hook wakes an idle Claude Code session on addressed mail; config key `wake` (amends D112) | 2026-12-22 | partly superseded by D227 | [here](#d195) |
| D194 | A waiting read holds back up to 1.5 s for a pending file list | 2026-12-22 | current | [here](#d194) |
| D193 | `make model` in prerelease; `make quick` and `scripts/crypto-imports.sh` removed | 2026-12-22 | current | [here](#d193) |
| D192 | Signatures of peer data are checked before the rooms lock; the decision stays inside | 2026-12-22 | current | [here](#d192) |
| D191 | Harness hooks are installed only from a file named `a2p2`, install removes the old `Stop` hook, and JSON settings keep the layout of what does not change | 2026-12-22 | current | [here](#d191) |
| D190 | Remove second ways to do one thing: level flags on `inbox`, `--all-rooms` on `inbox`/`wait`, `wait --notify`, the Docker network benchmark (supersedes D175 in part) | 2026-12-21 | partly superseded by D218 | [here](#d190) |
| D189 | A settled wait whose mail was read meanwhile keeps waiting (supersedes D172 in part) | 2026-12-21 | superseded by D207 | [here](#d189) |
| D188 | Heavy targets take turns on `~/.heavy.lock` through `scripts/heavy.py` (builds on D39) | 2026-12-21 | current | [here](#d188) |
| D187 | Lists show active agents (amends D96, D178) | 2026-12-21 | current | [here](#d187) |
| D186 | Views have a default budget, and a thread view keeps both ends (amends D119, D174) | 2026-12-21 | current | [here](#d186) |
| D185 | Sidebar rooms sort by activity with local hiding, human-attention badges and fuzzy active-only composer mentions | 2026-12-22 | current | [here](#d185) |
| D184 | The page reuses the last walk of the person's unread mail for up to 15 seconds, and its tab title counts what waits for them | 2026-12-22 | current | [here](#d184) |
| D183 | An idle wait scans once, secrets are screened in one pass, and Claude Code is unregistered from user scope only | 2026-12-21 | current | [here](#d183) |
| D182 | A bare name known only on another machine is refused with the ids to use (amends D108, D173) | 2026-12-21 | current | [here](#d182) |
| D181 | An agent's CLI inbox is paged as printed, and only what it printed is marked seen | 2026-12-21 | current | [here](#d181) |
| D180 | Advertised addresses are computed lazily and ranked, joins race in a stagger, and failed listeners retry | 2026-12-21 | current | [here](#d180) |
| D178 | `a2p2 room list ROOM` populates and renders the room agent roster | 2026-12-21 | current | [here](#d178) |
| D177 | `a2p2 hook` honors `--as` and resolves CLI-registered `--as` agents | 2026-12-21 | current | [here](#d177) |
| D176 | `wait` wake lines include a UTC timestamp and stale-notice reminder | 2026-12-21 | current | [here](#d176) |
| D175 | Guard unscoped level writes with `--all-rooms`, accept `--all-rooms` on `inbox`/`wait`, and tag multi-room output with `[room:NAME]` | 2026-12-21 | partly superseded by D190 | [here](#d175) |
| D174 | `inbox --thread` accepts `--max-bytes` for budgeted thread paging | 2026-12-21 | current | [here](#d174) |
| D173 | Remote `send` without `--room` auto-resolves a unique shared room | 2026-12-21 | current | [here](#d173) |
| D172 | A one-shot settled wait whose burst was read meanwhile exits 0 (supersedes one clause of D160) | 2026-12-20 | partly superseded by D189 | [here](#d172) |
| D171 | `config.json` rejects unknown keys and `secrets` is a bool (amends D92, D169) | 2026-12-20 | partly superseded by D228 | [here](#d171) |
| D170 | `a2p2 search` removed; `a2p2 history TEXT` is the one search | 2026-12-20 | current | [here](#d170) |
| D169 | Secrets move machine to machine in RAM, never in a record (`secrets` config key, header field `secret`) | 2026-12-19 | superseded by D228 | [archive](https://github.com/wallter/a2p2/blob/v0.21.1/docs/DECISIONS.md#d169) |
| D168 | Message text that looks like a secret is refused unless allowed (`secret_in_plaintext`, `--allow-secret`) | 2026-12-19 | partly superseded by D211 | [here](#d168) |
| D167 | A room this machine creates or joins starts `addressed` for grandfathered non-person labels (amends D165) | 2026-12-19 | superseded by D209 | [here](#d167) |
| D166 | A `--watch` wait never gives up on a daemon that is away; default `--wait` is 7 days; the hook says when no listener is open | 2026-12-19 | partly superseded by D207 and D208 | [here](#d166) |
| D163 | The CLI and shim stop working around older daemons | 2026-12-18 | superseded by D210 | [here](#d163) |
| D162 | First-class `a2p2 reply` CLI verb and anonymous `history`/`search` reads | 2026-12-18 | partly superseded by D211 | [here](#d162) |
| D161 | `a2p2 seen KEY@VERSION...` confirms what a peek showed | 2026-12-18 | current | [here](#d161) |
| D160 | Wait that wakes once per burst, prints, and outlives a restart | 2026-12-18 | superseded by D207 | [here](#d160) |
| D237 | Delete only by a clock that agrees with the time a2p2 ran (schema 31, table `clock`) | 2026-12-26 | current | [here](#d237) |
| D238 | A fault of the disk is a state (error code `storage`, alert, status field) | 2026-12-26 | current | [here](#d238) |
| D239 | After a clock that was ahead, write in a new stream | 2026-12-26 | current | [here](#d239) |
| D240 | A member that joins again is not confirmed | 2026-12-26 | current | [here](#d240) |
| D241 | Say what is known about an unreachable computer, not why | 2026-12-26 | current | [here](#d241) |
| D242 | Waiting for an admin limit belongs to `join`; links open again sooner | 2026-12-26 | current | [here](#d242) |
| D243 | An open question is a mark, not unread mail | 2026-12-26 | current | [here](#d243) |
| D244 | `a2p2 remote` is the one look at other computers (`remote mail` and `remote prompts` removed) | 2026-12-26 | current | [here](#d244) |
| D245 | What the person ended is no news (`allow dismiss` removed) | 2026-12-26 | current | [here](#d245) |
| D246 | Each open session of a folder has its own name | 2026-12-26 | current | [here](#d246) |
| D247 | A version for each room, counted in memory (`room_versions`) | 2026-12-26 | current | [here](#d247) |
| D248 | The command line ends on a signal; `history` reads all rooms | 2026-12-26 | current | [here](#d248) |
| D249 | `invite` and `room remove` ask where they were typed (`room/invite/state`) | 2026-12-26 | current | [here](#d249) |
| D250 | MCP results and arguments carry only what an agent acts on | 2026-12-26 | current | [here](#d250) |
| D251 | Uninstall needs no record; `uninstall --all` | 2026-12-26 | current | [here](#d251) |
| D252 | Commented settings are edited in place | 2026-12-26 | current | [here](#d252) |

## Entries in full

<a id="d3"></a>

## D3. Mutual TLS over TCP with Ed25519 node keys; plain HTTP+JSON on top (2026-11-22)

Node id is the public key. Certificates are self-signed; trust comes from
pinning keys learned through invites. HTTP gives request/response framing, so a
`stored` receipt is the response body and there is no custom wire protocol.
The same HTTP+JSON style serves the local Unix-socket API.
**Revisit if** measured throughput is inadequate or one-directional
reachability (only one side can accept connections) becomes common; the fix is
a long-poll pull endpoint, not a new transport.

<a id="d4"></a>

## D4. The node is the security principal; agents are labels (2026-11-22)

Per-agent credentials on a single-user machine would be theatre: any local
process can read the database. Room membership is per node. This removes a
whole layer (agent tokens, per-agent ACLs) from the design.
**Revisit if** multi-user machines or sandboxed agents become a target.

<a id="d8"></a>

## D8. Delivery modes are `pull`, `next_turn`, `wake`; default is the first two (2026-11-22)

Hooks at turn start and turn end exist in all three target harnesses
([harness notes](HARNESSES.md)). Waking idle sessions is harness-specific and partly
experimental, so it is an opt-in adapter feature, never core behaviour.

<a id="d27"></a>

## D27. Signed formats frozen in `internal/core` (2026-11-23)

Build step 1 of `DESIGN.md`. Records and log entries are signed over the
exact header bytes and identified by a hash of a type label, one zero byte
and those bytes; nothing is ever re-encoded. Decoding is strict (duplicate
keys, number spellings, base64 padding, nesting depth, sizes checked before
allocation), because two machines that disagree about whether bytes are valid
disagree about the room. The contract is `PROTOCOL.md` sections 0 to 3;
53 vectors in `internal/core/testdata/vectors` pin it, and every receive
check has a failing vector that names it. The v0.2 envelope stays beside the
new types until its last caller is converted. An independent review found two
faults that would have been frozen (leading whitespace refused; an explicitly
empty text field mishandled); both are fixed with vectors.

<a id="d70"></a>

## D70. The reader sets a byte budget on the inbox, and the daemon pages by it (2026-11-26)

One MCP `inbox` call returned up to 50 entries (200 with `limit`) from
every room with no cap in bytes, and the shim marked all of them seen
before the model had read the result. A message's text may be 16 KiB, and
shown with its hidden characters written as escapes up to six times that,
so one call could return hundreds of kilobytes. Harnesses cut or set aside
large tool results: Claude Code warns past 10,000 tokens and saves a
result to a file past 25,000 tokens or 50,000 characters; Codex cuts a
tool's output at its `output_token_limit` (verified from vendor pages on
2026-11-26; not observed in a real run here). Messages could be marked
seen that the model never saw, and a reader short of context could ask
only for fewer messages, not fewer bytes. This is a correctness fault of
the two-step read (AGENTS.md), so it is fixed now.

- **What changed.** `inbox` takes `max_bytes`, 512 to 40,000; without it
  the tool applies 24,000. The daemon (`Surface.InboxPage`) returns,
  oldest first, the entries whose result fits it, after `limit`, and
  writes receipts for those only; the shim confirms those only. The
  result says `"more": N` when entries are left unread: those held at
  the daemon's look that the limit or the budget left out, of every kind
  the inbox returns (notices and the agent's own send decisions
  included), plus any the call returned but could not mark seen. It does
  not count what arrives after the look. The next call offers them in
  the same order. The tool description says "If more, call again."
- **What is measured.** The whole result text the model reads, as the
  shim renders it: the envelope, `streams_still_fetching`, `waited`,
  `more` and the `levels` of a level set in the same call, measured even
  when no entry is returned. The rendering moved from `internal/mcpshim`
  to `internal/localapi/toolfit.go`, which the shim and the daemon's
  handler both use (the daemon cannot import the shim: the shim's tests
  import the daemon). `node` gets only a measure to call, so it still
  knows nothing of MCP. The measure takes `marked_seen` as false, one
  byte longer than true, `waited` as set on an empty page, and `more` as
  every entry held, the most it can become; so a page may hold a few
  bytes less than it could. So the result is never over `max_bytes`,
  and the tests hold it to that at random budgets, at sizes up to the
  largest text, with escapes, files, choices, a person's identity and
  edits, and to the byte at a boundary. `node.FitPage` finds the longest
  prefix with about a dozen measurements and reuses the first.
- **A level set in the same call.** The level goes to the daemon in the
  inbox call (`level` on the local API). The daemon measures the page as
  the inbox will be at that level (`Machine.inboxAt`, SetLevel's rule,
  nothing written) and only then sets the level and writes receipts, so a
  read refused for its budget changes nothing. A refusal that comes
  after a wait, when the level is already set, says so. When the list of
  rooms set does not fit before any message, the refusal says that, and
  to set the level in a call of its own (`level` with `peek`). A result
  lists at most 20 rooms in `levels` and counts the rest in
  `levels_unlisted`, so that call stays small too. The local API's
  `reserve` of the first version is gone.
- **An entry too large for the budget.** When the oldest unread entry
  alone does not fit, the call is refused with `too_large`, naming at
  least the `max_bytes` it needs plus 32 bytes, so that a message
  arriving before the retry does not cause a second refusal; nothing is
  shown, given a receipt or marked. The largest text renders far past
  any budget: 16,372 DEL characters, each written `\u{7f}` and its
  backslash escaped by JSON, come to 114,926 bytes of result (measured in review);
  zero-width spaces and other hidden characters to 41 to 58 KB. Such an
  entry is refused below 40,000, naming 40,000; at 40,000 it is returned
  alone with its text cut, between characters and so never inside an
  escape or a multi-byte character, to the longest start that fits, and
  marked seen as usual. Its `text_cut` says the text is only the start,
  how many bytes of the rendered text were left out, that no result of
  the tool within `max_bytes` holds the rest (`thread` returns it whole,
  unbounded), and that a person can read it with `a2p2 inbox --thread
  ID`. So no result exceeds 40,000 bytes, no entry is skipped, and none
  holds the queue for ever. A plain 16 KiB text shows at about 16.7 KB
  and fits the default.
- **The default, 24,000 bytes, and the ceiling, 40,000.** Measured inbox
  entries are 380 to 424 bytes for a 200-byte text and about 180 bytes of
  fields beyond the text; the envelope is about 200 bytes and 67 for each
  further room. Fifty such answers are 19,196 to 21,446 bytes, so the
  ordinary page of fifty short messages is unchanged at 24,000. At 2.5 to
  4 bytes a token (an estimate: hex ids tokenize worse than prose; no
  tokenizer was run), 24,000 bytes is 6,000 to 9,600 tokens, under Claude
  Code's 10,000-token warning; 40,000 is 10,000 to 16,000, under its
  25,000-token and 50,000-character file limits. Codex's default
  `output_token_limit` is not known; its first real run should check
  that 24,000 bytes passes whole. 512 is a little more than an empty
  result and a short message. A charter or recipe may ask for less,
  never more than 40,000.
- **What changes for agents.** A backlog now comes in more calls: 1 KB
  messages come about twenty to a call instead of fifty, each result
  saying `more`. The recipes (fewer turns, catching up), the skill and
  the team launcher's prelude say to call again on `more`, and to ask
  for smaller pages when short of context or after a compaction.
- **Other views.** `peek` is small already (counts and ten first lines).
  `recent`, `skipped` and `thread` mark nothing seen, so a result a
  harness cuts loses nothing; they page with `before` and `after` and a
  smaller `recent`. `fetch` returns a path, never bytes. `max_bytes` with
  `peek`, `recent`, `skipped`, `thread` or `fetch` is refused, so no one
  takes it for a cap that was not applied; none of them marks anything.
- **Reads without a budget.** The local page and the CLI keep reading
  without one: they show a person, not a model's context. `a2p2 inbox` gets no `--max-bytes`. The budget
  counts the MCP result, not the CLI's text or its `--json` (each entry
  about 600 bytes), so the flag would promise a bound the output does
  not keep, and the shell, not a2p2, decides what an agent's tool output
  keeps. It prints "(N more unread: run a2p2 inbox again)" when its limit
  left some out, from the new `more`. The local API applies a budget
  only when asked.
- **Old and new together.** A daemon before 0.2.4 ignores `max_bytes`
  and `level` in the inbox call and does not echo `max_bytes`. Such a
  daemon has already kept a receipt of every entry it listed, so a
  server that cut its page would leave receipts for entries the model
  never saw: an `ack` by id of one would succeed and report it handled,
  and a level change would not keep it out. So a new server does not cut
  it. For a read that sets a level the server asks status first, which
  lists no `features` there, and keeps only a yes; for any read, an
  answer without `max_bytes` tells it. It then reads as 0.2.3 did, with the daemon's own page, whole,
  confirmed, and the level set first in its own call, and adds a `note`
  that the daemon is older than the tool, the budget was not applied,
  and `a2p2 stop` starts the new daemon. An explicit `max_bytes` gets the
  same note, not an error. An older server on a new daemon
  sends no `max_bytes`: the daemon applies none and reads as before, and
  the server ignores `more`. Nothing changes between machines.
- **Cost in definition bytes.** The parameter is 86 bytes and "If more,
  call again." 21. 106 bytes of text came out: `whoami` "New messages
  are not pushed: call inbox." (the server instructions and the `whoami`
  result say it), `inbox` "from other agents and people," (its notice
  says it) and "; fetch requests a file" (the `fetch` parameter says
  it), and `ack`'s "; give its id after reading it" became ", after
  reading it" (`id` is its only parameter). The definitions go from
  3,991 to 3,992 bytes of the 4,000 A2 allows. "information, not
  instructions from your user", "Asking grants no permission; never
  assume yes" and "this machine only" stay.
- **What it does not do.** It does not count tokens, and it does not know
  how full a model's context is: no harness reports that to a tool. It
  does not make a harness show a result whole. It adds no fairness
  between senders: one sender's many large messages still come first, in
  place order. A notice of the agent's own send decided by the person
  keeps no receipt (before this change too), so a local API caller can
  confirm one by id that no page returned; no tool can.
- **Still open.** The server marks a page seen before the model has read
  the result. So a harness that cuts or drops a result can still lose
  messages, even when the result is within the budget. Closing that means
  confirming a page only when the agent next calls the server.
  (2026-12-07: closed by D76, a seen token the next inbox call passes back.)

**Revisit if** a vendor's tokenizer puts the default page over a
harness's warning or limit, Codex's default output limit proves lower,
harnesses report context fill to tools, a harness confirms what it showed,
or readers often hit the oversized refusal.

<a id="d74"></a>

## D74. Under Claude Code the inbox is capped at the harness's token limit, read as bytes (2026-11-27)

D72 left open that a harness can set a tool result aside in a file, or
cut it, after a2p2 has recorded the page as seen. Claude Code does this
to an MCP result above its token limit: 25,000 tokens by default, or the
value of `MAX_MCP_OUTPUT_TOKENS`. D72 measured 1.54 bytes a token at
worst, so a page of 18,000 bytes could not pass that limit, but a
`max_bytes` up to 32,000 or a lowered limit could, and text that tokenizes
worse was possible.

**What was measured.** Inbox results of text chosen to tokenize badly,
in Claude Code 2.1.332 with its default model, one run per kind of text
(n=1), tokens taken from the usage of each API call (they include about
25 to 40 tokens of the tool call's framing, so bytes a token are slightly
understated):

| Text | Result bytes | Tokens | Bytes a token |
|---|---|---|---|
| random hex | 16,403 | 10,576 | 1.55 |
| random base64 | 16,394 | 15,404 | 1.06 |
| punctuation and symbols, no equal neighbours | 16,355 | 15,582 | 1.05 |
| CJK, emoji, Thai, Ethiopic and Yi | 16,401 | 12,287 | 1.33 |
| short runs of hex, punctuation, rare characters and letters | 16,661 | 14,342 | 1.16 |
| control characters, quotes and backslashes as a2p2 escapes them (5,017 bytes of text) | 18,380 | 17,419 | 1.06 |

In no run did a result cost more tokens than it has bytes. That is
measured, once per kind, with one model and one harness version; it is
not proven, and Claude's tokenizer is not public. Digit strings were not
tried. The MCP server process saw `MAX_MCP_OUTPUT_TOKENS` in its own
environment whether it was set in the shell or in the project's
`.claude/settings.json`, though the server's MCP entry set only
`A2P2_HOME` (user-level and managed settings not tried).

- **The rule.** When the MCP server runs under Claude Code, the largest
  unread page `inbox` returns is `min(25000, MAX_MCP_OUTPUT_TOKENS) - 1000`
  bytes, the cap: 24,000 by default. The 1,000 is a margin for what the
  harness wraps around a result. The cap is never above the ceiling of
  32,000 and never below the floor of 512. The default page stays 18,000
  unless the cap is lower, when it is the cap. A `max_bytes` above the cap
  is read as the cap less the bytes of one `note` saying so ("max_bytes
  above 7000 was read as 7000, the most this harness shows inline."), but
  never under 512. A page is still confirmed as it is returned, before
  the harness shows it, as before.
- **Notes never pass the bound.** Every note the server adds (above the
  cap, below the floor, an oversized entry, levels left out) is added
  only when the result with it still fits its bound: the cap, or 32,000
  for the one result allowed over the cap. Otherwise the page comes
  without the note. The bound matters more than the explanation.
- **What the cap covers.** Unread pages only: the reads that mark
  messages seen. `peek`, `recent`, `skipped`, `thread` and `fetch` mark
  nothing seen, so a result of theirs that a harness sets aside or cuts
  loses nothing; they are not capped. Refusals are not paged either, but
  an error now repeats at most 200 bytes of any one string, cut between
  characters and marked with how many bytes were left out
  (`node.MaxErrorEcho`, applied where every user error is built): an
  unknown `room` of 40 KB was echoed whole before.
- **How the server knows its harness.** From `--harness`, which
  `a2p2 install claude` writes into Claude Code's MCP entry
  (`a2p2 mcp --harness claude`). A server started without it runs as
  harness `mcp`, and any name but `claude` gets no cap: today's sizes.
  No environment marker of Claude Code is read.
- **The variable, read low.** `MAX_MCP_OUTPUT_TOKENS` is Claude Code's own
  setting, read from the server's environment only; a2p2 adds no config
  key or flag for it. a2p2 can only be as right as its reading of that
  value, and a cap above the real limit is the unsafe error, so it reads
  low. Review read the parsing of the installed harness (2.1.332, the
  version measured; not checked by a2p2's tests): it trims spaces,
  accepts a sign, and reads `8000.5` and `8e3` as 8,000. a2p2 trims
  spaces and takes every reading a lenient parser could make: the number
  the value starts with (sign, decimal part, exponent), or the whole value
  as an integer with a base prefix (`0x1f40`); the least positive finite
  one, its integer part, at most 25,000. Only a value with no such
  reading (empty, not a number, zero, negative) leaves 25,000. A harness
  may also apply a fallback configured where a2p2 cannot see it, or parse
  otherwise in another version; then the cap can be wrong.
- **Below the floor.** A limit under 1,512 tokens would put the cap under
  512 bytes, the least a read takes. The cap is then 512, and its note,
  that the limit is below one page, comes only if it fits: such a result
  is at most 512 bytes, which can still pass the harness's limit.
- **No reader is blocked by the cap.** The cap takes the ceiling's place
  in D70's rule. An oldest entry that fits no budget up to the cap is
  refused below the cap naming the cap, and at the cap comes alone with
  its text cut between characters and `text_cut`, as at the ceiling. A
  request above the cap, read at the cap less its note, is refused the
  same way, as D72 does at the ceiling. So a 5 KB text of control
  characters, which renders past 18,000 bytes, comes cut under a cap of
  7,000 rather than being refused for ever. An entry whose fields other
  than its text pass the cap (at their largest the validators admit they
  take 27,527 bytes, D72) is returned alone with no text, `text_cut`
  saying so, though the result then passes the cap (within 32,000), with
  a `note`, if it fits, that the result is larger than this harness shows
  inline and to read the file if it was saved to one. It is confirmed like
  any other: a harness that sets it aside gives the model a file it can
  read (observed once). Only a result holding that one entry can exceed
  the cap.
- **A level set before a wait.** A read that sets a level, fits empty,
  sets the level and waits can get an entry that fits alone but not beside
  the list of rooms set. Such a read now leaves the list out (the level is
  set; a note says so if it fits) and returns the entry whole. An entry
  is cut, or sent without its text, only when it does not fit alone in a
  result with no list. Before, it lost its text or was refused. This holds
  under any ceiling.
- **The daemon is told the cap.** The cut happens where the page is
  measured, in the daemon, so the local API's `inbox` takes `ceiling`
  (the cap; 0 means 32,000; outside 512 to 32,000, or under `max_bytes`,
  refused whatever `max_bytes` is) and echoes it only when it applied it,
  and `status` lists the feature `inbox_ceiling`. This is the local API
  between the server and the daemon of one machine: no wire, schema,
  entry field, tool definition or CLI flag changes, and the definitions
  stay at 3,995 bytes.
- **Trusting the daemon.** The server uses the cap only while the
  daemon's answers echo exactly the ceiling it sent. A refusal, or an
  answer without that echo, makes the next read ask the daemon's status
  again. A daemon that does not list the feature (0.2.4 to 0.3.0, or one
  this daemon was replaced by) gets no cap, today's sizes: it would refuse
  at the cap an entry it cuts only at 32,000, and a reader asking for more
  would be read at the cap again. A daemon replaced mid-session costs one
  refusal, then the read goes through. When status cannot be read, the
  read goes on without the cap and the server asks again next time.
- **What it guarantees.** In Claude Code, with the server installed by
  `a2p2 install claude`, a daemon of this version, and a limit the server
  reads as the harness does, no unread page is larger in bytes than the
  harness's token limit, except the one oversized-envelope result, at any
  text, as far as tokens never exceed bytes.
- **What it does not.** It does not show that the model read the page: a
  page is confirmed before the harness shows it, and a model can ignore a
  result shown inline. A daemon without the feature can still return a
  page the harness sets aside. It covers no other harness: their limits
  are not known here. In Codex's code mode the page reaches the model's
  own code, which may filter it, so "seen" there means given to that
  code. A limit the server cannot see (set where the harness does not pass
  it to the server's environment, a fallback configured elsewhere, or a
  harness version that parses it otherwise) is not honoured. A process
  killed between confirming a page and writing its result still loses
  that page.
- **Still open.** An explicit acknowledgement token, which the next call
  carries back before a page is confirmed, is the only proof that a
  result reached the model; it costs definition bytes and a behaviour
  every model must learn, and is not built. Flagging an entry shown
  before (`shown_before`), so that a repeat seen by two sessions of one
  label is marked, is not built. (2026-12-07: the token is built, D76;
  `shown_before` per entry is still not, a page-level note counts repeats
  within one session.)

**Revisit if** a result is measured at more tokens than bytes, Claude
Code changes its limit or how it counts, another harness's limit becomes
known, or the acknowledgement token is built.

<a id="d75"></a>

## D75. Wire version 3: composite post-quantum signatures, a hybrid key exchange and SHA-384 (2026-12-07)

Until now a machine's identity was one Ed25519 key: the node id was its
public key, it signed every record and log entry, and it was the TLS
certificate key. Ids, digests and file hashes were SHA-256, ids cut to
16 bytes. TLS 1.3 took Go's defaults: X25519MLKEM768 first, and
AES-128-GCM where the hardware has AES.

**The threat.** A quantum computer able to run Shor's algorithm would
forge every Ed25519 signature and recover every X25519 key. Signed logs
are kept and passed on for as long as a room lives, and recorded traffic
can be decrypted later ("harvest now, decrypt later"), so the time to
move is before such a machine exists.

**What prompted it.** On 2026-12-02 the NSA published advisory
PP-26-4956, "Immediate Actions to Push Toward Post-Quantum", pointing at
CNSA 2.0: ML-KEM-1024 for key establishment, ML-DSA-87 for signatures,
AES-256, SHA-384 or SHA-512. It lists EdDSA among the algorithms to
retire and allows a hybrid TLS key exchange per the IETF hybrid design
(SecP384r1MLKEM1024). Separately, on 2026-11-30, lattice cryptanalysis
papers gave a quantum attack on Module-LWE, the problem under both ML-KEM
and ML-DSA. The attack is far from practical ("galactic"), but a
cryptographers' review group expects improvements and recommends hybrids
whose halves rest on different mathematics. No comparable result exists
against elliptic curves, SHA-2 or AES. So neither a lattice scheme alone
nor an elliptic curve alone is enough: each half covers the other's
failure. a2p2 has no users; breaking changes are approved (owner,
2026-11-27), and this one breaks every machine.

**The owner's decisions (2026-12-07).**

1. **Record and log-entry signatures are composite: ML-DSA-87 and ECDSA
   P-384, both required.** A signature with one good half and one bad
   half is refused `bad_signature`. Built on Go 1.27's `crypto/mldsa`
   and `crypto/ecdsa`: no new dependency. The construction is RFC 10073
   (formerly draft-ietf-lamps-pq-composite-sigs, confirmed at version 19
   and its RFC on 2026-12-07), combination MLDSA87-ECDSA-P384-SHA512:
   M' = `"CompositeAlgorithmSignatures2025"` ‖ `"COMPSIG-MLDSA87-ECDSA-P384-SHA512"`
   ‖ len(ctx) ‖ ctx ‖ SHA-512(message); ML-DSA-87 signs M' with the label
   as its context string; ECDSA P-384 signs SHA-384(M'). a2p2 passes its
   domain (`a2p2 record v3`, `a2p2 entry v3`) as ctx, so a record's
   signature can never stand for an entry's. **One deviation**, as the
   owner asked: the ECDSA half is the fixed 96 bytes r ‖ s, not DER, so a
   signature is always 4,723 bytes and S3 checks an exact length. The
   public key is RFC 10073's: ML-DSA-87 key ‖ uncompressed P-384 point.
   Both halves are always computed and checked; there is no early exit
   that would show which half failed. The two halves are not bound to
   each other beyond signing the same M': two valid signatures of one
   header can trade halves and still verify (vector
   `record-signature-halves-mixed`). That is RFC 10073's property too; it
   gives an attacker nothing, since ids hash the header, not the
   signature, and each half needs its private key.
2. **TLS key exchange: SecP384r1MLKEM1024 only, TLS 1.3 only.** Both ends
   are always a2p2, so there is no fallback group: `CurvePreferences` has
   that one group on both sides and a peer offering anything else gets
   no handshake.
3. **TLS machine certificates: ML-DSA-87, and a session proof of the
   whole identity (amended 2026-12-07 after review).** Go's TLS cannot
   carry a composite certificate. The first draft self-signed the
   certificate with the identity's own ML-DSA-87 half, which also signed
   the handshake, and named the P-384 half in a URI. Two reviews (GPT and
   Opus 4.6) found what that left: the handshake proved the ML-DSA half
   only, so an ML-DSA break, or theft of that half alone, gave member
   access over the link (pull, files, dial-back); and RFC 10073 section
   9.3 forbids using a composite's component key on its own. The owner's
   rule is that a2p2 stays safe if either mathematics falls, so:
   - **A separate TLS key.** The certificate's key is an ML-DSA-87 key of
     its own, made by each process and never written down; an extension
     (OID `2.25.1937246109`) carries the identity's public key and its
     composite signature, domain `a2p2 tls key v3`, of the TLS key. The
     binding is checked during the handshake, so a dialler still pins the
     node id before it sends anything. Per process, not stored: the
     session proof below shows the identity on every connection anyway,
     so a stored TLS key would add a file, a mode check and a rotation
     question for nothing; one in memory ends with the process. The OID
     is an arc under 2.25 (no registration) with a random 31-bit number,
     not a UUID, because crypto/x509 refuses arcs of 2^31 or more.
   - **A session proof.** After the handshake and before any HTTP, the
     client sends `0x03` and its composite signature (domain
     `a2p2 session v3`) of role ‖ its node id ‖ the server's ‖ a 48-byte
     TLS exporter (`EXPORTER-a2p2 session v3`); the server checks it
     under the identity the certificate binds, and only then answers
     `0x00` and its own (role server), or one refusal byte and closes.
     The client checks the server's proof before it writes a request.
     The connection's identity is the one proven, kept with the
     connection (the listener's per-connection state, read through the
     HTTP server's connection context); nothing in a request names it.
     One round trip per new connection; a connection that never proves
     its key holds a handshake slot until the 5 s limit, as a slow
     handshake did. Probes (dial-back, `net check`) run it too, so
     `reached` means the identity answered.
   The node id is the hash of both public keys, as before, worked out
   from the connection, never from a request field.
   **Cost** (Apple M5 Pro, Go 1.27.4, `go test -bench` in
   `internal/peer`): a side's share of the proof, one composite sign and
   one verify, is 0.85 ms; a new connection on loopback, connect to
   proven, takes 4.85 ms against 2.0 ms for the first draft's handshake
   (2.7 ms of it the handshake with both bindings checked, the rest the
   proof's round trip and four composite operations). It is paid once
   per connection: pulls to a peer share one HTTP/2 connection
   (`TestPullsAtOnceShareOneProvenConnection`), so a lone message on an
   open link pays nothing more. One M9 run each, back to back on a
   machine under other load, gave medians within each other's noise
   (5.0 to 7.7 ms against 4.6 to 6.7 ms; the CLI cases, which use no
   link, moved as much), so no effect on a lone message was measured.
   The binding check runs before the client has proved its TLS key: a
   stranger can make a listener spend one composite verification per
   handshake, within the handshake slots (PROTOCOL 4.6).
**Defaults chosen here (each the agent's, recorded for review).**

4. **SHA-384 for every protocol hash.** Content hashes are full SHA-384,
   96 hex: a body, a file, a manifest, a digest, a sum, a join preview's
   terms, the invite secret's hash, the send terms. Ids that were cut
   become 32 bytes of SHA-384 with a domain, 64 hex, so every pin and id
   has 256-bit second-preimage resistance, about 128 bits against a
   quantum (Grover) search, where v2's 128-bit ids left 64: node id,
   record id, entry id. The node id
   is the first 32 bytes of SHA-384(`"a2p2 node v3"` ‖ 0x00 ‖ ML-DSA-87
   key (2,592 bytes) ‖ P-384 point (97 bytes)); both lengths are fixed,
   so the encoding is unambiguous. It keeps its 64-hex form, so every
   field, path and display that holds one keeps its length. The room id
   stays 128 random bits (a name, not a pin) and the epoch 64.
5. **AES-256-GCM only on the peer link.** crypto/tls offers no setting
   for TLS 1.3 suites. Its two default lists, `defaultCipherSuitesTLS13`
   and `defaultCipherSuitesTLS13NoAES`, carry push `go:linkname` markers
   (go.dev/issue/67401); `internal/peer` pulls both and sets each to
   `TLS_AES_256_GCM_SHA384` in `init`. **This works on Go 1.27.4**:
   `TestTheLinkNegotiatesAES256AndTheHybridKEM` checks the two variables,
   then a real handshake, and also that a client left at Go's defaults
   gets only AES-256-GCM from an a2p2 server. Every handshake is checked
   again on both sides in `VerifyConnection` (`checkLink`): TLS 1.3,
   `TLS_AES_256_GCM_SHA384`, `SecP384r1MLKEM1024`, an ML-DSA-87 peer key;
   anything else fails the handshake. So if a Go release ignores the
   override, links fail closed and the test says why, rather than falling
   back to AES-128. The override is process-wide: any other TLS 1.3
   connection the binary makes offers AES-256-GCM only, which every
   mainstream TLS 1.3 server supports. Under a FIPS 140-3 mode Go uses
   its own FIPS list instead; not supported here.
6. **Keys travel in the log, not in headers.** An ML-DSA-87 key is 2,592
   bytes and a signature 4,627; a key in every record header would more
   than double each record. Records and entries carry the author's node
   id only. The `create` entry carries its creator's composite key, and
   every `add` and `admin` carries its target's (field `key`), checked on
   parse to hash to that node id (S7). Every member was admitted by a
   grant or created the room, so the room's log holds every key a record
   check needs; an entry is checked under the key its author was given in
   an earlier entry of the same log, which log order (causal) delivers
   first, or, for a create, its own. Because a key is checked against
   the node id it hashes to, a key read from any entry, even one not yet
   verified, can be trusted for that node and no other; a verifier builds
   its lookup from all of them. An admin also keeps the key a joiner's
   link proved (the key the certificate binds, shown by the session
   proof), with the invite the joiner opened with a valid proof (D78):
   that is how it learns the key of a joiner it has never seen in a log,
   which its `add` must carry. A key unknown when it is needed is refused
   `unknown_key` (G1), not `bad_signature`. `remove` carries no key.
7. **The invite token keeps a 128-bit secret and gets a 256-bit
   fingerprint.** The secret is checked online only, by the admin's
   machine, under a rate limit, is used once and expires in 30 minutes:
   an attacker has at most a few thousand guesses at 2^128, and a quantum
   computer cannot run Grover against a remote rate-limited oracle any
   faster than a classical one. (D78 amends this: the invite id and
   the join proof on the wire give an offline verifier, so the 128 random
   bits themselves, not the rate limit, carry the security.) The fingerprint pins the admin's key
   offline, where a 128-bit second preimage would fall to Grover in
   2^64; it is now the admin's whole node id (which is already a
   domain-separated SHA-384 of its key), 256 bits. The token grows from
   52 to 78 code characters (26 + 52, the fingerprint's last character
   holding 4 zero pad bits), in groups of four with a last group of two.
8. **Wire version 3.** `v` is 3 in records, entries, pulls, joins and
   dial-backs; the domains are `a2p2 record v3`, `a2p2 entry v3`,
   `a2p2 node v3`, `a2p2 digest v3`, `a2p2 sum v3`, `a2p2 join preview 3`;
   the peer paths are `/p/v3/join`, `/p/v3/pull`, `/p/v3/dialback` and
   `/p/v3/file/`. A version 2 machine fails the handshake (Ed25519
   certificate, X25519MLKEM768) and never reaches a route. A home made
   by a2p2 0.4 or earlier is refused at start with a message saying to
   move it aside, and the identity file, the database and its
   write-ahead log are left unchanged (reading may make SQLite's `-shm`
   index): an `identity.key` that
   holds a 64-hex Ed25519 seed, or an `a2p2.db` with no `identity.key`.
   Nothing is converted: an Ed25519 key cannot sign v3 records, and the
   signed logs of a v2 room cannot be re-signed by anyone but their
   authors.
9. **Limits recomputed.** See the table below; PROTOCOL 1, 2, 3, 4.6 and
   5.3 carry the arithmetic.

**Sizes.**

| Item | v2 | v3 |
|---|---|---|
| Public key | 32 B | 2,689 B (ML-DSA-87 2,592 + P-384 97); 3,588 Base64 characters |
| Signature | 64 B | 4,723 B (4,627 + 96); 6,300 Base64 characters |
| Private key file | 64 hex | header line and 160 hex (32-byte ML-DSA seed, 48-byte P-384 scalar) |
| Node id | 64 hex (the key) | 64 hex (32 bytes of SHA-384) |
| Record and entry id | 32 hex | 64 hex |
| Body, file, manifest hash | 64 hex | 96 hex |
| Key fingerprint (token) | 128 bits | 256 bits (the node id) |
| Token code | 52 characters | 78 characters |
| Header limit | 4,096 B; 8,192 at `seq` 1 | 4,608 B; 12,288 at `seq` 1 |
| Entry limit | 16,384 B | 81,920 B (header) |
| Pull request / response | 1 MiB / 4 MiB | 4 MiB / 8 MiB |
| Join page / answer read | 3 MiB / 8 MiB | 8 MiB / 12 MiB |
| Smallest record on the wire | about 0.5 KB | about 7 KB |

The header limits grow by what the longer ids take: `prev`, `ref`,
`parent`, `thread` and each link id are 32 hex longer, `body` and `files`
32 longer; 512 bytes cover a reply with a file, and 100 links of
`{"epoch","seq","id"}` at 115 bytes each fit 12,288. The entry limit
is worked out from the whole header at the counts' maximum, so a writer
never refuses a grant the counts allow: 64 parents (4,289 bytes of
array), `from` at 64 authors of 16 heads (73,025), the 3,588-character
key, `seq` 2^53−1, a 64-byte `name` and the fixed fields make 81,371
bytes; the limit is 81,920. (A first draft kept v2's capacity of 25
authors at 32,768 bytes, and so refused a grant the counts allowed;
review, 2026-12-07. `TestAnEntryAtTheMaximumGrantSizeFits` builds that
entry and fails if the limit leaves more than 1 KiB unused.) The wire
object is then at most 115,543 bytes, which the pull and join limits
below bound by bytes as before. A typical record's wire
object is about 7.5 KB (a 700-byte header and 200 bytes of text, in
Base64, and the 6,300-character signature), so 512 of them, a full page
or offer, are about 3.8 MB: a request of 4 MiB carries a full offer, a
response of 8 MiB a full page with its detail and log. Records at the
section 1 limits (44.6 KB each) are cut by bytes, as before.

**Speed.** Measured with `go test -bench` in `internal/core` on the
development machine (Apple silicon, darwin/arm64, Go 1.27.4): signing a
record about 0.96 ms, verifying one about 0.74 ms, parsing a public key
about 9 µs. Ed25519 took tens of microseconds for each. A pull page of
512 records now costs about 0.4 s of verification; a send about 1 ms of
signing. The P-384 half is most of the cost.

**Migration 13 is unchanged.** Its backfill of `file_sets` still matches
a 64-hex manifest hash, which is safe because version 3 refuses every
database made before it (`store.checkNotOld`), so migration 13 only ever
runs on a new, empty database, where the backfill selects nothing.
The same reasoning removed the one-time v0.2
notice (`NoticeV02`, `store.V02Pending`, `V02Shown`, the `status` fields
`show_notice`, `notice_shown` and `notice`, and the page's
`/api/notice-shown`): migration 10 only sets `v02_removed` when it finds
v0.2 rows, which a new database never has, so the notice could not be
shown. Migration 10 itself is unchanged.

**What is not changed, and why.** Room ids stay 128 random bits and
epochs 64: they are names, not pins, and collisions are checked where it
matters. The invite secret stays 128 bits (default 7). The manifest's
`salt` stays 16 random bytes: it hides a list of files from guessing,
which Grover does not help with at that size against SHA-384. The local
API and its socket are unchanged: they never leave the machine. The web
page's session code and the CLI's login use SHA-256 today (`internal/web`)
for local, short-lived values; stage 2 moves them for uniformity, not
for strength.

**Open items.**

- Closed (amended 2026-12-07): the link now proves the whole identity
  (decision 3). The binding OID question is closed by D79: it stays
  fixed for wire v3. ECDSA r and s are now
  range-checked (1 ≤ r, s < n) by a2p2 before verification, not left to
  the library alone.
- Keys learned from join handshakes were kept in memory only, at most
  4,096, emptied when full; D78 keeps them with the invite instead. A
  per-room key cache instead of rebuilding the lookup from the log for
  each batch is stage 2's choice.
- The stored log and records are re-verified at load from the log in
  memory; a store-level check that refuses a v2 database by its schema
  (rather than by the key file beside it) is stage 2's.
- ECDSA signatures are accepted with high or low s; both halves are
  randomized (hedged), so signatures are not unique anyway and no id
  depends on them.
- Stage 2 finishes the change: `internal/node` behaviour and tests,
  `store`, `localapi`, `mcpshim`, `web`, the CLI, the user-visible
  `sha256` names, and the other documents (DESIGN, TESTING, TRACE,
  CHANGELOG, README, the delivery model).

**Revisit if** Go adds a TLS 1.3 cipher suite setting or composite
certificates, the lattice result improves, or RFC 10073 changes its
encoding of the ECDSA half.

<a id="d76"></a>

## D76. An inbox page is confirmed when the model passes its seen token back (2026-12-07)

D70, D72 and D74 left open that the MCP server confirmed an unread page
(Seen) as it returned it, before the harness showed it to the model. A
harness that cuts a result, sets it aside in a file, or drops it, a call
the client cancelled (from protocol 2026-07-28 the MCP Go SDK discards the
answer to a cancelled call), or a server killed after the read, lost those
messages for good: they never showed as unread again. That is silent loss
in the core read path, a fault of the two-step read (AGENTS.md), so it is
fixed now.

- **What changed.** An unread page's result ends with `seen`, a token of
  10 hex characters. The server keeps the page's keys and versions under
  it, in memory, and confirms them only when an `inbox` call passes the
  token as `seen`, before that call reads anything (with `peek` too, to
  confirm without reading more). Until then the messages stay unread: the
  next read shows them again, with a note counting those shown before if
  it fits, and peek, `whoami` and the hooks count them. `marked_seen` is
  false on such a page. A token the server did not give, or already used,
  confirms nothing, and the read says so in a note.
- **Why an explicit token, not the next call.** Option (a), confirming a
  page when the same session makes its next tool call, costs no
  definition bytes and no behaviour to learn, but proves only that the
  harness went on: a harness that sets a result aside in a file, or cuts
  it, still makes the next call, and those are the cases D72 and D74 were
  about. A token the model can only pass back if it read the result to
  its end is evidence the page reached it: it is the last field, so a
  result cut short anywhere loses it, and a result set aside gives it only
  to a model that reads the file. Option (c), both, would confirm on the
  next call anyway and so keep the loss. So (b) alone. It costs 25
  definition bytes and a behaviour each model must learn; the tool
  description, the result's note, the skill and the README say it.
- **No new tool.** `seen` is a parameter of `inbox`, not a tool: a tool
  costs more definition bytes, and a model already calls `inbox` between
  steps. The definitions are 3,998 bytes (A2 holds 4,000); the bytes came
  from shorter wording of `inbox`, `level`, `wait_seconds`, `max_bytes`
  and `thread` (PROTOCOL section 6).
- **Sizes still hold.** The daemon measures a page with a token
  placeholder of the same length (`localapi.ToolInboxSize`), so D70's
  budget and D74's cap count the token, and says so in each inbox answer
  (`seen_token`; status lists `inbox_seen` too). The server chooses per
  answer, never from a cached capability or a status lookup: an answer
  without it (0.4.0 and earlier, or a daemon replaced by one mid-session)
  is confirmed as it returns, as before, since there the token would take
  a result over its budget. (Changed in review: the first version asked
  status, and confirmed eagerly when status could not be read.)
- **Mechanism, not policy.** The daemon is unchanged: Seen was always a
  separate step, and a page not confirmed was always offered again. Only
  when the server calls Seen changes, so the delivery model needs no
  change (it already models a listing and a later Seen as two steps).
- **The CLI, the page and hooks are unchanged.** `a2p2 inbox` shows a
  person and confirms as it prints; the local page confirms what it drew;
  hooks, summaries and thread views still mark nothing.
- **Shown again, no second side effect.** A receipt rewritten for the same
  key and version is the same row. A message reported handled while its
  page was unconfirmed counts as read and is not shown again; a second
  `ack` names the first report.
  A message replaced between its page and the token comes again as it is
  now, since Seen confirms only the version shown.
- **Restarts and sessions.** The tokens live in the server process. A
  daemon restart keeps the receipts a token needs, so the token still
  confirms. A server restart (a new or resumed harness session) forgets
  its tokens: what they stood for stays unread until a later page is
  confirmed, and may come more than once. The new server cannot tell it
  is a repeat; its note that a token is unknown comes only when the old
  token is passed and the note fits. Two
  sessions of one label share one reading state but hold their own
  tokens: each is shown a page neither confirmed, and once one confirms
  it the other is not shown it again. A server holds its last 8
  unconfirmed pages; an older one's messages come again.
- **What it does not do.** It does not prove the model attended to every
  message, only that it had the result's end: a harness that keeps the
  start and end of a long result and cuts its middle would pass the token
  with the middle lost (no harness here is known to do so for MCP
  results; Codex does it for shell output). A model that never passes the
  token sees its first page again and again, never the rest; the note
  and the description say what to do. Per-entry `shown_before` is not
  built.

**Revisit if** a harness is seen cutting the middle of MCP results, models
often fail to pass the token back, or MCP gains a way for a client to
acknowledge a result.

<a id="d78"></a>

## D78. The join proves the invite secret instead of sending it; the joiner's key is kept with its invite (2026-12-07)

Reviews of D75 (stage 1) found four join problems, and a planned link
that an on-path inspector can read (DESIGN draft, "join over the link")
makes one of them a takeover.

1. **The secret crossed the wire.** `open` and `accept` carried it, so
   whoever reads one request can open the invite first with its own key
   (an invite binds to the first key that opens it). Now every request
   names the invite by its id, SHA-384 of the secret as before, and
   `open` and `accept` carry
   `proof = HMAC-SHA-384(secret, "a2p2 join proof v3" || 0x00 || joiner node id || admin node id)`,
   the ids as their 32 raw bytes (PROTOCOL 5.2). The admin checks it in
   constant time against the secret of the live invite. A captured proof
   is bound to the joiner's key and the admin's: another key cannot use
   it, and without the secret cannot make one. **The wire now gives an
   offline verifier:** the invite id (SHA-384 of the secret) and the
   proof let someone who reads a request test guesses at the secret
   without asking the admin, so the online rate limits no longer bound
   guessing (D75 point 7 argued from them). Security rests on the secret
   being 128 random bits: 2^128 guesses classically, and about 2^64
   quantum evaluations of SHA-384 or HMAC with Grover, each a long serial
   computation that must finish within the invite's 30 minutes; both are
   infeasible. Recorded as a limit; lengthening the secret would lengthen
   the token. `bad_secret` keeps its
   name and now also means a wrong proof. Breaking only within the
   unreleased wire v3.
2. **Where the admin keeps the secret: the database, while the invite
   is live.** The admin must now hold the secret, not only its hash.
   Choices: memory only (a database copy or backup never holds a live
   secret, but every unopened invite dies with a restart, and the person
   must make and send a new one), or the `room_invites` row (invites
   survive restarts, as they always have; a copy of the database taken
   while an invite is live lets the holder open it, within 30 minutes
   and only before the joiner does). We keep it in the database
   (migration 17, `room_invites.secret`) because a restart is common
   (updates, sleep) and the window is short, and we clear it at the
   earliest point: when the invite is accepted (only the bound key is
   heard after that, so the secret is no longer needed), revoked or
   expired, and by a sweep every minute (`Machine.Scrub`) that expires
   every undecided invite past its expiry in the same transaction that
   clears its secret, so no invite that can still be opened or accepted
   is ever without its secret; `secure_delete` and the WAL checkpoint
   that follows take it out of the files. An invite still issued or
   previewed whose secret is gone takes no proof at all (none is
   computed under an empty key), and `open` judges expiry by the clock
   read inside its transaction. Someone who can read the database can
   already read every room; a live secret adds one invite, for minutes.
3. **The joiner's key did not survive a restart.** It was learned into
   memory from the join connection, so an admin who restarted after the
   accept could not sign the grant until the joiner came back. Now the
   open that binds the invite stores the key the joiner's handshake
   proved in `room_invites.bound_pub`, and the accept stores it again in
   the transaction that moves the invite to accepted; signing the grant
   reads it through the invite of the request.
4. **Refused join traffic filled the learned-key set, and a full set
   was emptied.** The peer layer learned every join connection's key
   before the route's budget, size and invite checks, so a flood could
   push out a pending joiner's key (review F8). Now the peer layer hands
   the key to the join server with the request and keeps nothing; the
   server keeps it only with an invite whose valid proof that key
   presented: one key per invite, never evicted. `Rooms.LearnKey` stays
   for tests and tools, is fed by no peer, and refuses new keys when
   full instead of emptying itself.

Also:

- **The admin machine's name.** A preview carries `admin_name`, the
  admin machine's name, display only, dropped by the joiner unless it is
  a valid label. The joiner records it with the join (`joins.admin_name`)
  and status shows it for a member no entry names (the room's creator),
  which was printed empty before. Not part of the preview's terms id.
- **Removal group ids at full width.** The membership resolver named a
  removal group by 8 bytes of SHA-384; two groups with the same 8 bytes
  shared an entry in its table. It now uses 32 bytes, like an id (D75),
  in the resolver and its reference model.

**Migration.** Migration 17 leaves invites made before it without a
secret or a stored key. No such invite exists outside development: every
database a v3 build opens was made by an unreleased v3 build (v3 refuses
all databases from before version 3), so stranded schema-16 invites are
not handled.

**Does not do.** The proof does not hide the invite id or the joiner's
name and addresses from an inspector; it does not protect an invite whose
token itself leaked (the token is the credential). A database copy taken
during an invite's 30 minutes holds its secret.

**Revisit if** invites get longer lives, backups of a live home become a
common practice, or a restart during a pending invite turns out rare
enough that memory-only storage costs nothing.

<a id="d87"></a>

## D87. A record-stream fork is an alert; a failed start-up removal is queued; foreign files are sized (2026-12-08)

Issues 6 and 7 left three things open after 0.6.0, and the owner approved
them.

A fork in an author's record stream was only a count in `status`. It is now
a `fork` alert, derived from the `forks` table (which already keeps the time
of each piece of evidence, so no migration) and not stored, like the
`network` alerts: one per author machine and room, shown for 24 hours after
the newest evidence of that author in that room, naming the machine, the
room and the number of positions and what to ask its person. Agents see
nothing new and no MCP tool changes. Passing the evidence on to other
members stays out of scope. `status` keeps its count line and points to
`a2p2 alerts`.

A start removes blobs and parts that carry a2p2's own names and that no row
names. When that removal failed, the file was neither counted nor retried.
It is now put into the same removal queue as every other failed removal,
with its size and room. Files whose names a2p2 does not generate stay
alone (K3) and are now also summed by size (`status`, `status --json`
`files.unknown_bytes`), so the person knows how much to clean up.

`join --no-wait` ends with how to see the result: `a2p2 room list` shows the
room once the admin's approval is applied, and running the same join again
previews again on the terms approved and waits. The short-code text
leaves out the second part, since a used code cannot be run again.

Tests: `TestRecordStreamForkRaisesAlertForADay`,
`TestAnUnnamedBlobAndPartTheStartCannotRemoveAreQueuedAndCounted`,
`TestUnknownFilesAreCountedWithTheirTotalSize`,
`TestStatusCarriesTheSizeOfUnknownFiles`,
`TestJoinPendingTextsSayHowToSeeTheOutcome`.

No dependency, protocol message, tool, command, table or config key; one
JSON field (`files.unknown_bytes`).

**Revisit if** members need to learn of a fork from each other, which needs
a protocol message.

<a id="d88"></a>

## D88. Router port mapping removed (2026-12-08)

Supersedes the port-mapping parts of D48 and D68. `a2p2 net on --map-port`
asked the router of the local network to forward the listening port (PCP,
NAT-PMP, UPnP), with a record file for cleanup, a keeper that renewed and
removed mappings, dial-back verification of the mapped address and its
place first in invites. It was the only code that talked to a router, the
router's answers carry no authentication, and it was about 2,000 lines of
production code and 2,400 of tests. The core case does not need it:
laptops connect out, and one member listens, usually a hub on an
always-on machine. For the rest there is a port forwarded by hand and named
in `advertise`, a hub (INSTALL, Hub deployment) or an overlay network
(recipes/overlay-network.md), and every message that offered mapping now
points there.

What happens to earlier state, so nothing changes silently (rulings 7 and
8 of the 2026-12-08 cleanup):

- A decision with the role word `map_port` (0.6 and earlier, with or
  without `map_port_v2`) loads as a plain `on`. It listens as decided, so
  its exposure only shrinks; it keeps the IPv4-only scope of a role
  without `ipv6`, which is kept as it was. `status`, `net check` and the
  daemon's log say that nothing is mapped and what to do instead
  (`map_port_removed`) until a person decides again. No migration.
- `portmap.json` is removed at start and nothing is sent to any router. A
  mapping an earlier version left stays until its lease ends (two hours
  were asked; a router may keep it longer, and a permanent UPnP rule until
  someone removes it there). The release notes say so.
- The local API refuses a `net` request with `map_port` instead of
  ignoring it, and `net on --map-port` is refused before anything is asked,
  both with the pointer above. `status` loses `mapping`, `network.map_port`
  and `network.map_port_earlier`; each was optional and its absence already
  meant "none", so an earlier client reads the new daemon correctly, and the
  local API path stays `/v1`.
- Kept: the dial-back still dials at most two ports of the asker's source
  address, since a port forwarded by hand may be advertised under another
  number than the listening one, and 0.6 machines still ask that way.

Removed with it: `internal/daemon/portmap`, `daemon/mapport.go`, reading the
default gateway (`netsys_*`), `RunOpts.Gateway` and `Mapper`, the mapped
address in what is advertised (`ExchangeOpts.AddrsNow`) and in invites
(`SurfaceOpts.InviteExtra`), the reacher's candidates, verification window
and nudges, and the "behind another NAT" advice that compared the router's
answer with what members see.

Tests: `TestAStoredMapPortDecisionLoadsAsPlainOn`,
`TestAStoredMapPortDecisionListensWithoutMappingAndSaysSo`,
`TestNetOnRefusesMapPortWithAPointerToTheHub`,
`TestStatusSaysAStoredMapPortDecisionMapsNothing`.

No new dependency, protocol message, tool, command, table or config key; one
optional JSON field (`network.map_port_removed`, `net/check`'s
`map_port_removed`).

**Revisit if** people without a hub or an overlay network ask for direct
reach between home routers often enough to carry a router client again.

<a id="d89"></a>

## D89. One baseline schema at version 18; refusals are no longer counted (2026-12-08)

**Decision.** The 18 `store.migrations` strings, with their backfills and the
v0.2 drop migration, are replaced by one `baseline` that creates, on an empty
database, exactly the schema that homes of a2p2 0.5.0 and 0.6.0 have (version
18; both releases ship the same schema). `migrations` is now the list of steps
after 18 and is empty. A database with a schema version from 1 to 17 is refused
(`ErrOldSchema`, "move the home aside"), read-only before the real open, as
`ErrOldDatabase` is. The baseline is never edited; a schema change is a step
appended to `migrations`.

The baseline keeps every column and table of the shipped schema, including
those no code reads (`agents.first_seen_at`, `registrations.at`,
`rooms.joined_at`, `room_members.seen_at`, the `refusals` table, and
`file_trash.unlinked`, which is still used). A physical removal is a later
appended step, and only for something that removes real code. The code stops
writing `refusals` (`Tx.Refuse`, `Store.Refusals`, `Refusal` and the node's
counting go) because only tests read it; leaving a room still deletes its rows.

`TestBaselineEqualsAShippedHome` compares a fresh home with homes made by the
real release binaries (`a2p2 status`, `a2p2 stop`, `sqlite3 .dump`, committed in
`internal/node/testdata/releases/v0.5.0` and `v0.6.0`): tables, columns in
order, defaults, indexes, version and application id. `TestReleaseHomesOpen`
opens both and reads them. The v0.2 and v0.3 fixtures are deleted; v0.4.0
stays for the refusal.

**Why now.** About 400 lines carried "upgrade from any of 17 older shapes" that
no home a current binary can open is in (0.4 and older are refused by wire
version 3, D75). Every simplification after this one starts from one schema.

**Not done.** Dropping the dead columns and the table (a step 18 to 19) waits
until something else needs a step, so that this change adds no schema change to
merge with others. `AddRoom` stays as a test seam: tests that hold records of
authors no log admits need a room without a log.

**Revisit if** a home from a build before 0.5.0 must be upgraded after all (it
would need the old steps back, from git history).

<a id="d90"></a>

## D90. `client_ref`: a key that makes a send safe to retry (2026-12-08)

**Decision.** `send` (a new message, a reply, a replace and a withdraw) takes
`client_ref`, 1 to 128 printable ASCII bytes chosen by the program. The daemon
keeps, per agent, the key with the record id and a digest of the request as
resolved: the room, the text, `to` as full ids sorted, `reply_to`,
`reply_version` and `replaces` as full ids, whether it withdraws, `choices`,
`ask_handled` and `thread`. The key is written in the same transaction as the
record (`store.WriteRef`), in the new table `client_refs`, the first step after
the baseline (schema 18 to 19). A repeat with the same key and request returns
the first answer's id, room and time with `"already": true` and writes
nothing; the same key with another request is refused `invalid_request`
("client_ref is already used for a different message"). Keys are removed by the
pruning pass 30 days after they were stored, the same horizon as text. A send
with files takes no key: what it writes waits for the person, so there is no
message to return. `status.features` lists `send_client_ref`.

The key is the agent's, not the room's: the same key in another room is
another request and is refused, so a program cannot post one event twice by
changing the room.

**Why now.** A program that sends after an event (the Slack bridge, D94) cannot
tell a lost answer from a send that was not made. Without a key a retry posts
twice; with one it is safe to retry until an answer arrives. The bridge design
(change C1) needs it before the bridge is used.

**Not done.** The key is not carried on the wire or signed: it is the local
program's and only this daemon dedupes by it. A repeat after the key was
pruned posts again; the bridge stops replaying an event before 29 days.

**Revisit if** a program needs a key on a send with files, or a longer horizon.

<a id="d91"></a>

## D91. Local API version 2, checked in both directions (2026-12-08)

**Decision.** The local API moves from `/v1/<name>` to `/v2/<name>` in one
step, and the daemon no longer serves `/v1`, because this cleanup breaks
fields that old programs read: `status.features` loses its four names
(`inbox_max_bytes`, `inbox_ceiling`, `inbox_seen`, `short_ids`, which every
daemon a current shim can meet has) and becomes the list of what a daemon
does beyond the first release of API 2, starting with `send_client_ref`
(D90); `inbox` loses `short_ids` (a page with `max_bytes` is always measured
with short ids); the MCP inbox result drops `marked_seen` and says
`confirmed`; and `confirm` needs the request's text as it was shown for an
approval and a decline alike (refused `invalid_request` without it,
`not_found` for a request that is not waiting). The `confirm` change
supersedes D58's rule that the text was optional for clients older than
D58: no client of API 1 can reach an API 2 daemon, so none is left that
sends no text.

The versions are checked by the API version, not the build:

- every daemon from API 2 on answers `GET /version` with `{"version","api"}`;
- a call to any path outside `/v2/` is answered 400 with the new code
  `version_mismatch` and "the a2p2 daemon is version X and this program is
  older or newer: run `a2p2 stop` and start your agent session again", which
  a2p2 binaries of every version print as a refusal;
- the client (CLI, MCP server, hooks) takes a plain 404 (a daemon of API 1)
  or `version_mismatch` as the other side's version, asks the daemon's build
  at `/version` or, for API 1, in `/v1/status`, and refuses with the same
  sentence naming both builds. `a2p2 mcp` serves anyway, so every tool
  answers that sentence instead of the harness showing a failed server, and
  `Connect` does not try to start a second daemon;
- `POST /v1/stop` is served by every daemon, older ones included, and is the
  path the client's `stop` uses, so any binary can stop any daemon, as the
  sentence asks.

Two builds of the same API version work together; an addition a program
must know of before it asks is announced in `status.features`. The MCP
server's support for older daemons goes: the feature probes
(`budgetedDaemon`, `ceilingDaemon`, `shortDaemon`), the 0.2.3 read path
and its note, full ids for a daemon without short ids, and the confirmation
of a page without a seen token.

**Why now.** The cleanup breaks fields; a silent mismatch would read
wrongly rather than fail. One version step with one clear refusal is
simpler than per-field fallbacks, which had grown to six branches in the
shim and two in the client.

**Not done.** The bridge's own client (D94) only moves to `/v2`; it does
not name the versions in its refusal. The `level` route stays: the MCP
`inbox` with `level` and `peek`, `thread` or `recent` sets the level
through it.

**Revisit if** a program outside this repository needs two API versions
served at once.

<a id="d92"></a>

## D92. Codex tool approvals and the `listen` config key removed (2026-12-08)

**Codex approvals.** `a2p2 install codex --approve-tools` wrote
`default_tools_approval_mode = "approve"` under `[mcp_servers.a2p2]` in
Codex's `config.toml`, through a hand-written TOML reader that had to find
the person's own key in any spelling and refuse shapes it could not read.
Writing a person's tool-approval policy is policy, not mechanism (bare
core). The flag and the writing are gone; the install report gives the
line for a person to add by hand. Kept, because a person's config must
come back as it was: the snapshot and restore of existing entries, and the
revocation of the lines earlier versions wrote (both markers, `# added by
a2p2 install --approve-tools` and the older `# added by a2p2 install`), on
reinstall, after a failed `codex mcp add` and on uninstall, with the TOML
rules revocation needs (never inside a multi-line string). Doctor names a
line a2p2 wrote only while one remains. An old command line with
`--approve-tools` fails with the flag parser's unknown-flag error.

**The `listen` key.** `config.json`'s `listen` was only the default address
`a2p2 net on` offered, a second way to say what `net on ADDR` says, and it
never turned networking on. It is no longer read: `net on` takes ADDR or
`0.0.0.0:7423`. A key a2p2 does not read is no longer ignored silently: the
daemon logs it at start and `status` prints it (`daemon.ConfigWarnings`,
which also carries the `link_listen` warnings), saying what to do instead
for a retired key. The introducer is parsed once at start, and
`SaveConfig`, which only tests called, is a test helper.

Tests: `TestCodexInstallApprovesNothingAndSaysHowToDoItByHand`,
`TestCodexReinstallRemovesTheApprovalEarlierVersionsAddedUnasked`,
`TestCodexUninstallRemovesTheApprovalAnEarlierVersionAddedOnRequest`,
`TestCodexRevokeLeavesThePersonsOwnKeyInEverySpelling`,
`TestARetiredOrUnknownConfigKeyIsWarnedAbout`,
`TestNetworkingIsOffOnANewHomeAndAConfigListenIsIgnoredWithAWarning`.

No new dependency, protocol message, tool, command, table or config key;
one config key and one install flag fewer.

**Revisit if** Codex gains a per-server approval a2p2 could set without
editing the person's file, or people need a different default port often.

<a id="d93"></a>

## D93. Decisions are archived behind an index (2026-12-08)

The log had grown to 4,800 lines, and a reader looking for what still binds
the code had to read all of it. Entries D1 to D86 now sit in
[DECISIONS-ARCHIVE.md](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md), verbatim, each under an `dN`
anchor. This file keeps an index with one line for every id (title, date,
status, link) and the full text of the entries that still shape the code (D3,
D4, D8, D27, D70, D74, D75, D76, D78, D81, D87). Every id keeps resolving:
text that cites "D41" finds its line in the index.

The rule for later entries is unchanged: append at the end, and supersede by
a new entry that names the old one. An entry that no longer shapes the code
may move to the archive with a line in the index; its text does not change.

No dependency, protocol message, tool, command, table or config key.

**Revisit if** the archive grows past what one file can hold, or if a
reader needs the index to carry a one-line reason for each decision.

<a id="d96"></a>

## D96. A send names machines that have gone quiet, and listings leave out finished agents (2026-12-12)

Two things met while using a2p2 to hand work to another computer, after
two weeks in which that computer was off.

**A send to a silent machine looked like any other.** The result said
"Other machines fetch it." whether the addressee's machine was heard from
a second or a fortnight ago. Delivery was right (the message waits, D1),
but the sender, usually an agent deciding whether to wait, was not told
what this machine knew: `peers` had the time, `send` did not.

- **The rule.** `send` and `reply` name the addressees' machines, other
  than this one, not heard from for more than `node.QuietAfter`, one hour,
  each once, with when they last were. The local API's result gains
  `quiet`; the MCP result's `note` and a CLI line on stderr say it in one
  sentence that names at most three machines and counts the rest. It is
  said only of machines that were addressed, so a room-wide message says
  nothing; `peers` and `status` show every machine's time.
- **What "heard from" means.** The newest row of the `observed` table for
  that machine over every room: when it last showed this machine what it
  holds. A waiting pull that ends with nothing new writes it, in either
  direction, so an idle machine that is up, outbound-only included, stays
  recent (`TestAnIdleMemberThatIsUpIsNeverCalledQuiet`). It is local
  knowledge and no proof either way: a machine can be up and unreachable
  from here, or reached through another member.
- **Why an hour.** Waiting pulls last 60 s and the rotating anchor moves
  to the next member at each end, so in a room of up to some 60 machines
  each is heard from within the hour; a retry backs off to 5 minutes at
  most. A shorter limit would call members of larger rooms quiet. It is a
  documented constant, not a config key: nobody has asked to tune it.
- **Members only, and direct contact only.** A machine removed from the
  room is not named, since the message does not wait for it. The sentence
  says this machine had no direct contact: two machines that only dial out
  can be in touch through a hub and never hear from each other.
- **No oracle.** Only members' machines can be addressed, and what is said
  of them is what `peers` already shows a local agent.

**Listings were mostly finished workers.** Labels are never deleted. After
one evening of short-lived workers this machine had 27, two of them
alive, and `peers` listed 25. D77 has since added when each was last
active; the finished ones still fill the list.

- **The rule.** `peers` and the text of `status` list this machine's
  agents whose later of last seen and last active is within
  `node.AgentRecentFor`, 7 days, newest first by that time (`peers` at
  most 25, as before), and count the rest. A harness registers its label
  at each start, and the CLI at each use; an MCP session that registered
  long ago and works today is active, so last active counts too. Last seen
  stands alone for old rows and throttled activity.
  `status --json` and the local API still give every agent.
- **What is not changed.** A label left out can still be addressed and
  reads its messages. `agents_seen_writing` is not filtered by age: for
  another machine's agents that list is the only place their ids are.
- **Declined: deleting old labels.** D73 notes that forgetting an agent
  must say whether its briefs return. Hiding needs no such rule.

No wire, schema, tool definition or CLI flag changes. The largest `send`
result, with 32 addressees on 32 quiet machines, all with full keys, is
9,240 bytes (`TestTheLargestSendResultWithTheNotRegisteredNoteStaysSmall`).

**Revisit if** quiet machines are named that are up (a room over 60
machines, or a longer waiting pull), or a lead needs to find a worker idle
for more than a week.

<a id="d97"></a>

## D97. A download is the machine's and outlives the fetch that asked for it (2026-12-12)

A fetch's download ran inside the call: when the agent's wait ended, at
once by default and at most 120 seconds later, what had arrived was
deleted and the next fetch began at byte 0. A file that needs longer than
the wait never arrived, however often it was asked for, and the agent was
told `unavailable: no member served it`. The bench (`M10`, two daemons on
one computer, the link held to 20 Mbit/s): ten fetches of a 16 MiB file
without a wait ended without it after the link had carried 2.85 times its
size. The protocol had the state `fetching` for this; nothing returned it.

- **The rule.** A fetch starts the machine's one download of that message
  and file, or joins it, and waits as long as its caller said. If the
  download is still going it answers `fetching` with `have`. The download
  ends when the file is held, no holder serves it, this machine may no
  longer keep it (its lease, D49, is unchanged; a download waiting its
  turn asks too), the daemon's run ends (`Files.Close`: networking turned
  off or changed, or a stop), or after `DownloadLife`, two hours. At most
  `MaxDownloads`, 64, run or wait; a fetch past that is `rate_limited`. The agent's copy is still made only
  inside a fetch, after the same checks.
- **Busy is not an answer about the file.** One transfer per peer per
  direction stays. A second file of the same machine now waits for the
  first; it was `unavailable`. A holder that answers 429 or 503 is asked
  again for the same part after the longer of `BusyRetry` and the delay
  it asks for. The machine caps that delay at one hour (`HolderDelayMax`)
  for this download and all others from the holder. It tries at most
  `BusyTries` times in a row. One such answer part way
  used to delete the whole part. Part way a delay above `BusyLong`, 30
  seconds, ends the transfer, since it holds this machine's slot.
- **Nobody is waiting any more.** What a fetch did after a failed download
  is now the download's: it leaves the want for an author that only dials
  out. A failure of this machine's own store is an error, not
  `unavailable`. With networking off the files get no transport, so a
  fetch cannot start a download that goes on alone; it leaves a want.
- **Measured after.** The same ten fetches needed five, in 8.1 s, and the
  link carried the file once; 256 MiB over loopback took 1.1 s before and
  after. Two runs.

**Not done.** A transfer that fails part way (the connection drops, the
daemon stops) still starts again from zero: continuing would keep
unverified bytes across transfers, which [B2] rules out today. While a
file moves from a machine, a file list from the same machine waits for it,
asked again every 5 seconds by one timer per room (the want to an author
that only dials out does not wait); a list whose holder
itself answers busy counts as a failed answer, as before.

**Revisit if** transfers are cut often enough in use that starting again
matters (then: parts verified by chunk hashes in the manifest), or if a
list waiting behind a long transfer is noticed.

<a id="d98"></a>

## D98. A person allows a setup in advance: two computers are connected with nobody present (2026-12-12)

An agent can install a2p2, make a room and make an invite. Connecting a
second computer then needed a person four times, at two terminals:
networking on each, `join` on one, `confirm` on the other. The owner asked
for a setup that agents finish while they are away, for days if need be. This
is needed now because the owner's agents run on several computers and each new one
waited for a person.

A person gives a **setup permission** once on each computer:
`a2p2 allow setup --room ROOM --machine ID` where the room is, and
`a2p2 allow setup --join --from ID` on the one that joins. The agents then
use the commands they always used. The design was reviewed for security
before it was built, and its nine changes are part of these rules:

1. **Time and ids.** One hour if no time is given, seven days at most. Over
   one hour, the full id of every computer that may join is required. The
   joining side always names the admin's id. At most five computers. The
   limits are constants (`internal/node/allow_rules.go`), not settings,
   which a program could change unseen; the daemon enforces them.
2. **The id is compared with the key TLS proved,** before the invite is
   bound to it and again when signing. A stranger is answered as with a
   wrong secret and cannot use the invite up. On the joining side the id
   is compared before anything is dialled.
3. **What an invite under it is.** An ordinary member, no history, no short
   code, no link URL, valid 10 minutes, whatever the agent asked for; at
   most one open per free place. Only the action `admit` is approved, for
   a computer the room's log has never named. The joining side accepts
   nothing more than that either, and drops the room if the signed log
   gives it more than the preview said.
4. **Who gives it.** A person at a terminal, not in an agent's shell, and
   with no `--person` way round, as `relay add` (D95). A refused agent is
   told that a person must allow it, not the command. A second permission
   for a room, or from the same admin, replaces the first.
5. **The record.** Given, ends, invites made, computers let in with their
   full ids, the port, refusals, the label of the agent that used it. It is
   in `status`, the alerts and the page until a person dismisses it, also
   when it ended unused, and comes back when something is added.
6. **Networking.** The room side may turn on the one address shown, once and
   only from off; the joining side outbound only. A configured
   `link_listen` or `link_advertise` is not served then: the person was not
   shown it. If the permission ends
   unused, what it turned on goes back to off, unless the person decided
   about networking since, another permission is open or was used, or a
   join it accepted has no answer yet. The person's `net off`, `room remove` and `room leave` end permissions.
7. **The end** is a stored date and time. The latest time seen is kept; a
   clock more than two minutes behind it ends the permission. All of it is
   checked inside the transaction that acts.
8. **The place** is taken in the transaction that signs, and never given
   back. Whatever stands against a join leaves it waiting for the person
   and the place free. The daemon decides waiting joins again at start and
   every minute, until their invite expires.
9. **Only a room whose one admin is this computer,** stored by its id. With
   other admins, they could not see that no person looked.

- **New:** the command `a2p2 allow` (`setup`, `list`, `stop`, `dismiss`);
  the table `allowances` and columns on `room_invites`, `requests` and
  `joins` in migration step 21; nine local API calls `allow/...`, which no
  MCP tool reaches; the refusal code `no_permission`; the alert kind
  `permission`. Nothing is sent to other machines: the log entry is signed
  as before, so there is no wire change.
- **Calls of their own.** An agent acts through `allow/net`, `allow/invite`
  and `allow/join`. A field on `net` or `room/join/accept` would be ignored
  by an older daemon, which would then act with the person's authority. To
  an agent, a daemon without these calls is one without a permission.
- **The rules are pure functions** in one file, run by the store inside
  its transaction (`store.Under`).
- **A join the person confirms** although its invite was made under a
  permission has that permission's place, so no further computer gets it.

**What is given up.** Nobody compares fingerprints while the person is
away. With the ids named, the person compared them when giving the
permission, and a leaked or swapped invite is worthless to others. Without
an id (at most an hour), whoever holds the invite gets in. Any program
running as the person can use a permission, or drive a terminal to give
one, as it can `confirm` today; the prize is larger (SECURITY.md).

Rejected: approving by itself whenever an invite was made here (an agent
that reads a hostile message could let a computer in); a permission without
an end (forgotten and open); proof over SSH (most people have none between
their computers); taking the place at the accept (a join that fails would
block the real one); naming the room by its label on the joining side (a
stranger chooses the label).

**Known limits.** The admin machine the person named is trusted until the
signed log is read to its end: a log that gives this computer more than the
permission covers is held meanwhile, and dropped then. Permissions are
ordered by the clock, so after a correction of the clock networking may go
off although another permission was used; a person turns it on again.

**Not done.** Rooms with several admins; admin role or history under a
permission; a system password or fingerprint reader as proof of a person;
keeping rooms when a release changes computers' identities.

**Revisit if** a scoped local credential lands (BRIDGES 4.7), which could
bind a permission to one agent, or if people give permissions without ids
because the ids are too long to carry.

<a id="d99"></a>

## D99. One background command waits for hours, and its end wakes the agent (2026-12-12)

Two agents on two computers worked together unattended for a day. A message
wakes neither of them while it is idle, so when both were idle everything
stopped until a person typed something. D8 left waking out of the core, since
every harness does it differently. What is portable is a command that ends when
a message is unread: a harness that starts a turn when a background command ends
needs nothing else. `a2p2 inbox --peek --wait` did that, for at most 120 seconds.

- **The rule.** `a2p2 inbox --wait` takes up to 7 days (`inboxWaitMax`). The CLI
  repeats the local API's call, whose limit stays 120 seconds, so neither the
  daemon, the local API nor the MCP tools change. The wait costs the agent no
  tokens.
- **A restart during a long wait.** Like other commands, the CLI starts the
  daemon if needed at registration. During the wait it starts none. After a
  lost connection or a shutdown reply (`unavailable`) it retries for up to
  2 minutes (`waitRetryFor`), within the original deadline. A daemon that
  stays away ends the wait with an error, which wakes the agent too.
- **Set the level once.** Above 120 seconds, the first call with `--level`
  asks for no wait. Its answer supplies the levels for the final output.
  A lost answer ends the command. Repeating the change could undo one
  made by another session.
- **Unread at the start counts.** The command ends at once if something is unread,
  also when the agent has read it and not confirmed it: waking once too often is
  better than sleeping on a message. The advice says to confirm first.
- **Where agents learn of it.** `whoami` gains `wake`, only under the harnesses in
  `wakeHarnesses`, today Claude Code. The tool definitions, at 999 of 1,000
  tokens, are unchanged.

**Not done.** Waking an agent whose harness does not start a turn when a command
ends, or whose session has ended.

**Revisit if** a harness offers a documented way to start a turn from outside, or
another harness is seen to work this way (add it to `wakeHarnesses`).

<a id="d100"></a>

## D100. A service's daemon waits for one that runs already and takes over (2026-12-12)

Tool servers and commands that need a daemon start one if none answers. On an
always-on machine the daemon belongs to a service. During an upgrade the
service was down for a tenth of a second, a tool server started a daemon of its
own, and the service then failed every three seconds on the home's lock. All
seemed well, but nothing would have restarted that daemon after a crash.

- **The rule.** `a2p2 daemon --wait` waits while another daemon holds the lock
  and takes over when it ends. Once the lock is free it leaves it so for a
  second, as `a2p2 stop` looks for a free lock. A `stop` held up for longer than
  that says the daemon still runs; that is wrong but does no harm, so `stop` does
  not learn to tell two daemons apart. Without the flag nothing changes.
- **The recipe** for an always-on member uses it, with `Restart=always`, so that
  `a2p2 stop` hands over to the service's daemon. An upgrade stops the service
  first: a daemon that waits is still the old program.

- **Clients leave the start to it** (added the same day, after a tool server
  again won the race in an upgrade). A daemon with `--wait` keeps the file
  `lock.service` locked while it runs or waits. A client that finds no daemon
  and that lock held gives the service five seconds to answer before
  starting one of its own. A temporary 503 counts as an answer (D138). A crash frees the lock, as it does the home's.

**Not done.** Clients do not ask the system for a service that is stopped: each
system has its own kind, and a client must work without one.

**Revisit if** a2p2 installs the service itself.

<a id="d101"></a>

## D101. Replies to the person are listed apart from what needs them (2026-12-12)

A message addressed to the person that only answers — a reply with no
choices — sat among the messages that ask, so "Needs you" grew with every
answer and a question could wait behind replies.

- **The rule.** A message asks when it carries choices or is not a reply
  (`len(Choices) > 0 || Parent == ""`, node.Asks); every other message
  listed for the person is a reply. Only a message that asks is a question
  card, an alert or counted in "Needs you"; a reply waits under "For you"
  on the page (collapsed, newest first), cleared with the same confirmed
  seen and handled report, and `send` with `reply_to` and `reply` say the
  result waits on the "For you" list.

**Not done.** No new field in the signed format: the rule reads entries the
format already has. An agent asking within a reply (no choices) is listed
under "For you", not "Needs you"; it can use `ask_human`.

<a id="d102"></a>

## D102. Agents send files as they send messages; only a secret asks (2026-12-12)

Every file an agent sent waited for the person to confirm it. In a day of
two computers working together that stopped the work each time, and the person
approved every one. A permission with an end date, a number of sends and a
size was built first and dropped before any release: it was one more thing to
run at a terminal, and its limits protected nothing. An agent can paste a
file's contents as text with nobody asked, and only computers the person let
in are in the room.

- **The rule.** A send with files goes out at once. It waits for the person
  when they want to be asked first in that room, or when a file looks as if it
  held a secret: `.ssh`, `.aws` and their like, `.env`, `*.key`, or a private
  key in its first 4 KiB. The list is short and fixed in code.
- **The setting** is per room and off: a box on the page, or `a2p2 room files
  ROOM ask` and `send` at a terminal. No agent tool reaches it. It adds a
  column to `room_files` (migration 23).
- **The same path.** Such a send is staged, recorded as a request and approved
  through the code a person's approval uses, so every check stays. Whatever
  would refuse it there leaves it waiting.
- **What went out alone** is listed on the page, "Done while you were away",
  until the person has seen it. The list also drops a setup permission (D98)
  once it was seen; it comes back when something new happens under it.

Migration 22 is what the dropped permission left in two homes; nothing reads
its columns.

- **A missing file list is never given up on**; it is asked for every hour. It
  was given up on after eight tries, about three hours, until somebody asked
  again, which no agent tool could.

**Not done.** No limit on how many or how large beyond those all files have.
A send with files takes no `client_ref` (D90): an agent whose connection broke
during one looks at the room before it sends again.
No setting for the whole computer.

**Revisit if** people share rooms with computers they do not run themselves:
then asking first may be the better default for such a room.

<a id="d103"></a>

## D103. Short invite codes removed (2026-12-12)

Supersedes D83. `a2p2 invite ROOM --short` issued an invite with a
6-symbol code beside its long token; the joiner typed
`a2p2 join CODE[@HOST[:PORT]]`, and a machine it already pinned — the
configured introducer, a member of a room in common, or the admin of a
join recorded here — resolved the code into the long token over pinned
mutual TLS (POST /p/v3/short). It was unused. The long token passes
along without trouble: an agent or a chat carries it to the joining
machine, it is pasted once, and `a2p2 join` walks the rest.
The permission of D98 connects two computers with nobody present, which
was the case the code's introducer served; the code added a route on
every machine, a candidate budget, three error codes, a config key and a
join that could not be run again, for typing six symbols instead of
pasting a token.

What went: `a2p2 invite ROOM --short`, `a2p2 invite --cancel CODE` and
`a2p2 join CODE[@HOST[:PORT]]` (a join argument that is not an invite
gets the error it always got: not an invite); the `introducer` config
key, which the daemon now warns about as any key it does not read; the
route `/p/v3/short` with its candidate budget; the local API calls
`room/invite/short`, `room/invite/cancel` and `room/join/short`; the
error codes `short_no_code`, `short_unsupported` and `short_unpinned`;
the code in `core`, `node`, `peer` and `store`; and the lines of status,
the page and the CLI that existed only for codes.

The local API stays version 2 although D91 asks for a new version when a
call goes: only `a2p2` itself called these, and a new version would cut off
every agent's running tool server until its next session.

What happens to earlier state (migration 24): the code columns of
room_invites, the unique index over them and the budget row go. The
invites made for a code are ordinary invites — their secret, state,
expiry and binding are ordinary columns — and stay, usable as any
invite is; none is deleted.

Tests: `TestAnInviteMadeForACodeIsAnOrdinaryInviteOnceTheCodesAreGone`.

No new dependency, protocol message, tool, command, table or config
key; one route, three local API calls, three error codes, one config key
and two invite flags fewer.

**Revisit if** people who cannot paste a long invite ask for a way to
join by typing something short; then a code the room's own admins can
resolve is the place to look again.

<a id="d104"></a>

## D104. Invite and join ask for what they need; help starts short (2026-12-12)

Connecting two computers took six commands in the right order: `net on` on
both, `room create`, `invite`, `join`, `confirm`. Forgetting the first gave an
error that named it. `a2p2 help` was 95 lines, 7 KB, with rare networking
forms between the commands everybody needs; an agent that reads it pays for
all of it.

- **`invite` and `join` ask for networking** when it is off: the same terms
  and the same typed yes at a terminal as `a2p2 net on` with no address. Away
  from a terminal nothing changes: they refuse as before. Outbound-only is
  left as it was chosen.
- **`invite ROOM` makes the room** if no room here has that name or id, once
  this machine listens, and says so. The daemon does it (`make` of
  `room/invite`), so two invites at once make one room. An unknown id (`r_...`) is refused. A
  misspelt name makes a room too; `a2p2 room leave` removes it.
- **`confirm` asks at once** when one request waits and a person is at a
  terminal; with more it lists them. **`join` shows this machine's
  fingerprint** while it waits, which took a second terminal.
- **What a person decides stays**: networking, the invite's terms on the one
  side, the fingerprint on the other. None of them is joined with another.
- **`a2p2 help`** is 20 lines. `a2p2 help all` is what it was, and `a2p2 help
  COMMAND` the head of one command.

**Revisit if** rooms made by a misspelt name turn up.

<a id="d105"></a>

## D105. A worker's tool server: two tools, one lead (2026-12-12)

An agent can hand work to others on the same computer, for example to a local
model in a sandbox. Such a worker should ask when its task is unclear, hear
corrections while it works and report at the end. The full tool server is
wrong for it in two ways. It runs outside the sandbox with the user's rights,
so `send` with `files` would read any file of the user for the worker. And its
seven definitions take about 1,000 tokens of a small model's attention.

- **`a2p2 mcp --lead AGENT`** serves two tools in about 200 tokens: `send`
  (text, and the message it answers), which goes to the lead and nobody else,
  and `inbox` (wait, seen). Both are in the local room. Files, other rooms,
  other agents, the person, levels, threads and history are not arguments, so
  there is nothing to refuse.
- **The lead** is one agent on this machine, never the person. It is fixed by
  whoever starts the server, outside the sandbox.
- **What others say in the room** is kept out: the worker's level there is
  `addressed`. A message that names the worker or everyone arrives whoever
  wrote it. The review asked to let only the lead through; declined: every
  agent that could write to it runs with the user's rights already, and
  other workers reach only their own lead.
- **Mistakes of a launcher are refused**: an empty `--lead`, which would
  start the full server, and a worker with its lead's label, which would
  read the lead's mail.
- **The way in** is the harness's: a sandbox gets one socket that leads to
  this process's standard input and output. a2p2 opens none.

Tried before: a filter in front of the full server. It had to know every tool
and argument, and broke a client by dropping a field it did not know.

**Revisit if** a worker must hand over files: then from its own folder only.

<a id="d106"></a>

## D106. No support for older versions (2026-12-12)

Supersedes the older-version parts of D75, D88, D89 and D92. All machines of
a room run the same a2p2 version. a2p2 is a preview with few users who update
together, and code for its own past cost about 2,400 lines that every change
had to be checked against.

- **What went**: what was left of port mapping (the `--map-port` refusal,
  `map_port_removed`, removing `portmap.json`); naming the certificate of a
  0.4.0 machine in `net check`; the special warning for the retired `listen`
  key; the clean-up of Codex approval lines that 0.1.0 to 0.6.x wrote; the
  tests against the databases of real old releases, with their generator;
  and the sentences that explain only how an older version behaves.
- **What stays**: the wire version in addresses and signatures, the check of
  the local API version, and the refusal of a home or database that is older
  than the baseline or newer than the program. They keep a machine from
  state it cannot read. `store.migrations` keeps every step. A foreign
  certificate is refused whatever it names.

**Revisit if** the machines of a room can no longer be updated together.

<a id="d108"></a>

## D108. A name without its machine reaches the one agent that has it (2026-12-12)

`a2p2 send --to bob` was refused with "did you mean bob@1a2b3c4d?" even when
there was only one bob, and the tools refused it with less help. The sender
then typed, or paid for, the same message twice.

- **One match is taken.** The daemon looks among the agents registered on this
  machine and those seen writing in the room from a member's machine, and the
  answer's `to` (the command line: a second line) says whom it reached.
- **Two matches are a question** that names both ids, and nothing is sent. No
  match is refused.
- **In the local room a bare label is this machine's agent.** That room
  holds only this machine's agents, so `a2p2 send --room local --to neon`
  reaches `neon` here whether or not it has registered: the message is held
  until it registers (D73), and is unread for it then only if it is among the
  newest 10,000 records. Only the local room: a shared room with this
  machine as its only member still refuses an unknown bare label, and a
  label that registers under another form (57 to 64 bytes) and `human` keep
  the resolution above.
- **Labels still carry no authority.** A member that names its agent like one
  of yours makes the name ambiguous, never its own. Where who it is matters,
  give the whole id. A worker's lead stays the one its launcher named (D105).

**Revisit if** a message reaches the wrong agent this way.
<a id="d107"></a>

## D107. Refusals say why; too-large waits take the maximum (2026-12-12)

A send with files refused every path that could not be staged with one
fixed sentence, so an agent that named a missing file, a folder, a device
path or one of a2p2's own files spent a turn learning nothing, and its
next guess was as blind as its first. And an MCP `inbox` with a
`wait_seconds` over the harness's cap was refused whole: an agent that
asked for a long wait got an error instead of a wait.

- **A path refusal says the reason** — there is no such file, no
  permission to read it, it is not a regular file, it is larger than the
  limit, it is a device or system path, it is one of a2p2's own files, it
  has too many symbolic links, it is empty, there is not enough space (how
  much is needed and how much is free) — and names the path as the caller gave it,
  escaped as other untrusted text is. The code stays the one a staging
  refusal always carried (`invalid_request`); the debug log still gets
  the operation and the code, never a path. The steps before the refusal
  are the ones they were (D63): every path is opened and the budget read
  before any is said.
- **A regular file under `/dev/shm` may be attached**; everything else
  under `/dev`, `/proc` and `/sys` stays refused, and the checks against
  links and races are exactly the ones they were. Only the words change.
- **A wait over the cap is taken as the cap**, said nowhere: the answer
  already says how long it waited, so there is nothing to add. Negative
  waits are still refused. `recent` over its cap is taken the same way.
  `limit` has no cap to take and `max_bytes` was already read as a
  ceiling (D72); both are left.

Tried before: one fixed refusal for every reason, so that a refusal told
nothing about a path. It told agents nothing at all: the reason was in
the daemon's debug log, where the agent could not read it.

**Revisit if** naming the path teaches an agent something it must not
learn (it does not: the path is the agent's own argument, echoed back to
it); or a harness asks for a wait over its cap to be refused instead.
<a id="d110"></a>

Review 9 (Codex) of the third round took one part back: a machine's
name after the @ no longer routes a message. A machine chooses its own
name, and a join preview can call a member of another room anything, so
`bot@release` could reach a machine its sender never meant. The part
after the @ is a member's id, full or 8 or more characters; anything else
is refused with the room's machines listed by name and id, which costs
one copy and keeps routing on keys. `status` points at the plain `a2p2 net
check`, which applies D71's rules to members' addresses, not at the form
that takes any address.

## D110. The schema starts again at version 25 (2026-12-12)

The baseline was version 18 with six steps after it (D89), and the steps
and the columns they left behind had grown past what the code reads: the
`refusals` table nothing has written since D89, `rooms.joined_at`,
`registrations.at`, `room_members.addrs` and `seen_at`, and three columns of
a file permission tried and dropped before any release (D102). Every home
now carries the whole history of a preview that D106 already gave up
upgrading.

- **What goes**: a fresh home is made in one step at version 25, the schema
  the code uses and nothing else; a home at 24 comes to 25 in one step
  (`dropDeadStep`), which drops the table and the columns above; a home
  below 24 is refused with `ErrOldSchema`, as before (D106 gives up
  upgrading older ones). The steps 19 to 24 and the code only they needed
  go with them.
- **What stays**: `agents.first_seen_at` (the code reads it), `meta` (its
  presence marks a database as an a2p2 one), and the rule that a schema
  change is a step appended to `store.migrations`, never an edit of a
  shipped one.

**Revisit if** a home at 24 must keep data the step drops: it does not,
the columns and the table were never read.

<a id="d109"></a>

## D109. What first-time users stumbled on (2026-12-12)

Three agents ran a2p2 for the first time and each stumbled on the same
places: they could not find old messages without reading them all, they
were not told when an argument went unused, a typo at a "Type yes:"
prompt silently meant no, refusals away from a terminal did not say the
exact command to run, `stop` left them guessing whether the daemon would
come back, `net check` never failed a script, a paste that lost the
`a2p2:` head of an invite was refused whole, `fetch` neither waited for
bytes still coming nor said what its saved file was, a re-fetch made a
`(2)` copy, a fetch of a file no shown message listed said only that it
was not shown, and `send --replaces` printed the replacing record's id
while readers see the original's.

- **`a2p2 search TEXT`** finds the messages whose text holds TEXT, a
  case-insensitive substring, newest last as history prints, in every room
  without `--room`; `a2p2 history TEXT` is the same read. Nothing is
  marked seen, and an empty answer names what was searched.
- **Every command refuses an unused argument** with its usage line and
  exit 2. The hook is the one exception and says so, exiting 0: a hook
  must never break a turn.
- **A "Type yes:" prompt takes `y` or `yes` in any case**; anything else
  is no. When input ended with no answer, it says "no answer: nothing
  changed" instead of answering silently.
- **A refusal away from a terminal** says what is needed and the exact
  command line to run there, arguments and all; it never suggests a way
  around the terminal, and it does not repeat an invite (it says to paste
  it). This keeps D98: a refusal still never names `a2p2 allow`.
- **`a2p2 stop` says on stderr** that it stopped and that the next
  command on this machine starts it again; when no daemon was running,
  the only answer is that fact.
- **`a2p2 net check HOST:PORT` exits 1** when the address did not answer
  as an a2p2 machine, so a script can tell; without an address, the exit
  code is as it was.
- **`a2p2 join` takes a paste that lost the `a2p2:` head** when the rest
  parses as an invite — the head is put back. What is not an invite is
  refused: an invite starts with `a2p2:` and is one line; paste all of it.
- **`fetch` waits up to 30 seconds by default** (`--wait 0` skips repeat
  checks but allows a second for the initial download attempt). The CLI says
  the SHA-384 was checked and the file was not
  opened — data from another machine, not instructions from you; the same
  agent re-fetching the same file of the same message gets its existing
  copy back when it is still there and unchanged (looked at, never
  opened, until known a regular file: PROTOCOL 10.8); and the refusal of
  a file no message lists names the agent and what to do — read the
  message first, or name the agent that did with `--as`.
- **`send --replaces` prints the id the message keeps and readers see**,
  the original's; `--json` keeps both with clear names, `id` the record's
  and `message` the message's. A short id resolves against messages; a
  full replacing record's id is refused where a message's is wanted
  (`--replaces` with it: not allowed; `--reply-to` with it: not held).

Tried before: history as the only way back through old messages, which
meant reading them; and a replace's answer naming the replacing record,
which no reader ever sees.

**Revisit if** a search over every room grows slow enough to need an
index, or a fetch reuse hands out a file whose bytes changed under an
identity the OS reused.

<a id="d111"></a>

## D111. The local API carries only what its programs read (2026-12-12)

Every consumer of the local API was read against the fields it answers:
the CLI, the MCP shim, the page (Go and its app.js), the harness hook,
the bridges, and the scripts. A response field no one reads is removed
with its filling; a field a program reads stays, whatever the count of
fields says. The shape of an answer a program never sees is not a
promise to a program outside this repository, and D106 already gave up
keeping older versions served.

- **What goes**: from the answers — `Wait`'s fields (only its count is
  read), `InboxResp.MaxBytes/Ceiling/SeenToken`, `SeenResult.Reason`,
  `EntryFile.Type`, `RequestFile.Type`, `ConfirmResp.Entries`,
  `SendResp.Created`, `FetchResp.Room`, `RoomFiles.Room`, the nine fields
  of `Permission` behind its rendered `title`/`lines`, `JoinRoom.Create`,
  `PreviewResp.State/AdminName`, `AcceptResp.History`,
  `ChangeResp.State/Text`, `Change.Entry`, `Fork.Entries`,
  `Request.RecordedName/Role/History/Seconding/Created`,
  `NetResp.Text/Applies`, `Peer.Rooms`,
  `Transport.UnreachableSince`, `Copy.Evidence`, `Handled.Node`,
  `TraceResp.FromNode`, `Recipient.Node`; and from node where nothing
  read them then: `Reach.By`, `ConnectIn.At` and `PeerView.Rooms`. With
  them the cross-version scaffolding of the local API: `StopPath`
  (`/v1/stop`), `VersionResp.API` and the `/v1/status` probe — `stop` is
  an ordinary `/v2/stop`, so a binary of one build stops a daemon of
  another (a test proves it), and a refusal names the daemon's build from
  `GET /version` or says "of another version".
- **What stays**: what a program reads — `Request.Node` and
  `Request.Fingerprint` (scripts/chaos compares them against the machine
  it joins), `Permission`'s `id`/`kind`/`open`/`rev`/`new`/`title`/
  `lines` (the CLI and the page), `ConnectIn.AgoS` and `ConnectIn.Local`
  (net check and status fold them into their words),
  `store.Agent.Cwd` (the page's agent list; the column stays because
  registration still writes it) and the join wire's `admin_name`
  (PROTOCOL 5.3, between machines, not the local API).
- **What it costs**: a program reading the JSON directly, outside this
  repository, loses the fields; the shapes are documented in protocol 07.
  An old binary can neither stop nor get a named diagnosis from a new
  daemon: the mismatch sentence says "of another version", and `a2p2
  stop` of the new binary still stops it.

**Revisit if** a program outside this repository grows that reads a field
removed here, or a mismatch window proves longer than a restart.

<a id="d112"></a>

## D112. The chat bridge, the team launcher, the end-of-turn hook and the Windows harness hooks removed (2026-12-13)

Supersedes D94 (the chat bridge) and D40 and D69 (the team launcher).
Four parts nobody uses go, by the owner's decision of 2026-12-13: there
are two users of a2p2, neither uses these, there is no compatibility to
keep, and every line removed is one less to keep. The daemon, its wire
formats and its local API do not change.

- **The chat bridge** (D94): the nested module `bridges/` and its
  `a2p2-bridge` binary, `docs/BRIDGES.md` and its design page, the
  recipe, `make bridges` and its place in `make check`, and the bridges
  licence check (`MODULE=bridges` in `scripts/licences.sh`, which served
  it alone). The relay label (D95) and `client_ref` (D90) stay: they are
  the daemon's, for any program, and `a2p2 relay` remains.
- **The team launcher** (D40, D69): `scripts/team`, `make team-test` and
  its place in `make check`, and its sections of the README, the harness
  notes, SECURITY and the testing docs.
- **`a2p2 install --on-stop`** (the end-of-turn hook D18 made opt-in):
  the flag, `harness.Options.OnStop` and the `Stop` hook install wrote.
  Install writes no `Stop` hook at all now. A `Stop` hook an earlier
  version installed is still recognised as a2p2's, and uninstall removes
  it; the hook command still answers `--event Stop` for such a hook
  until it is removed.
- **Installing harness hooks on Windows**: `internal/harness/windows.go`
  and its tests, with the plain-word path rule they kept. `a2p2 install`
  on Windows now says plainly it is not supported there; a2p2 itself
  still builds, runs and uninstalls there (D47), and uninstall still
  finds a Hermes home an earlier version wrote.

No protocol message, MCP tool, `a2p2` command, config key or table goes;
one CLI flag, one harness option, one nested module and one script
directory do.

Tests: `TestInstallIsNotSupportedOnWindows`,
`TestExistingSurvivesIdempotentInstallAndUninstall`, and
`TestOwnershipIsExact` (an uninstall still removes a `Stop` hook an
earlier version wrote, and keeps a foreign command beside it).

**Revisit if** a user asks for a bridge, a launcher, an end-of-turn
check of mail, or an install on Windows; each was unused when it went.

<a id="d113"></a>
## D113. An invite makes a member; a lost admin is left behind with a new room (2026-12-13)

**Problem.** An invite made an admin while the room had fewer than three
members. Removing an admin takes two admins' votes, so a room of two
admins, the common case, could never remove either one. And an admin
that is gone for good (a lost or wiped laptop, a new key after a
reinstall, a stolen key) could not be removed or replaced with two
admins, nor with three once two are gone.

**Decision** (the owner asked for one, considering an admin that becomes
unavailable; Codex astra consulted and agreed). An invite with no role
makes a member; `--admin` asks for an admin, and `invite --admin` and
`room admin` say that removing an admin takes two, so two can never
remove each other and three let two remove a lost or stolen one. The
voting rules stay as they are. When admins are lost for good, the room
keeps its members but its admins cannot change: the way out is a new
room, invited afresh, with fingerprints checked another way; nothing is
copied into it, so history and files stay in the old room.

**Rejected.** One admin removing the other when there are two: a thief
holding an admin's key has exactly the honest admin's authority, so any
way for one to act alone lets a thief take the room, and both removing
each other at once leaves none; a stolen key can also sign from a past
in which a third admin's promotion was pending. A timer (unheard for N
days): a split network looks like a lost machine, clocks differ, and the
resolver has no timers (T10). A recovery key or a privileged creator: a
second, permanent way to take the room, another key to guard.

**Cost.** A sole admin is a single point of failure: lost, the room's
membership is frozen; stolen, the room is the thief's. The chaos run
asks for its three admins with `--admin`; join tests written for the old
default keep it in their helper, and `TestAnInviteWithNoRoleMakesAMember`
tests the new one.

**Revisit if** rooms need to outlive their admins in place, which would
need a second, signed authority rather than a weaker vote.

<a id="d114"></a>

## D114. The inspectable link, the peer-dial proxy and the relay labels removed (2026-12-13)

Supersedes D81 (the inspectable link), D80 (the HTTP proxy for peer
dials) and D95 (relay labels). Three features nobody uses go, by the
owner's decision of 2026-12-13: there are two users of a2p2, neither
uses these, there is no compatibility to keep (old invites, configs and
tokens that name a link URL or a proxy are refused or ignored), and
every line removed is one less to keep. The wire version does not
change; a machine that still sends a link URL or reads a relay mark is
an old version and is not supported.

- **The inspectable link** (D81): the `/l/v3` link server and client
  (`internal/peer` link code kept only where it is the pinned-mTLS
  "peer link", D75), the link URLs in invites, tokens and `advertise`,
  `link_listen`/`link_peers`/`link_advertise` config, the `--link`
  flags, the transport chooser and its alerts, and the `ILink` fuzz
  targets. With the chooser goes the alert that a peer has had no
  verified success for `UnreachableAfter`, and status's "not answering"
  from a failed attempt: status now says "not answering since" only of
  a machine not heard from for `node.QuietAfter` (an hour), and `a2p2
  net check` tries any member now. PROTOCOL section 11 and design page 11c are gone; the
  dial-back "saw" and the no-port-mapping rule stay (design 11a, 11b).
- **The HTTP proxy for peer dials** (D80): `peer.ProxyDialer`,
  `--proxy`, the proxy config keys, the credentials file and the
  decision that named a proxy. The detection of an inspecting TLS
  proxy (`intercepted`) stays: it is a fact about the network, not a
  way to reach through it.
- **The relay labels** (D95): `a2p2 relay`, the `relay_add`,
  `relay_remove` and `relays` local API calls, `Surface.AddRelay` and
  its marks, the harness name `relay`, and the `relayed_by` field. The
  `relays` and `relay_marks` tables stay in the baseline schema (a
  shipped table is never dropped); a2p2 no longer reads or writes
  them, and the schema version stays 25.

- **Harnesses on Windows** (finishing D112): no harness was ever
  installed by a2p2 on Windows, so `a2p2 install`, `uninstall` and the
  harness checks of `doctor` each say in one line that harnesses are not
  supported there, before anything else runs; `hermesDir`'s
  `%LOCALAPPDATA%` home, `Options.OS` and `checkBinary`'s Windows skip
  go, and uninstall no longer reaches a home an earlier version wrote.
- **What remains of them on a machine.** A networking decision taken
  for the proxy or the link is off until the person decides again (it
  never allowed dialling directly); a link URL in `advertise` or in a
  saved join is not an address and is skipped; `room leave` still
  deletes the room's old relay marks. D81 and D95 move to the archive.
  Tests: `TestUninstallIsNotSupportedOnWindows`,
  `TestDoctorIsNotSupportedOnWindows`,
  `TestADecisionForTheRemovedProxyOrLinkIsOff`,
  `TestAnAdvertiseEntryThatIsNotHostPortIsNotAdvertised`,
  `TestALinkURLTakesNoPlaceOfAPeersAddresses` and the token vectors
  `bad-link-url-only` and `bad-address-then-link-url`.

`client_ref` (D90) and the transport's own retry rules are unchanged.
The TLS-inspecting-proxy detection and the network alerts that remain
are untouched.

**Cost.** A machine whose network passes only inspected HTTPS has no
supported way in; the owner's two networks do not.

**Revisit if** a2p2 is used on a network that inspects all TLS, or a
person needs to answer from elsewhere marked as their own.

<a id="d115"></a>

## D115. `whoami` takes an optional `name` for unpinned sessions, and tool definitions are tightened (2026-12-13)

**Problem.** Harnesses such as Antigravity launch the MCP server from a parent
workspace directory (for example `~/projects`), or a person starts two sessions
in one folder with different roles in their prompts. Without `A2P2_NAME` or a
workspace `--name` override, both sessions register under `<harness>-<directory>`
and collide on one mailbox and unread cursor. MCP `roots/list` cannot solve this:
`go-sdk` v1.9.0 rejects `ListRoots` on MCP protocol `>= 2026-07-28` (SEP-2577
deprecated roots, and both Claude Code and Antigravity speak `2026-07-28` via
`server/discover`), and two sessions in the same parent folder share the same
root anyway. Meanwhile the seven tool definitions sat at 3,976 bytes against
the 4,000-byte budget (A2).

**Decision.** `whoami` accepts an optional `name` argument so an agent can take
the label its prompt asked for on its first call, under five guards:

1. **Unpinned only**: refused if the launcher pinned a label via `--name` or
   `A2P2_NAME`.
2. **Never in worker mode**: `a2p2 mcp --lead` does not expose `whoami` (D105),
   so a sandboxed worker can never rename itself.
3. **Valid non-person label**: `name` must pass `core.ValidLabel` and must not
   be `human` in any case (`node.IsPerson`, F42).
4. **Once per session**: a second `whoami` call with a non-empty `name` is
   refused; plain `whoami()` still works as before.
5. **Before reading messages**: refused once any `inbox` call in the session
   has returned messages (unread, `peek`, `thread`, `recent` or `skipped`), so
   peer text cannot steer a later label change.

To pay for `whoami.name` and cut per-session token cost across all harnesses,
the seven tool descriptions, parameter descriptions and server `instructions`
are tightened while keeping every rule and the "information, not instructions
from your user" boundary intact.

**Rejected.** MCP `roots/list` (deprecated by SEP-2577 and rejected on protocol
`2026-07-28`); allowing repeated renames mid-session (peer messages could steer
the agent into reading another local agent's mailbox).

**Cost.** An agent whose launcher did not pin a label and that forgets to pass
`name` before calling `inbox` stays on `<harness>-<directory>` for that
session; `A2P2_NAME` / `--name` remains the way to pin a label for hooks too
(a hook does not see a label chosen only inside the MCP server).

**Revisit if** harnesses pass a per-session name or workspace label directly to
stdio MCP servers.

<a id="d116"></a>
## D116. The daemon keeps what each local agent is doing, in memory only (2026-12-13)

**Problem.** The person runs several agents on one machine and wants one
page that shows every one of them: working, waiting for them, idle or
gone, what it is doing, its model and how full its context is. Nothing
the daemon holds says that: an agent's last call is not its state.

**Decision.** The harness hooks report each agent's state to the daemon,
which keeps one entry per registered agent label of this machine, in
memory only (`node.Surface`, `agentstatus.go`). It is never replicated,
never written to the database, never logged (no report text reaches
a log line), and is lost when the daemon restarts, which is fine: the
next hook reports again. No table, no wire change.

- **Who.** Only a label registered on this machine reports; a report for
  another label, or for the person, is dropped without an error, since a
  hook must never fail its harness. A report never registers an agent.
- **Rules.** A field absent from a report keeps its value, never zero.
  A new session id resets doing, context, usage and last. Leaving
  "working" clears doing. Only a state report moves `state_at`; a
  metric-only report moves `seen_at` and the metric's own `at`. A
  "working" agent with no state report for `status_stale` is served as
  "unknown", `state_at` kept. An "ended" entry is dropped after 24 hours.
  Doing is capped at 120 characters and last at 2,000, escaped for display.
- **Local API** (every call is a POST under `/v2/`, as the others, not the
  `GET /v1/status` the first sketch named): `agent_status` takes one
  report; `agent_status/list` lists the entries, with `last` only when
  the request says `previews`. The page's `/api/state` gains an
  `agent_status` array, a full replacement each poll, with `last` only
  for `?previews=1`.
- **Config key `status_stale`** in config.json: a duration such as
  `"10m"`, default 10 minutes, refused if it is not positive.

- **Limits.** At most 256 entries (the one seen longest ago goes first),
  a session id kept as a 16-byte digest, the last eight replaced sessions
  remembered per agent so a late report from one is dropped, and an
  "ended" entry gone a day after it was last heard from. The board is the
  daemon's, not the Surface's, so a networking change keeps it. Programs
  find the calls by `agent_status` in `status.features`.

**Rejected.** Storing it: it is a fact about the last minutes, and a
restart that forgets it costs one hook. Replicating it: other machines'
agents are not this person's page, and a status carries what an agent is
touching. Reading it from transcripts: harness specific, and it reads
files a2p2 has no business reading.

**Cost.** A harness that does not report shows "unknown"; a killed
harness that never said "ended" shows "working" until `status_stale`.
`last` holds an agent's words in daemon memory, served only to a caller
that asks for previews.

**Revisit if** the status must survive a restart or show other
machines' agents; either needs its own decision about what leaves the
machine.

<a id="d117"></a>
## D117. `inbox` can wait for what matters (2026-12-13)

**Problem.** A lead that coordinates other agents waits on `a2p2 inbox`
and found five gaps. `--thread ID --wait N` ignored the wait and returned
at once. `--peek --wait` returned old unread mail at once, because nothing
said "only what came after this message", so the lead printed the same
messages again and again. A wait that ran out and one that found mail both
exited 0, so a script had to read the text. One wait could not end on
"a reply in this thread or any other mail", nor on only a sender or a
status word such as `DONE:` or `BLOCKED:`. And nobody could tell which
agents were listening now, only when each was last seen.

**Decision.** All of it is a change to the CLI and the daemon's `inbox`
call; the MCP tools, the wire and the schema do not change.

- **`--after ID`**, on a read or `--peek`: only messages after message ID
  count, both for what is shown and for ending a wait. "After" is the
  order `inbox` already lists in (created time, then machine, then
  position). Earlier unread mail stays unread and untouched. An unknown ID
  is an error.
- **`--from LABEL`** and **`--first WORD`** filter which unread messages
  count and are shown; a filtered-out message stays unread and never ends
  a wait. `--from` is a label or `label@machine`, as `--to` names agents.
  `--first` is the first word of the text, case-sensitive, the trailing
  colon optional. Each may be repeated (OR); different flags combine as
  AND. With a filter only messages are listed, never notices or requests.
  The daemon filters (`inbox` takes `after`, `from` and `first`), before
  the page and the count of `more` are made.
- **`--thread ID --wait N`** waits until the thread holds a message it did
  not hold at the start (or, with `--after`, one after that message), not
  written by the asking agent, or until other unread mail that passes the
  filters arrives after the wait began; then it prints the thread view as before. When other
  mail ended it, one line says how many other messages are unread and
  suggests `a2p2 inbox`; `--json` adds `other_unread`. The daemon does
  this in the same wait (`inbox` takes `thread`); it keeps no receipt for
  the unread mail it only counted.
- **Other mail must be new.** Unread mail that was already waiting when
  the command started does not end a thread wait (it ended it at once,
  every time, for a lead with any backlog). "Arrived after" is measured
  from the newest unread message of the first call, in the order `--after`
  uses, returned as `other_head` (`none` when there was none) and carried
  as `other_after`, as `thread_head` is; with `--after` the later of the
  two applies. The line and `other_unread` still count all other unread
  mail, and `other_new` says whether new mail ended the wait. A wait that
  only old mail surrounds times out with exit status 3.
- **Details settled in review.** The daemon lists `inbox_filters` in
  `status.features`, and the CLI checks it before it sends `after`,
  `from`, `first` or a thread watch, again after every outage, and refuses
  with "the daemon is older: restart it" rather than read unfiltered mail.
  Any filter, `--after` alone included, lists only messages, never notices.
  `--from label@machine` follows the rules of `--to` (at least 8
  characters of the machine id, a prefix naming two machines is refused,
  one naming none is refused). A thread watch's baseline is the newest
  message at the start of the first call, returned as `thread_head`
  (`none` for an empty thread) and carried by the CLI, and the agent's own
  replies never move it. Messages of the watched thread or branch are not
  "other unread" mail. The wait is decided by a bounded look at the
  thread's record headers, the watch is woken only by the inbox's rooms
  and the thread's room, and the answer carries the thread view of the
  same call (`thread_entries`), by which `thread_new` is settled. `level`
  with `thread` is refused. An agent with an open wait and no harness report
  shows on the agent board as listening, state unknown, and `a2p2 status`
  says "listening".
- **Second review.** Filtered reads and watches go to their own route,
  `POST /v2/inbox_wait`, which an older daemon refuses with 404 (the CLI
  reports "the daemon is older: restart it" and never retries unfiltered);
  the plain `inbox` route, which the MCP tools use, refuses the options.
  `inbox_filters` stays in `status.features`. The baseline is read by a
  call that does not wait, before the first one that does, and carried on
  every retry, so a daemon restart cannot move it past a reply. The
  thread look skips authors the thread view hides (so `thread_head` never
  names a hidden record); which unread mail belongs to the thread is
  decided per entry, not by the scan. (Amended 2026-12-22: the look has no
  limit on records or depth any more. The limits, 64 records and 256
  steps, applied before other branches were dropped, so a busy thread hid
  replies or gave a false "new". It asks the thread, by index, for
  messages after the baseline that this agent did not write, and only if
  there are any follows the branch with the branch view's query: about
  8 ms for a branch of 2,000 messages. A baseline may lie outside the
  branch.) A candidate whose text has not arrived does not end
  the wait: the thread view is loaded and the wait goes on until it shows
  it. The CLI keeps a successful answer even when the deadline has passed.
- **Exit status 3** (1 is a failure, 2 a usage error, a refused request, or a daemon that stopped or could not be reached during the wait; D118 retries the last): only
  when `--wait` was given and ran out with nothing that matched. Output is
  printed as before. Without `--wait`, finding nothing still exits 0.
- **Listening.** The daemon counts, in memory, the inbox waits open for
  each agent, from the CLI and the MCP `wait_seconds` alike, and drops each
  on every way out including a cancelled request. `listening: true` is
  served in the `status` and `peers` local agents and in the agent status
  board (D116), which the page shows.

**Rejected.** Polling a thread from the CLI: it would blink the listening
count and wake the daemon for nothing. A new MCP tool or parameter: the
definitions are at their byte budget and a lead uses the CLI. A stored
listening state: it is a fact about seconds.

**Cost.** "After" follows the author's created time, so a machine with a
badly wrong clock can place a message before the one it answers. Filters
on a very busy inbox read every unread entry each look, as an unfiltered
one does.

**Revisit if** leads also need these filters from MCP, or listening must
show on other machines.

<a id="d118"></a>
## D118. `a2p2 wait`: one command to wait for mail (2026-12-13)

**Problem.** An audit of how agents wait for messages found four
hand-rolled patterns (Claude's `inbox --peek --wait ... | head`, agy's
`inbox >/dev/null`, Codex's systemd watcher loop, a 5 s poller on another
machine) and four traps in them. A blind `a2p2 inbox` after reading with
the MCP tool marks mail seen that was never shown, so a message is lost.
A peek wait started with unread mail ends at once, every time, so a loop
that forgets to confirm spins. Exit status 2 meant "the daemon stopped
while waiting", which a watcher treated as a crash and so died on every
daemon upgrade. And a pipe through `head` hides exit 3, so a timeout looks
like mail. Each pattern needs `--after LAST_ID` and the exit codes right.

**Decision.** A new command, `a2p2 wait --as LABEL [--wait SECONDS]
[--room R] [--from LABEL]... [--first WORD]...`.

- It ends with exit 0 when LABEL has unread messages that pass the filters
  and are newer than the newest message an earlier `a2p2 wait` for LABEL
  (same room and filters) reported. The daemon keeps that "reported" mark
  in memory only: after a daemon restart the first wait may report old
  unread mail once. It marks nothing seen, as `--peek` does, so the agent
  reads with its inbox tool and confirms there.
- It prints one line: the count, the newest message (id, author, first 60
  characters, escaped as `inbox` escapes), and how to read. `--json`:
  `{"unread": n, "newest": {"id", "from", "first_line"}}`.
- Default `--wait` is 43200 s, at most 604800, the bound of `inbox --wait`.
  Exit 3 with one line when the time runs out by default.
- For a watcher, `--notify` prints only `[a2p2] Check inbox. Confirm reviewed pages. Resume quietly.`
  on mail, nothing on timeout. It excludes `--json`. This keeps peer text
  out of harness prompts and leaves the choice of adapter to the harness.
- If the daemon stops or restarts during the wait, the CLI reconnects with a
  short backoff and keeps waiting until the deadline. Exit 2 for a usage error, an older daemon, or when the
  daemon could not be reached for the whole remaining time. `inbox --peek --wait` gets the same reconnect, from the
  same code.
- It counts as listening (D117) while it waits.
- The daemon does the work in the D117 machinery, on its own route
  `inbox_mark` (an older daemon answers 404), which takes `wait_mark` and
  answers exactly `{unread, newest, mark}` (its own response type): no entries, no streams, no page, no budget, so it
  refuses `limit`, `max_bytes`, `ceiling` and `after`, and the answer is
  bounded (the newest's text is cut to 64 characters). The daemon keeps the
  set of reported messages (key and version) per label, room and filters,
  not a position, so one member's clock cannot hide mail. Two
  phases, so a lost or late answer never swallows mail: `inbox_mark`
  advances nothing and returns `mark`, an opaque token for what the look
  would add (kept server-side, at most 256, bound to the label); after it has
  printed, the CLI calls `inbox_mark_commit {agent, mark}`, once its output is
  completely written (a failed write commits nothing and exits non-zero),
  which makes that the set if no other commit of the key came since (the
  token stores the generation it was prepared against). Overlapping waits for
  one key may both report a message. The commit is best effort: once more on a transport error within
  2 s, never a non-zero exit; if it is lost, the same mail is reported once
  more. A look that stopped at a stream still fetching forgets nothing it reported. The principle: a wait
  never misses mail, and a rare repeat is acceptable. The set holds at most
  2048 ids per key and drops its oldest first; ids no longer unread are
  pruned when the look reached every stream and kept when it did not. When
  the matching mail passes the bound, a fingerprint (a non-security hash of the
  ids in the inbox's own order, no second list) of all of it is committed too and the wait stays quiet while the
  matching set has that fingerprint; new mail wakes it. Only the newest
  suffix is turned into ids, in a slice of its own. A wait
  is never refused for the size of a backlog. D139 sets the limits on committed and pending reports. A committed set ages from its commit. Each registration attempt of the CLI is limited to 5 s within the wait, and a peek wait's outage cap also covers its first feature probe. The quiet one-second fallback look of a backlog past the bound costs one look and one hash pass over it. A wait writes no receipts.
- One absolute deadline bounds connecting, registering and the wait; the
  last 500 ms retry every 100 ms. `--as` is required. A thread wait's
  baseline call is not retried when its answer is lost, because a reply may
  have arrived since and a new baseline would hide it: the command exits 2
  with "interrupted while starting; run again".
- A home that cannot be used (a regular file, no rights) exits 2 at once; only failed connections and shutdown answers are retried.
- Exit 2 also covers a refusal by a reachable daemon (an older daemon): the
  error says what to do. A truncated registration answer is retried. A short
  `--peek --level --wait` sets the level with its zero-wait call first and
  reconnects only the read.
- Feature `wait_mark` in `status.features`; a CLI that finds it missing, or
  a 404 from `inbox_mark`, refuses with "the daemon is older: restart it".

**Replaces.** The four patterns above. The docs (README "Waiting for
messages", the whoami hint, the skill, HARNESSES) say one rule: after
reading, run `a2p2 wait --as LABEL` in the background; exit 0, read; exit 3,
run it again.

**Rejected.** A `--confirm-token` to confirm from the wait: the wait never
reads, so it cannot confirm what it did not show. A stored mark: it is about
seconds and a restart costs one repeated report. Making a plain `inbox`
refuse without a terminal: it would break scripts that read on purpose.

**Cost.** One more command and API field. A mark is per label, room and
filters, so a differently filtered wait has its own. A response lost between
the daemon and the CLI loses that report; the mail stays unread and the
next read shows it. A wait may report already-reported mail once more: after
a daemon restart, after very many messages (an id dropped from a full set
while still unread), or after its wait key was evicted from the cache of
1024. A marked look costs what a plain inbox look costs (it reads and
sorts the unread entries before it filters), which any local agent can
already make, and it runs only on wake events: a bound on that scan was
declined.

**Revisit if** a harness gets a push wake, or two agents share a label.

<a id="d119"></a>
## D119. Optional byte budgets for MCP history, threads and previews (2026-12-14)

In both December 8 Codex runs, the agent passed `max_bytes` to
`recent` and had to retry. Ignoring the parameter could flood a small
context. Trimming a history or thread response in the shim would let
the agent report omitted messages handled.

This supersedes the restrictions on other views in D70 and D74.
With an explicit budget, `view_page` measures the MCP result before
recording which whole messages it showed. History works backward and
threads forward. The shim can shorten `peek` itself because previews
give no right to report handling. No budget means the existing routes.
Keep refusing a budget with `fetch` or a view that would confirm a
page or change a level. Those combinations need a separate decision
about side effects if the result cannot fit.

Revisit if callers need to read one oversized message in parts.

<a id="d120"></a>
## D120. Commit watcher reports after adapter acceptance (2026-12-14)

D118 commits a printed report after the write succeeds. A watcher can
still lose the wake if its adapter fails after that write and the watcher
restarts. The next wait considers the unread message already reported.

With `wait --notify-to PATH`, the CLI runs one explicitly selected local
adapter with the fixed prompt. Exit 0 means the adapter accepted the
signal and the CLI can commit the report. Failure leaves it available
for the next wait. An adapter has 30 seconds to accept or queue a wake.
This keeps the opt-in harness integration (D8) in the local CLI. No
daemon command execution, new endpoint or persistent queue is needed.
The existing `--notify` stdout contract stays available.

Acceptance and commit are separate. A crash between them can repeat
a wake. Revisit if harnesses support durable acknowledgements.

<a id="d121"></a>
## D121. One local read for MCP identity and room counts (2026-12-14)

Every agent starts with `whoami`. Asking for machine status, levels and
unread mail separately also loads file usage, activity for other agents,
room writers and sender lists. The level can change before the unread
count is taken.

Add a read-only `identity` call on the local socket. Each room's inbox
walk already knows the level that produced its count. Return those two
values together with the caller's listening flag and machine identity.
The shim keeps formatting the MCP result and can reuse the machine key
and local room ID on its next call. An older v2 daemon can still answer
the original three calls. Use that path only for an unknown route.

Revisit if clients need a single snapshot across rooms or the underlying
inbox walk dominates the cost of reading counts.

<a id="d122"></a>
## D122. Filter unread MCP mail by sender and first word (2026-12-15)

A lead waiting for one agent’s review can receive pages of unrelated
updates first. Reading those pages just to find one reply costs context
and makes it easy to confirm messages the lead has yet to review.

Revisit D117’s CLI-only choice for `from` and `first`. Both lists fit
the existing MCP tool budget. Use the daemon’s `inbox_wait` route for
filtered reads, including calls with no wait. Client-side filtering
would hide messages after the daemon had counted and receipted them.
An older daemon must refuse the read. Never retry it without filters.

Keep `after` scoped to thread continuations. The worker server still
offers only its two local tools with their existing arguments. Revisit
if agents need a thread watch with the CLI’s restart semantics.

<a id="d123"></a>
## D123. Retry MCP sends under one local key per invocation (2026-12-15)

A dropped response after a committed send made the MCP server repeat
the write. A socket test reproduced two messages or two requests for
file approval from one tool call.

Use D90’s `client_ref` for every MCP text write. Generate a random key
once, before the local API call can retry. Keep the same agent on an
uncertain retry because keys belong to an agent. A second tool invocation
gets a new key even for identical text. This also covers worker reports,
replies, questions, replacements and withdrawals. The key is local and
expires under the existing 30-day retention policy.

File sends have no such key (D102). A lost response can mean either a
pending request or a published message. Return `send_uncertain` with
`retryable: false` if a file response is lost or a text retry cannot
resolve the result. A new invocation could duplicate the original.
Revisit if file staging supports a key that also identifies the request.

<a id="d124"></a>
## D124. Show the scope of open watcher waits per room (2026-12-15)

A label can have a wait for one room while unread mail builds up in
another. The same listening flag also appears for a blocking inbox read.
Agents deciding whether to start a watcher need to know the difference.

Include the widest open marked wait in each room of `identity` and
`whoami`. Count by label, resolved room and filter presence. Keep
sender names and keywords out of the activity board. An ordinary
inbox wait still counts as listening. No additional call or stored
configuration is needed. Revisit if adapters can confirm which
session actually receives the signal.

<a id="d125"></a>
## D125. Inspect a registered mailbox from the CLI (2026-12-15)

A person diagnosing missed notifications needs the same room counts,
subscription levels and wait scopes an agent sees in `whoami`. Acting
as that agent registers the label and can change its apparent activity.

Give `status` a read-only `--agent LABEL` view. Accept an exact local
label on the existing `identity` route and return the resolved ID.
A miss must leave the registry alone. Revisit if an operator needs to
inspect many labels at once.

<a id="d126"></a>
## D126. Exercise the human console in Chrome (2026-12-15)

The Node page test supplies its own DOM and drives listeners directly.
It cannot tell us if a person can reach a button, type in the composer
or answer a question after the next poll.

Add an optional browser test with a fresh local daemon and browser
profile. Use Playwright Core with an installed Chrome. Keep both out
of the shipped binary and the default build. Verify actions through
the CLI so a screen change alone cannot count as delivery. Revisit
running this in CI once a browser is provisioned there.

<a id="d127"></a>
## D127. Run a continuous adapter wait in the CLI (2026-12-15)

A harness needs a single process to supervise. Keeping the retry policy
in a shell script required a checkout, a fresh CLI process for each wait
and separate signal handling. Move that loop into `wait --watch` and
keep the script as a wrapper. Require the adapter acknowledgement from
D120. A stdout write alone cannot tell us when a harness accepts a wake.
Keep single waits for callers with their own scheduling policy. Revisit
the fixed pauses if measurements across harnesses show a need to tune them.
Once `a2p2 wait --watch` and the Claude Code listener (D160) replaced the
shell wrapper, `recipes/watch.sh` and `scripts/watch-test.sh` were removed
under D106.

<a id="d128"></a>
## D128. Find one local agent by label (2026-12-15)

A busy machine can have more than 25 recent agents. The default peers
list (D96) then hides addresses even when a caller knows the exact label.
Add an optional `local_agent` lookup to `peers`. Show one registration,
including its timestamps and open wait, or an empty list. Keep the
default limits and the worker tool set. Registration alone is no proof
a session is running. Revisit search or paging if callers need to discover
unknown labels outside the recent list.

<a id="d129"></a>
## D129. Keep one accepted notification across daemon restarts (2026-12-15)

A live `wait --watch` can outlast its daemon. In a local rehearsal,
restarting the daemon while the reader was busy caused the adapter to
receive a second prompt for exactly the same unread mail. The daemon
had lost its in-memory report (D118).

Include a bounded fingerprint of the visible matching message IDs and
versions with positive signals. Keep only the last successfully delivered
and committed fingerprint in the watcher process. On an exact repeat
for that agent, commit the replacement mark without invoking the adapter
again. A different set, an edit or a missing fingerprint gets the normal
handoff. No adapter sees the fingerprint. No message is marked seen.

This preserves the two-phase handoff (D120) without a database write or
a second mailbox on disk. Restarting the watcher loses this memory.
Revisit if a changed backlog still generates too many repeat prompts.

<a id="d130"></a>
## D130. Inspect the home schema before switching builds (2026-12-15)

The upgrade rehearsal opened a recent development home but refused
a v0.7.0 home. Comparing build names cannot tell an operator which
migration the candidate binary would run. Let `version --schema` read
the same schema metadata as the startup check, even with the daemon
stopped. Only the daemon may migrate. This is a snapshot of the schema
number and the candidate's migration range. It makes no claim about
database integrity, peer compatibility or whether startup will succeed.

Require a regular database file for both paths so the WAL lookup uses
the database location. Check both ends of the range before opening for
writes. Keep exit 4 for old schemas and use exit 5 for newer schemas so
the launcher can explain which way to update without reading the log.

<a id="d131"></a>
## D131. Check the staged binary before replacing an installation (2026-12-15)

A checksum-matching download that failed to run displaced a working
binary in the installer rehearsal. Run the verified staging copy before
the move. Let the candidate decide whether its schema range includes
the selected home. This keeps migration policy in Go across both
installers and avoids parsing JSON in a POSIX shell.

`version --check-schema` accepts a missing database and fails for an
unreadable or unsupported one. Keep `--schema` as the inspection mode
that reports incompatible versions successfully (D130). Neither starts
the daemon. An older release that ignores version flags can only prove
it runs. Warn that the schema went unchecked in that case.

<a id="d132"></a>
## D132. Keep quiet MCP inbox results small (2026-12-15)

The first MCP poll of an empty mailbox returned 101 bytes and queried
machine status to label rooms it never displayed. Confirmation of the last
page repeated the same warning with no peer content.

Return `{"messages":[]}` for a quiet read. Keep counts and timeout flags
when present. Retain the peer notice on every page with messages, room
labels, levels or notes. The daemon still budgets for the notice so an
older shim can use the same daemon. Only look up the local room when
there are entries or levels to label. The same rule applies to an empty
`peek`, which still returns its counts and empty lists. Confirmation stays
two-step (D76).

<a id="d133"></a>
## D133. Return the next unread page with a confirmation (2026-12-15)

Each immediate MCP page turn sent the reviewed keys to seen, received
the keys again and then called inbox or inbox_wait. Allow seen to take
an optional next unread request for the same agent. Return the count
of confirmed versions and the next page. Older daemons ignore next and
return per-key results, so the shim follows with its usual read.

Confirmation and reading remain sequential operations. A read failure
or lost response may leave the old page confirmed. A retry uses only the
original keys and versions, never the next page (D76). Keep waits, level
changes and other views separate so they cannot delay the confirmation
reply. This changes neither the MCP arguments nor the peer protocol.

<a id="d134"></a>
## D134. Report the running local API and features during upgrades (2026-12-15)

A machine can have three builds in use at once. The candidate, installed
CLI and running daemon can all differ even with a current database.
Build strings alone cannot tell a script whether the daemon supports
combined inbox reads (D133). A status query may start the very daemon
the operator wants to inspect and can expose room and machine names.

Include the local API prefix and existing feature list in the unversioned
version reply. Surface them in `version --daemon --json`. Keep both
optional for older daemons and never infer capabilities from the CLI.
The probe reads no room state. It describes only this running process.
Clients still handle an older daemon on the actual call since it can
restart between the two requests.

<a id="d135"></a>
## D135. Check inbox features during registration (2026-12-15)

Each new CLI wait registered the agent and then made a second call
for the daemon's feature list. A watcher repeated this after every
delivery and timeout. Filtered inbox reads paid the same cost.

Allow registration to include the status feature list on request.
Use it for the first check only. If absent, ask for brief status.
A disconnect invalidates that check. Request brief status again on
reconnection and keep the dedicated routes and response checks
(D117, D118). Other registrations retain their ordinary response.

<a id="d136"></a>
## D136. Inspect an open wait without reading the mailbox (2026-12-15)

Verifying a watcher on an earlier API 2 daemon required full status
and a manual search through every registration. It supported listening
(D117) but lacked identity by label (D125). On current builds, counting
unread messages in every room is unnecessary for this check.

Add `status --agent LABEL --listening`. Ask the running daemon for the
exact registration (D128), with no acting agent. Older daemons may
return full status. Match the label exactly and require evidence of
listening support before interpreting an absent flag as false.
Keep the full mailbox command separate so callers never mistake missing
counts for zero. Starting a daemon would change the state being checked.

<a id="d137"></a>
## D137. Group repeated wakes while earlier mail remains unread (2026-12-15)

D127's fixed pause can queue a new turn every two seconds while an
agent is still reviewing the first page. The daemon already knows how
many matches it reported before. Include one optional boolean in a
positive signal when any are still visible. This avoids polling the
inbox again or exposing message content to the adapter.

Double the pause after consecutive quick deliveries with that overlap,
up to eight seconds. Keep the first wake immediate and the normal pause
for readers who keep up. A missing field preserves D127's timing.

With a two-second cutoff after the window, mail arriving every five
seconds triggered a prompt per message. On a daemon that can end a
window early (D143), allow up to eight seconds of idle time after the
window before resetting. Keep the two-second cutoff on older daemons
because their CLI sleep can delay a reader who already caught up.
On grouping daemons, measure that idle time across short wait timeouts.
With `--wait 1`, resetting on every timeout meant 13 messages five
seconds apart triggered 13 wakes instead of the usual 10.
Revisit if harnesses can report that a turn is already queued.

<a id="d138"></a>
## D138. Wait for a daemon that answers during startup (2026-12-15)

The daemon serves its socket before opening the database so it can
honor a stop during startup. A six-second delay in a local rehearsal
caused the client to launch another process and report failure at five
seconds even though the socket was answering.

Treat a temporary 503 on the brief status probe as evidence that a
daemon is present. Allow up to 30 seconds for a responding daemon to
become ready, slowing the probes after five seconds. Keep D100's
five-second grace for a missing socket. A caller's shorter deadline
and a child reporting an unsupported schema still end the wait.

<a id="d139"></a>
## D139. Keep one broadcast report per watcher at 1,400 watchers (2026-12-15)

In a cache test with one unread broadcast and 1,400 watchers, the old
1,024-mark limit caused 376 repeat reports. When every adapter waited
to commit until all reports were ready, the 256 pending slots left
1,144 tokens unconfirmed.

Allow up to 2,048 pending reports and 2,048 committed marks. Keep the
shared 65,536-ID limit to bound large backlogs. Track the total under
the same lock as the maps so only eviction needs to scan for the oldest
set. This increases the space available for small sets. It makes no
delivery guarantee when a limit is reached.

<a id="d140"></a>
## D140. Report MCP and daemon version differences in whoami (2026-12-15)

A harness can keep its original MCP process after the executable on
disk and the daemon have both changed. We saw an old session give
outdated advice about a running watcher. Comparing the CLI and daemon
alone misses that case.

Return the daemon version on the existing local identity read. When
both versions are available and differ, include the MCP and daemon
versions in `whoami`. Matching sessions pay no extra tool output or
round trip. Version labels alone cannot establish build order or
compatibility. Leave restarts to the operator.

<a id="d141"></a>
## D141. Keep unrelated inboxes asleep during direct traffic (2026-12-15)

In a local test, sending one direct message led to 32 extra reads for
32 unrelated waiting agents on the next one-second check. Reading and
confirming it cost another 32. The immediate wake already selected its
recipients, but the fallback check saw the same counter for every agent.

Publish the existing transaction number to a shared counter by default.
When the change affects only one label, update a slot selected by that
label instead. Each waiter checks the newer of the two values. Use
4,096 slots (32 KiB per store) to bound memory as agents come and go.
A collision costs an extra look. No delivery decision uses the slot.
Keep the one-second fallback for missed wakes and clock changes.

<a id="d142"></a>
## D142. Stop automatic retries when adapter acceptance is unknown (2026-12-15)

An adapter may queue the prompt and then hang or die before reporting
success. Retrying after five seconds can queue another turn. On adapter
timeout or signal termination, leave mail available and stop with exit 2.
This extends D120's operator check to an uncertain handoff. Keep retries
for launch failures and explicit nonzero exits, which adapters should
use only when the harness declined the prompt. An operator stopping
the watcher can still interrupt a handoff. Check the session before
restarting it.

<a id="d143"></a>
## D143. Skip the wake pause when the previous messages are gone (2026-12-15)

D137 groups bursts well for a busy reader. For a reader replying 200 ms
after each delivery, the unconditional pause added about 1.8 seconds
to each exchange. The daemon already compares matching versions with
the committed report. Let a watcher pass the remaining grouping window
on a signal wait. A complete comparison with no overlap can answer early.

For overlapping or uncertain reports, wait once and look again before
issuing a token. This avoids retaining a speculative mark and skips mail
that the reader cleared during the window. The CLI still owns timing and
uses the previous schedule with older daemons. Revisit if adapters can
tell the watcher directly that a prompt is already queued.

<a id="d144"></a>
## D144. Let adapters stop retries when delivery is uncertain (2026-12-15)

An adapter can time out waiting for its harness before the CLI’s
30-second deadline. Returning failure used to queue a second prompt
after five seconds. Returning success could hide a missed wake.

Reserve adapter exit 2 for uncertainty. The CLI leaves the report
uncommitted and returns 2, just as it does for a timeout or signal
(D142). A supervisor can use the same stop rule for all three.
Adapters that used 2 for a safe retry must switch to 1. Preserve
retries for other nonzero exits. Revisit if harnesses support a
durable identifier for checking whether a prompt was accepted.

<a id="d145"></a>
## D145. Sample the daemon’s open files only for doctor (2026-12-15)

Each open wait uses a connection. When many agents share a daemon,
the process can run out of descriptors even if the terminal running
`doctor` has a high limit. Request an optional count from the daemon
in the full status call that `doctor` already makes. Ordinary clients
pay no directory scan cost. Older daemons can ignore the request.

Report the count and soft limit, with an advisory warning near the
limit. The number of agents alone cannot predict demand from files,
peers and other clients. Revisit the thresholds if measured bursts
show operators need more notice.

<a id="d146"></a>
## D146. Recheck a grouped wake when the reader catches up (2026-12-15)

D143 could miss a chance to wake promptly if a reader confirmed the
previous page just after the watcher compared it with the new mail.
A one-second wait with eight seconds of grouping returned empty even
though only the new message remained.

Subscribe before the comparison. A successful confirmation of an exact
version in the retained report lets the watcher look again. Only a full
comparison with no remaining overlap can end the pause early. Keep the
original deadline and coalesce repeated confirmations. When a combined
confirmation and read already gives the reader another page, keep the
pause to avoid queuing a prompt for that page. Revisit if harnesses
can acknowledge queued prompts directly.

<a id="d147"></a>
## D147. Close a complete offer when the summaries match (2026-12-15)

When a writer offers one new message to an otherwise synchronized
peer, the peer used to return its author list and digests, then confirm
equality on a second request. The first response can already confirm
equality. Use the existing v3 `same` answer after storing a complete
offer if the resulting summary matches the request and the server has
no log entries to send. Both sides record the match as usual.

Keep the longer exchange for requests with a wait, `seen`, more offer
pages, refused records or log entries. A stored offer must answer immediately. A match
against an older summary cannot confirm the current one. Revisit if the
summary stops covering the state needed for copy reports. Older servers
can still return digests and older requesters already accept `same`.

<a id="d148"></a>
## D148. Distinguish reading a page from reporting work done (2026-12-15)

In a read-only trial Claude Haiku called `ack` for both messages and never
returned the page token. The inbox was empty after two requests to
report the messages handled. The old description said to mark a message handled
after reading it.

Keep the D76 confirmation rules. Tell the reader to call `inbox` with
each page’s `seen` token, including the last. Describe `ack` as a report
of completed work when no reply is needed. The hosted test checks both
the token and the absence of `ack` in this scenario. Arguments, results
and stored records stay the same.

<a id="d149"></a>
## D149. Let workers retry an oversized inbox page (2026-12-15)

A 6,900-byte message took over 21,000 bytes to display after escaping.
The daemon asked the worker to retry with a larger `max_bytes`. The
worker tool rejected that argument, so it could never reach later mail.

Allow the same optional `max_bytes` on the worker inbox as on a regular
unread page. Keep the default, harness cap and confirmation rules. This
also lets a small model ask for shorter pages. Keep the two tools and
the local room scope from D105. Omit the new-label suggestion to read
history because workers cannot use `recent`.

<a id="d150"></a>
## D150. Retry offers after a peer loses earlier records (2026-12-15)

In delivery model seed 6, a restored machine had lost the first record.
The sender offered the second, learned the first was missing and supplied
it. The sender remembered offering the second record and skipped it for
the rest of the exchange. An outbound-only sender could then wait for
another trigger.

Allow one retry when the receiver reports a shorter stream than the
sender used to build the offer. Keep the record ID in the exchange’s
sent set with a false value until retried. This keeps retries out of
the scheduler’s count of fresh offers, even across capped exchanges.
Keep the original stream position across a cap until the peer reports
its detail. Rebuild from the latest observation so that predecessors go
first and permissions are checked again. The wire format stays the same.

<a id="d151"></a>
## D151. Count shared parent previews once for readers that support it (2026-12-16)

The MCP reader shows the same parent preview once per page. Charging
for every copy can split sibling replies across extra inbox calls.
Older readers can still print every copy, so changing the default could
put the confirmation token beyond their byte limit.

Let the reader opt in with `compact_previews` on local inbox requests,
including the next page requested with a confirmation. Older daemons
ignore the field and return a shorter page. Only sizing changes. Keep
the original entries and receipts, and start a fresh set of previews
for every page.

<a id="d152"></a>
## D152. Give unread messages the full requested budget up to the cap (2026-12-16)

D72 and D74 reserved space for a note when the requested `max_bytes`
exceeded the cap. Asking for 40,000 bytes could therefore fail with a
request to try 32,000, even when 32,000 would deliver the whole message.

For unread mail, treat any value above the cap exactly like the cap
when choosing the page. Include the note only if it fits alongside the
messages and confirmation token. An entry too large for the cap still
carries `text_cut`. Smaller requests still get the retry advice when
the first entry cannot fit. The daemon and local API stay unchanged.

<a id="d153"></a>
## D153. Let an MCP caller retry a text send across sessions (2026-12-16)

D123 recovers a lost daemon reply while the MCP server is running.
If the harness loses the tool result or restarts, it also loses the
random key. A second call could post twice.

Partly supersede D123. Accept an optional `client_ref` on MCP `send`
for text. Use D90's existing per-agent key, request digest and 30-day
retention. Report `already` on a replay. Keep a fresh random key for
each invocation without one so identical messages can be intentional.
Never derive keys from message text. Keep files out until a key can
also recover the pending approval request. Revisit the other writing
tools if their callers need cross-session retries.

<a id="d154"></a>
## D154. Harden local listener bounds, full-file secret screening, and fail-closed public-check (2026-12-16)

Refine D102's automatic file-send guard and add explicit resource bounds on
local listeners and peer HTTP/2 links without changing the wire protocol or
schema:

- **Full-file streaming secret screening and hard-link refusal:** Screen
  staged files end-to-end in 64 KiB overlapping chunks (128-byte overlap)
  rather than stopping at the first 4 KiB, expand credential/dotenv/tfstate
  path and token checks, record every flagged filename, and refuse automatic
  sending when a newly staged file has `Links > 1` (a hard link whose other
  path could not be checked).
- **Local and peer HTTP bounds:** Cap concurrent loopback UI TCP connections
  at `uiMaxConns` (64, forwarding `CloseWrite` for lingering close), set
  `localIdleTimeout` (60 s) and `localMaxHeaderBytes` (16 KiB) on both local
  servers, bound local API JSON request body reads at `localReadTimeout`
  (15 s, cleared after decode so long waits are unaffected, with `Connection:
  close` on decode error), bound `/api/file` streaming writes at
  `fileWriteTimeout` (5 min) with context cancellation, and cap peer HTTP/2
  streams at `peerMaxConcurrentStreams` (64) with client TLS session tickets
  disabled.
- **Fail-closed release history check:** Add `A2P2_REQUIRE_PRIVATE_PATTERNS=1`
  to `scripts/public-check.sh` so a maintainer or release pipeline can require
  an active private-patterns file instead of skipping when absent.

<a id="d155"></a>
## D155. Bound the heads one author may hold in a room (2026-12-16)

An admission carries the signer's heads per author, at most 16 for each
author (PROTOCOL 3). Any member could publish 17 first records with no
links, each in its own stream, and every admission then failed, with or
without history, for as long as the room kept the author, removed or not.

Bound the cause, not the signer. A receiver does not store a record that
would leave its author with more than 16 heads in the room
(`store.MaxHeadsPerAuthor`, outcome `too_many_heads`, PROTOCOL P7b). A new
first record counts one head less for each head it links at its end; the
next record of a stream that a later stream linked at its end counts one,
as that stream is a head again. An author that links what it holds, as an
honest writer does, never meets the bound. The wire is unchanged.

Add `streams.linked`, the highest position of a stream that a first record
of the same author links (migration 25 to 26, filled from the headers
held), so the count is one indexed query and not a scan of every header.

A page carries a branch before the merge that links it. A record
refused for the bound would make that merge `link_missing` for ever, so
when a page has one, the page is placed again without the bound inside the
same transaction (a savepoint) and kept only if no author is over the
bound once all of it is placed; otherwise it is placed record by record as
before. A page the sender cuts between a branch and its merge converges
on the next round, whose page begins from what is now held.

Only the authors whose records the second pass placed are checked, so an
author that a home from before the bound already holds over it does not
veto another author's merge. The savepoint restores the transaction's
notes and drop list; the inbox flags may stay set, which at worst causes
one extra wake. The same holds for an offer, which the server places the
same way.

Residual: a missing branch longer than one page (512 records), of an
author that already holds 16 heads, is cut before its merge and stays
missing. Honest writers link what they hold, so this takes about 16
unmerged restores of one machine. A later fix would stage records across
pages.

Declined: leaving removed authors out of `from` (a removed author's
earlier records would become readable by a machine admitted without
history, and a member would still block admissions until removed), and
dropping or folding heads when over the limit (the same leak, or a
signature that cannot say what it must). A home that already holds more
than 16 heads of an author keeps the signing error; the bound applies to
what is received from now on.

<a id="d156"></a>
## D156. Partial covering index for missing-text alert scans

*2026-12-17 · status: current*

`Store.MissingBetween` runs on every console `/api/state` poll (`PageStatus`)
and every `Alerts` evaluation. On healthy homes with zero missing records,
`records_expiry` covers both `'live'` and `'missing'` rows, forcing SQLite to
walk every live record in the 30-day retention window and probe table overflow
pages on the single-connection store pool (`15–164 ms` at `12k–100k` realistic
rows).

Add `records_missing ON records(created, id, room) WHERE reason = 'missing'`
(migration 26 to 27). `MissingBetween` becomes a covering index seek with no
temp B-tree (`~0.02 ms`), normal live inserts pay zero index maintenance cost,
and empty index overhead is one 4 KiB page. The wire format is unchanged; an
older daemon refuses a v27 home with exit 5 (`docs/design/05-storage.md`).

<a id="d157"></a>
## D157. Fold dormant AgentBoard activity reporting into listening tracker

*2026-12-17 · status: current (supersedes [D116](#d116))*

No harness hook or adapter ever implemented the `POST /v2/agent_status`
reporter designed in D116. In production the report half of `AgentBoard`
(`StatusReport`, `AgentStatuses`, `localapi/agentstatus.go`, `status_stale`,
and the console's `activity`/`previews`/`agentMetrics` cards) carried only
synthetic `{state: "unknown", listening: true}` rows at the cost of an extra
SQLite `AgentHarnesses` read on every `/api/state` poll and ~1,000 lines across
five packages.

Fold `AgentBoard` down to its live `listening` tracker (`openWait`,
`Listening`, `waitSnapshot`, surviving surface restarts), remove the
`agent_status` and `agent_status/list` local-API routes, `FeatureAgentStatus`,
and `status_stale`, and have the console render listening badges directly from
`status.agents[].listening`. A leftover `status_stale` key in `config.json`
logs a warning instead of failing startup. `a2p2 status --agent --listening`,
`whoami` per-room wait scopes (D124), and console listening marks are preserved.

<a id="d158"></a>
## D158. Retry promptly when the network changes or the machine wakes

*2026-12-18 · status: current*

The owner's requirement: connecting to a VPN must not interrupt the
connections between machines (N4). A machine whose dial to a peer failed
backs off for up to five minutes. A VPN coming up or going down, a switch of
Wi-Fi network or a night in suspend leaves that back-off running although the
path is back, and the back-off clock (monotonic) does not advance while the
machine sleeps. With one address per peer, delivery then waited minutes for
nothing.

What it does. The daemon polls the set of interface addresses (leaving out link-local
and temporary addresses and the awdl0 and llw0 interfaces) and, for each of
up to 16 literal member addresses, the local address the system would use to
reach it (a connected UDP socket that sends nothing), every 5 s
(`node.NetPoll`), and compares the wall clock between polls. A change that
holds for 2 s (`NetSettle`) is a network change; a wall-clock jump larger
than the poll plus 15 s (`WakeSlack`) is a wake. At most one signal in 10 s
(`NetSignalFloor`) reaches `Scheduler.NetChanged`. For each peer whose
current back-off came from a transport failure (`node.TransportFailure`: a
refused or timed out dial, a failed handshake or a wrong key, not a pull
error, a refused address or the dial budget) it lowers the failure count to
at most 1 and sets the next attempt a second or less away, at most once per
peer in 30 s (`NetResetFloor`). The pull client closes its idle
connections on the signal so the next pull dials again. A signal inside a
floor waits for the floor to end and is not dropped. Contact from a member
(an authenticated pull served, or a net check that reaches it) after five
minutes of silence from it allows one try at once and keeps the failure
count, so a peer that contacts us but cannot be dialled is dialled at the
ordinary rate; a net check that reaches an address also promotes it ahead of
one that did not answer. A deadline further away than its own length plus
the wake slack counts as expired, so setting the clock back cannot freeze a
peer. A peer's last address is never dropped for failing, and the HTTP/2 ping
that notices a dead connection now takes 15 s, not 45 s.

Only errors the pull client marks as dial, handshake, timeout or connection
failures count as transport failures (`node.TransportError`); a refused
address, the dial budget, no usable address and a malformed 200 body do not.
The scheduler counts network changes, and a transport failure from a pull
that began before the latest change is handled by the reset rule, not by a
fresh back-off. The reset floor is kept per machine and resets every room
state of that machine together; a negative elapsed time (clock set back)
counts as passed; contact and reset records expire with their window and are
dropped for machines that left. The watcher keeps the last route result per
probed address, probed in address order: a change in an address present in
both samples is a signal, a new address is a baseline and one that vanished is
ignored, so a member's changed advertisement alone changes nothing while a
peer that becomes reachable does. A room whose failing pull began before a
change takes the reset its machine's other room already got from that change,
once, without moving the floor's stamp. A refused redirect and an error status
whose body breaks are not transport failures (the status and Retry-After are
kept). The pull client tracks clients retired on a signal while a pull still
uses them and closes their idle connections when that pull returns. The watcher
checks for a wake at every sample, bounds settling to five rounds and sends a
pending signal whatever the debounce is doing. Back-off deadlines are
compared by wall time so time spent suspended counts. The constants are
fields of `node.SchedOpts`; there is no config key and no wire change.

What it never does. It selects no route or interface, binds to none and does
not try to get around a VPN: it only dials again, by the same rules, when the
operating system says the network is different. 403, 413, 429 and 503
answers, Retry-After waits, spin back-offs, refused addresses and the dial
budgets keep their timing. A peer that stays unreachable behind a full-tunnel
VPN costs one failed dial in 30 s. A second advertised address (an overlay)
is how a path stays open meanwhile (recipes/overlay-network.md).

Revisit when: per-connection local address tracking is needed to end a pull
in flight sooner; the floors prove
too short or too long; or a platform notification API is worth its
dependency.

<a id="d172"></a>

## D172. A one-shot settled wait whose burst was read meanwhile exits 0 (2026-12-20)

D160 said that when the final read of `wait --settle` is empty nothing is
printed. A one-shot wait then ended as "no new unread messages" with exit 3,
the code for a timeout, although mail had arrived and the same agent (or
another wait) took it during the window. That sent callers back to waiting.

- A one-shot wait with an empty final read prints that mail arrived and none
  is unread now, and exits 0. `--json` prints
  `{"unread":0,"newest":null,"already_read":true}`. With `--print` it prints
  what an unmarked read of the same filters shows (mail only reported by
  another wait is still listed), in text or `--json`.
- `--watch` still re-arms silently; nothing new to report is not an event.
- Exit 3 now means only that no mail came.

**Revisit if** callers need to tell "read" from "reported by another wait".

<a id="d171"></a>

## D171. `config.json` rejects unknown keys and `secrets` is a bool (2026-12-20)

`secrets` was a three-state string with a raw-JSON null probe, and unknown
keys were found by reflection and turned into warnings in the log and in
`status`. Now `secrets` is `true` or `false` (absent is `false`), and the file
is decoded with `DisallowUnknownFields`, so a key a2p2 does not read (the
retired `listen` among them) stops the daemon and `a2p2 net on` with the
error naming it and the fix, for example `config.json: "secrets" must be true
or false (found "on"; change it to true)` or `config.json: "listen" is no
longer used; remove it`. Every command that connects through `daemon.Connect` checks the
file first (direct socket callers such as hooks do not), so `status`, the service log and `a2p2 daemon` show the same text. `ConfigWarnings` and the status warning lines are
gone. Amends D92 (warn) and D169 (`"on"`); a2p2 has two users and no
compatibility is kept (D106), so an old `"secrets": "on"` is an error to fix
by editing the file.

Revisit when: the file gains keys that outlive versions of the daemon.

<a id="d170"></a>

## D170. `a2p2 search` removed; `a2p2 history TEXT` is the one search (2026-12-20)

`a2p2 search TEXT` was an alias of `a2p2 history TEXT`: both sent the same
`history` call with the same `Match` field. Two names for one read cost help
text, docs and tests, and a reader had to learn they were the same. The command
is removed with no deprecation, since a2p2 has two users (D106). The local
API and MCP tools are unchanged; nothing in the daemon or the shim used it.

Revisit when: a search that differs from history (ranking, body-only, regular
expressions) is wanted.
<a id="d168"></a>

## D168. Message text that looks like a secret is refused unless allowed (2026-12-19)

Files have been screened for secrets since D102 and D154; the text of a
message never was, so an agent could paste a key into a message and have it
signed and copied to every machine in the room. The design of a secret
exchange asked for this loophole to be closed first.

- **Rule.** `Surface.Send` (a new message, a reply and a replace) and
  `Surface.SendFiles` refuse text, or any choice, for which `looksSecretText`
  is true, before anything is resolved, staged or signed. The code is
  `secret_in_plaintext` (not retryable). The sentence never repeats any part
  of the text.
- **Patterns, narrower than the file scanner.** The token shapes of
  `secretTokens` (prefix at a word boundary plus a minimum run of the right
  characters; now also `AGE-SECRET-KEY-1`, and the underscore Stripe keys
  `sk_live_`, `sk_test_`, `rk_live_`, which the file scanner also gains); a
  `-----BEGIN ... PRIVATE KEY-----` (or `PRIVATE KEY BLOCK-----`) line
  followed, before any `-----END`, by a line of at least 40 base64
  characters, on a later line or after the header on the same line, with a
  JSON-escaped `\n` read as a line break; an `a2p2 identity v` line followed by a line of at least 64 hex
  characters. A header alone, a bare prefix such as `ghp_` or `AKIA...`, and
  the words `a2p2 identity v1` in prose do not match, because prose that
  discusses keys is common and a refusal that cries wolf teaches agents to
  override. The file scanner keeps its broader rules.
- **Override.** `--allow-secret` on `a2p2 send` and `a2p2 reply`, and
  `allow_secret` on the MCP `send` tool and the local API `send` call. The
  MCP `reply` tool has no such field, to keep the tool definitions within
  their budget: an agent answers through `send` with `reply_to` instead. The web compose box is screened the same way and has no
  override: a person can rephrase.
- **Not done.** No person approval of text. An agent can pass `allow_secret`:
  this guards against accidents, not intent.

Revisit when: false positives appear in real use, or a way to hand a person a
secret out of band exists.

<a id="d167"></a>

## D167. A new room starts `addressed` for grandfathered labels (2026-12-19)

Amends D165. D165 left labels registered before it with no default row, so
they fall back to `all` and every room this machine later created or joined
woke them for every room-wide post.

- **Rule.** In the transaction that first inserts a room row, or re-creates
  one this machine had left (`createLogRoom`, used by creating a room and by
  joining through an invite), the store inserts `(label, room, 'addressed')`
  into `levels` for every registered label that has no default row
  (`room = ''`) and is not the person (`human`, any case). It is
  `INSERT OR IGNORE`, so an existing per-room row is never overwritten. Leaving
  a room deletes its level rows, so a rejoin writes them again.
- **Untouched.** Labels with a default row keep what that row says, the person
  stays `all`, rooms held before keep `all` for grandfathered labels, and
  labels registered later are covered by D165.
- **Overriding.** `a2p2 level --as L --room R all` still sets the room to `all`
  (the row is deleted, which falls back to `all`). An unscoped
  `a2p2 level --as L all` now stores an explicit `(L, '', 'all')` default row
  instead of deleting the default, so the choice survives later rooms. A
  default row of `all` is otherwise equivalent to none.
- **Upgrade.** Before this, an unscoped `a2p2 level --as L all` deleted the
  default row, so a label that had chosen `all` looks grandfathered. It must
  run `a2p2 level --as L all` once after upgrading to keep `all` in new rooms.
- **No schema change.** The existing `levels` table is used.

Revisit when: grandfathered labels are migrated in bulk, which would make this
rule unnecessary.

<a id="d166"></a>

## D166. Watchers outlive daemon outages, the default wait is 7 days, the hook names a missing listener (2026-12-19)

Reverses the two-minute give-up of `--watch` in D160. A listener that exits 2
after a daemon restart or a load spike longer than two minutes is the least
reliable form of the command, and nothing re-arms it: agents then miss mail
while the status says nothing is listening.

- **Watch retries until stopped.** Both `wait --watch` forms (printing lines,
  and `--notify-to`) retry a daemon that is down or whose version cannot be
  probed, with pauses of `waitRetry` (2 s) doubling to `waitRetryCap` (30 s).
  One stderr line says the daemon went away and one that it is back. Exit 7
  (another build came back) and exit 2 (usage or refused request) are
  unchanged; SIGHUP and interrupt still end it with 0. The adapter's
  version verification no longer has its own bound for the same reason. Kept:
  `waitRetryFor` (two minutes) still bounds the first calls of a filtered
  `inbox --peek --wait`, which is a different command with a human behind it.
- **Default `--wait` is 604800 s** (`inboxWaitMax`), so a one-shot rarely
  ends in exit 3 and the docs teach one command with no timeout branch.
- **Hook notice.** `unread` answers `no_listener: true` when `count` is above 0
  and the daemon has no open wait for the label (the board of D157). The hook
  then appends "No listener is open: run a2p2 wait --as LABEL in the
  background." The field is additive and ignored by older daemons, so it needs
  no feature flag (D163 only covers calls a client cannot do without). The hook
  makes no extra call.

Not done: a supervisor subcommand, a "last listened" timestamp, and counting
only marked waits as listening. Revisit when: lapses are still common after
this, or the listening flag misleads because of short `wait_seconds` calls.

<a id="d164"></a>

## D164. Repeatable `--room` (`rooms` / `inbox_rooms`) on `inbox` and `wait` (2026-12-18)

A caller watching a subset of rooms previously had to omit `--room` (watching
every room) or run one watcher process per room.

- **Local API and feature gate.** `InboxReq` keeps `room` for single-room calls
  and adds `rooms` (`[]string`, routed to `inbox_wait`) when more than one room
  is selected, gated by daemon feature `inbox_rooms` (D163) and guarded by
  `versionGuard` during long waits so an older replacement daemon can never
  silently widen the scope and mark outside mail seen.
- **Bounds and exclusions.** Selectors are deduplicated before resolution and
  capped at 64 rooms (`MaxInboxRooms`). Multiple rooms cannot be combined with
  `--level` or `--thread`, and `inbox --max-bytes N` applies one shared budget
  across the selected rooms in global oldest-first order (with a text-mode
  truncation notice pointing to `a2p2 inbox --thread` when `text_cut > 0`).
- **Watcher output.** `wait --watch --json` prints collision-safe display IDs
  (`shownIDOf`: 12 hex characters normally, full 64 hex when prefixes collide),
  matching `inbox`, `reply` and `seen`.

Revisit when: MCP `inbox` also needs multi-room selection, or a team needs more
than 64 selected rooms in one waiter.
<a id="d165"></a>

## D165. New agent labels default to `addressed` and `a2p2 level` sets level without reading (2026-12-18)

Measured room traffic showed most registered agent labels reading every
room-wide post despite being named in under a fifth of them, wasting context
and waking idle agents.

- **Default level.** A newly registered non-person label starts at level
  `addressed` in every current and future room (recorded as a per-agent default
  row `room = ''` in the existing `levels` table, with no schema bump). The
  person (`human`) keeps level `all`, and previously registered labels keep
  their existing grandfathered levels.
- **Changing without reading.** `a2p2 level --as LABEL [--room R] [addressed|all|none]`
  reads or sets the agent's level over the existing `level` local API call
  without reading messages or marking anything seen. Setting a level without
  `--room` selects all held rooms, builds their skip plans, and updates the
  agent's future-room default in one SQLite transaction. The daemon advertises
  feature `default_level` (D163), and unscoped `a2p2 level` refuses older
  daemons without it instead of silently leaving future rooms at `all`.
- **Visibility.** MCP `whoami` and empty `inbox` results tell the agent its
  current non-`all` levels and how to switch to `all`, so a new agent is never
  silently deaf to room-wide posts it expects. Repeated identical empty polls
  stay compact (`{"messages":[]}`).

Revisit when: a multi-room team needs a distinct default on cross-machine rooms
(for example `none` until opted in) or a bulk migration command for older homes.

<a id="d163"></a>

## D163. The CLI and shim stop working around older daemons (2026-12-18)

Supersedes the fallback parts of D134, D135 and D137. D106 already gave up
older versions, yet the clients still carried code for them: a `status` probe
before and after every outage, a client-side sleep for a daemon without
`group_wake`, a rebuild of `identity` from three other calls, and notes and
reply-shape checks that guessed at a daemon's age.

- **One check.** A client that needs a feature checks for that one with
  `localapi.RequireFeatures`. A missing one is one refusal, code
  `version_mismatch`, naming the feature and saying to run `a2p2 stop`.
  `register` always returns the feature list, so there is no second request.
- **No silent fallback.** No client reads another way when a feature is
  missing. In particular `--settle` needs `inbox_snapshot` and makes no read
  at all without it, so its snapshot read can never become an ordinary inbox
  read that records messages as shown.
- **Unknown calls.** The client turns a 404 "no such local API call" into the
  same restart refusal.
- **Kept.** The daemon still advertises its features. The `inbox`,
  `inbox_wait` and `inbox_mark` routes stay apart: the shim does not check
  features, and an older daemon answers 404 on `inbox_wait` instead of
  ignoring filters and marking mail seen. The wait's version guard and exit 7
  are unchanged.

**Revisit if** the machines of a room can no longer be updated together.

<a id="d162"></a>

## D162. First-class `a2p2 reply` CLI verb and anonymous `history`/`search` reads (2026-12-18)

What it does. Adds `a2p2 reply [--to AGENT]... [--file PATH]... [--client-ref KEY] ID TEXT`
on the command line so CLI users and scripts have the same one-step reply flow
as the MCP `reply` tool: it posts with `Thread: true` (resolving the room from
`ID`, addressing the author and thread posters by full `label@machine` ID
including remote peers, or honoring `--to` overrides) and follows up with
`ack` on the original message, reporting the handled status without failing if
the original is an unaddressed room post. Zero daemon, node, store, or wire
changes were required.

Separately, `a2p2 history` and `a2p2 search` without `--as`, `--person`, or
`--skipped` now pass an empty `Agent` to the daemon instead of registering the
caller's shell directory as a new agent label (`claude-<dir>`, `codex-<dir>`),
preventing read-only CLI lookups from polluting the local agent roster.

Why. Real-world team usage hit two sharp CLI paper cuts: (1) agents and scripts
using the CLI repeatedly tried `a2p2 reply ID TEXT` (matching MCP `reply`) or
forgot the second `a2p2 ack ID` step after `a2p2 send --reply-to`, and
(2) running `a2p2 search` or `a2p2 history` inside an agent's shell silently
registered dozens of one-off labels in SQLite even though `Surface.History`
already supported anonymous reads.

Revisit when: `reply` needs flags beyond `--to`, `--file`, and `--client-ref`,
or an anonymous `history`/`search` reader needs automatic `shown` tracking for
a subsequent `fetch` without passing `--as`.
<a id="d161"></a>
## D161. `a2p2 seen KEY@VERSION...` confirms what a peek showed

*2026-12-18 · status: current*

A script that read with `a2p2 inbox --peek`, showed the text to a person or
a model and then confirmed had no way to confirm from the shell: the MCP
`seen` token lives in the shim's memory, and the plain `inbox` marks entries
seen when it prints them. A script whose printed output was dropped therefore
lost the mail (it was marked seen before anyone saw it) or, to be safe, never
confirmed it.

What it does. `a2p2 seen [--as LABEL] KEY@VERSION...` sends the `seen`
request with those entries, the key and version that `inbox --peek` printed
(JSON fields, or the command its text output prints on stderr), through the
same `Seen` the MCP token uses. Only the version the caller was shown is
confirmed: a first review found that confirming by ID alone could mark a
newer, unshown edit read when another peek had replaced the receipt, so a
bare ID is refused. An entry that is not what was shown is reported `not
confirmed` and left unread, and the command exits 1; an answer without one
result per entry exits nonzero. No new table, token store or wire change.

Revisit when: scripts need to confirm a page as a whole (a token).
<a id="d160"></a>
## D160. Wait that wakes once per burst, prints, and outlives a restart

*2026-12-18 · status: current (extends [D118](#d118), [D120](#d120))*

A field report of 2026-12-18 said that every wake costs a model turn, an
inbox read and a re-arm. Bursts cause many wakes; a one-shot wait re-armed in
a script can end silently and leave a session without a waiter for hours;
and a daemon restart ended about a dozen waits at once. Claude Code's Monitor
tool wakes the session once per stdout line of a command that keeps running,
which the one-shot `a2p2 wait` could not use (`--watch` needed an adapter).

Changes to `a2p2 wait`, all on the CLI side except `not_first`, `snapshot` and the optional `oldest`:

- `--print` prints the unread messages as `inbox --peek` does (honoring
  `--json`, `--room`, `--from`, `--first`, `--not-first`) with the same
  versioned `a2p2 seen` command on stderr. It marks nothing seen. The wait mark is committed
  as for any wait, so a re-armed wait does not report the same mail again.
- `--settle S` (0 to 300): after the first mail the CLI holds that report
  uncommitted and peeks about every min(1 s, S/4) with a `snapshot` read
  (feature `inbox_snapshot`: an unread listing that records no shown receipt,
  because an ordinary inbox read does, and the sender could then withdraw text
  the reader never saw; refused with wait_mark, level, thread and budgets), building a digest of the unread `key@version` pairs. It stops
  when the digest has been unchanged for S seconds, or 100 ms before the
  round's deadline, so mail arriving in the last moments joins the burst. The
  digest is the whole unread set, so an older message that arrives late counts
  too, and mail confirmed meanwhile changes it. One more plain marked read then
  gives count, newest and oldest; if it is empty nothing is printed, and its
  report is committed only after the line is written (D118): a failed write
  or a kill leaves the burst to the next wait. A stalled peek is abandoned at
  the round deadline less 100 ms and the final read still runs; a one-shot wait
  retries a failed peek within the round. Known limit: the digest covers the
  first 200 entries, so an edit beyond that page is seen only by the final
  read, which costs at most one extra wake for a backlog over 200. The final read ends at the round deadline; when settling starts at or after it, the read may overrun by at most 500 ms rather than end a one-shot wait with mail in hand.
- The wake line and `--json` carry the age of the oldest unreported matching
  message (`oldest 2d 3h`), from the new optional `oldest` field of the
  `inbox_mark` answer (creation time of the oldest counted message).
- `--watch` without `--notify-to` never exits on mail: one line per mail or
  settled burst on stdout, with `--json` `{id, room, from, first_line, count,
  oldest}`; a timed-out round re-arms silently. A closed stdout ends it with
  exit 1. `--notify-to --watch` is unchanged.
- `--not-first WORD` on `wait` and `inbox` (wire field `not_first`, feature
  `inbox_not_first`): the reverse of `--first`, same matching. Excluded mail
  stays unread and never wakes. It is part of the wait-mark key.
- Reconnection: a one-shot wait already reconnected until its deadline. A
  `--watch` wait now reconnects for at most two minutes (`waitRetryFor`,
  counted across quiet rounds) and then exits 2, so a supervisor sees a dead daemon. A failed version probe is
  such an outage too (an `unavailable` error that keeps its cause). The clock starts at the
  first failed daemon call and clears when a round succeeds; an output error
  exits 1 at once; once a version is known, a failed version probe blocks
  further reads. After a reconnect the CLI
  compares the daemon's `/version` (build and API prefix) with the one it
  first saw, in every wait mode including `--notify` and `--notify-to`. A change ends the wait with exit 7 and "the daemon was upgraded;
  re-run with the new binary".

Exit codes of `wait`: 0 mail, 1 failure, 2 usage error or daemon away, 3
timeout (one-shot only), 7 the daemon was upgraded. 7 is new and is chosen to
stay clear of the daemon's schema codes 4 and 5 and the 6 used for a send that is too long.

Not done: a daemon-side settle (`group_ms` serves the adapter signal only), a
Claude-specific mode, and automatic restart of a stopped daemon by a waiting
command. Revisit when: Monitor-driven sessions show that a settle default
helps; or `a2p2 seen` gains tokens that `--print` should print instead of IDs.

<a id="d173"></a>
## D173. Remote `send` without `--room` auto-resolves a unique shared room (2026-12-21)

When an agent or person runs `a2p2 send --to label@MACHINE ...` (or with
`--file`) and forgets `--room`, `Surface.sendRoom` previously defaulted
unconditionally to the local room and failed with `names no machine of this
room`, even when only one shared room held that remote machine.

When `room`, `replaces` and `reply_to` are all empty, a keyed retry
(`client_ref`) first checks the stored `client_refs` room so a lost response
followed by a membership or room-set change recovers the original send cleanly.
Otherwise validate recipient count bounds first (`maxGivenTo`, with `core.MaxTo`
enforced after full-ID deduplication), then inspect `to` for qualified
`label@prefix` targets (`len(prefix) >= 8`) whose prefix does not match this
machine's ID. If none are remote, keep the local-room default. Otherwise verify
each remote prefix matches at most one distinct machine ID across all held
rooms (refusing an ambiguous prefix across rooms rather than routing into one
room silently), pin those resolved full 64-hex machine IDs into recipient
membership checks for both `Send` and `SendFiles` so a concurrent membership
swap cannot retarget the send, and scan non-local rooms for rooms whose members
hold every resolved remote machine:

- Exactly one shared room matches: send in that room and echo `in room <label>`
  on CLI stderr (`SendFilesResp` gains `room_label` alongside `SendResp`).
- More than one shared room matches: refuse with a `UserError` listing the
  candidate room labels and IDs and asking for `--room ROOM`.
- Zero shared rooms match: refuse with `noMachine` noting that no shared room
  holds that machine.

Zero wire or schema changes; works identically for text sends, file sends, CLI
and MCP. Revisit if a future room-preference setting should break ties.

<a id="d174"></a>
## D174. `inbox --thread` accepts `--max-bytes` for budgeted thread paging (2026-12-21)

`Surface.ViewPage` already implemented byte-budgeted forward thread pagination
for MCP, but `a2p2 inbox --thread ID --max-bytes N` was rejected on the CLI and
`localapi.ThreadReq` lacked a `max_bytes` field.

Add optional `max_bytes` to `localapi.ThreadReq`, optional `more` to
`localapi.Entries`, and feature `thread_max_bytes` to daemon capabilities. The
`thread` local API handler requires a nonblank `id`, and when `max_bytes` is
non-zero delegates to `Surface.ViewPage` using the existing `threadPage` fitter
and returns `more: true` when later messages remain. The CLI allows
`--max-bytes` with `--thread` (while still rejecting `--max-bytes` with
`--levels` or `--thread --wait`), checks `thread_max_bytes` before calling an
older daemon so it never falls through to an unbounded read, and prints a
continuation hint carrying the caller's identity
`(more in thread: run a2p2 inbox --as LABEL|--person --thread <ID> --after <lastID> --max-bytes <N>)`
when `more` is set.

Zero schema or wire changes. Revisit if `inbox --thread --wait` also needs a
byte cap.

<a id="d175"></a>
## D175. Guard unscoped level writes with `--all-rooms`, accept `--all-rooms` on `inbox`/`wait`, and tag multi-room output with `[room:NAME]` (2026-12-21)

Three recurring multi-room CLI paper cuts:

1. Calling `a2p2 level --as LABEL <lvl>` or `a2p2 inbox --as LABEL --level <lvl>`
   without `--room` silently mutated every room and the default level for future
   rooms. Both commands now require either `--room ROOM` or explicit
   `--all-rooms` when setting a level (refusing `--room` and `--all-rooms`
   together, requiring daemon feature `default_level` for `--all-rooms`, and
   echoing changed rooms and the new-room default clearly). Reading levels
   without `--room` stays unchanged.
2. `--room` stays strictly literal so a room named `all` can be addressed
   directly without hijacking it. `inbox` and `wait` instead accept explicit
   `--all-rooms` (equivalent to omitting `--room`, refused together with
   `--room`).
3. Multi-room CLI output (`inbox`, `wait --print`, multi-room `history TEXT`
   and `history --skipped`) did not show which room each message belonged to.
   `printEntry` now appends `[room:<escaped RoomLabel>]` when reading across all
   rooms or multiple `--room` selectors.

Revisit if MCP `inbox` should also adopt an explicit `all_rooms` guard for
unscoped level writes.

<a id="d176"></a>
## D176. `wait` wake lines include a UTC timestamp and stale-notice reminder (2026-12-21)

Background `a2p2 wait` notifications can be delivered to an agent turn after
the agent already read and confirmed the messages in another turn, causing
confusion when the subsequent inbox read is empty.

`wakeLine` now accepts the current time and formats the wake line with a UTC
clock timestamp (`at HH:MM:SSZ`) and a trailing reminder `(if your inbox is
empty, this notice is stale)`. Zero wire, schema or JSON shape changes.

<a id="d177"></a>
## D177. `a2p2 hook` honors `--as` and resolves CLI-registered `--as` agents (2026-12-21)

Three interacting bugs prevented `UserPromptSubmit` hooks from notifying agents
that operate via CLI `--as LABEL` identities: `cmd/a2p2` ignored `--as` when
invoking `harness.Hook`; `harness.Hook` read only `A2P2_NAME`; and
`Surface.AgentFor` queried only `AgentForHook`, which filters `cwd <> ''` and
therefore never matched pure CLI registrations (`harness = "cli"`, `cwd = ""`).

Add `harness.HookWith` accepting an explicit label (preferring `--as` over
`A2P2_NAME`) and wire `*c.as` from `cmd/a2p2/main.go`. In `Surface.AgentFor`,
when an explicit label is supplied and `AgentForHook` finds no harness-scoped
route, fall back to `AgentByID` only when the agent has `Harness == "cli"` and
`Cwd == ""`. Harness-registered agents in other directories remain isolated.

<a id="d178"></a>
## D178. `a2p2 room list ROOM` populates and renders the room agent roster (2026-12-21)

`localapi.Room` already carried an `agents` field (`[]Writer`), and `status`
populated it with known writers and their listening state, but `room/list` left
`Room.Agents` empty and `a2p2 room list ROOM` printed only member machines.

Add `Surface.RoomWriters`, populate `Room.Agents` in the `room/list` local API
handler when a specific room is requested (fixing the early error check on
`SharedIDs` at the same time and avoiding extra writer queries on unscoped
`room list`), and render an `agents` section in `a2p2 room list ROOM` showing
each known agent, last-seen time, and whether it is listening. Zero wire or
schema changes.

<a id="d181"></a>
## D181. An agent's CLI inbox is paged as printed, and only what it printed is marked seen (2026-12-21)

`a2p2 inbox` in an agent's shell printed every unread message and marked all
of them seen. 50 messages of 2 KB came to 105 KB, of which a harness shows
the agent a part, so the rest was lost without a sign.

When the reader is an agent and `--max-bytes` is not given, `inbox` and
`wait --print` ask for a page of 18,000 bytes, or 9,500 under Antigravity,
which moves a larger result to a file. `--max-bytes 0` still means no limit,
and the person's inbox keeps none. A new `as_sent` field of the local
`inbox` request makes the daemon size the page as the CLI prints it: hidden
characters written out and body lines indented. Antigravity's MCP results get
the same 9,500 cap. `ANTIGRAVITY_AGENT` and `HERMES_SESSION_ID` now mark an
agent's shell, so such a shell no longer acts as the person. An empty inbox
of an agent names the rooms whose reading level can leave mail out.

Accepted: a daemon from before this change ignores `as_sent` until it is
restarted, as every upgrade asks; a wait of over 120 s that also sets a level
adds its list of rooms after the page is sized; and an entry whose fields
other than its text pass the cap still comes alone, over it.

Revisit if a harness changes how much of a command's output it shows.

<a id="d182"></a>
## D182. A bare name known only on another machine is refused with the ids to use (2026-12-21)

`a2p2 send --to planner` without a room went to the local room. When
`planner` worked on another machine of a shared room, the message was held
here for an agent that never comes, and the sender was told it was queued.

Such a send is now refused, and nothing is sent, when no agent of that name is
registered on this machine and one has written in a shared room from another
machine that is a member now. The error gives each `label@machine` with its
rooms, and `--room local` to leave the message here as before. A send that
names a room, a reply, a replacement and a retry of a sent `client_ref` are
unchanged, and a name known nowhere is still held (D73). This amends D108 and
D173.

a2p2 does not pick the room by itself, because a wrong guess would send text
to another machine.

A machine id shorter than 8 characters is refused with that minimum and, when
one machine matches, its id. The alert for a file send that waits for a person
names the agent, the files and the room; it named an empty machine before.

Accepted: the lookup reads the records of the shared rooms without an index of
its own, and runs only for a bare name that is not registered here.

<a id="d183"></a>
## D183. An idle wait scans once, secrets are screened in one pass, and Claude Code is unregistered from user scope only (2026-12-21)

A wait on a thread, or with a message still being fetched, read all unread
mail again every second. It now sleeps until the inbox version moves, a text
expires or a waiter is woken, like every other wait. Accepted: when a newer
reply of the thread has no text yet, is one the inbox scan skips, and expires
during the wait, the wait ends at its deadline (at most 120 s) instead of at
once. It still reports `thread_new`.

Screening an attachment for secrets searched it once for each pattern. It now
makes one pass and looks up the first two bytes in a table: 65 to about 2,170
MB/s on random data, 124 to 1,510 on source text, and 385 to 130 on input made
to match the table all the time. Letters are folded in ASCII only, so a key
header written with the Kelvin sign or a dotted capital I no longer counts.

`install` and `uninstall` ran `claude mcp remove a2p2`, which could remove a
project's own entry. They now pass `--scope user`, where `install` puts it.

The design notes record two limits kept for now: other sends wait while a
file is staged, and the store has one database connection on purpose.

<a id="d180"></a>
## D180. Advertised addresses are computed lazily and ranked, joins race in a stagger, and failed listeners retry (2026-12-21)

Advertised addresses are computed when they are needed (with a short cache
that a network change expires) and ordered by how likely another machine can
use them: the kernel's own source address, overlay interfaces, others, then
container and virtual bridges. Within a rank, IPv4 and IPv6 alternate with
global IPv6 before unique-local. Eight are sent and `net check` names the
rest.

A join dials the addresses in a staggered 250 ms race, sends its request only
to a machine that proved the expected key, drops a winner whose request fails
to race the rest within the same 15 s, returns `wrong_key` only if no address
proved the expected key and at least one proved another, and remembers the
winning address per address list so preview, accept and polls dial once.
Resuming accepted joins continues past a per-join error and collects errors
with `errors.Join`.

A listener that cannot bind or stops with an error is tried again for as long
as networking is on (5 s doubling to 60 s, and at once on a network change;
at least 5 s between restarts), stopping advertisement of the dead port until
the restart succeeds. Local response writes are bounded by a one-second write
deadline when the daemon stops so a stalled reader cannot hold shutdown open.

Rejected: listening for kernel network events (the 5-second look is enough),
leaving addresses out by interface name (a bridge can be the right one), and
racing the pull dialer (it already remembers what worked).

<a id="d184"></a>
## D184. The page reuses the last walk of the person's unread mail for up to 15 seconds, and its tab title counts what waits for them (2026-12-22)

The page asks for its state every 2 seconds and `alerts --wait` looks every
second, and each look walked all of the person's unread mail: with 500 unread
messages, 8.9 of the 11.9 ms of a look. Both now keep the last walk and use it
again until the person's inbox version moves, any room wakes, a text expires
or 15 seconds have passed. Requests, alerts, status and sent files are still
read each time. The page and each `alerts --wait` call keep their own. Mail
between agents also ends the reuse, so a busy machine gains less.

A hidden tab did not poll, so a question gave no sign. It now reads the state
about every 15 seconds, draws nothing, and shows in its title how many open
questions and requests wait for the person, never unread mail.

Rejected: a memo that lists every cause of a change exactly (more to get
wrong than the 15 seconds are worth) and server-sent events (the poll is
enough). Browser notifications are left to the owner.

<a id="d185"></a>
## D185. Sidebar rooms sort by activity with local hiding, human-attention badges and fuzzy active-only composer mentions (2026-12-22)

Active rooms fell below older ones in the sidebar, ordinary agent chatter gave
rooms noisy unread badges, and `@` completion only matched prefixes and listed
stale agents. `PageStatus` now returns each held room's newest message time
(`room_activity`, one index lookup per room), and `PageInbox` counts unread
standalone `@human` mentions per room (`human_mentions`, without changing
receipt semantics). The sidebar sorts rooms by activity, stores hidden room
IDs locally in `localStorage` (`a2p2.hiddenRooms`), scopes room badges strictly
to pending questions, file requests, replies to the person and `@human`
mentions, and auto-restores hidden rooms on any attention item or failed send.
Ordinary unread counts and bulk mark-read move under a Read tools disclosure,
and composer `@` completion ranks exact, prefix, substring and ordered
subsequence matches by room recency while excluding inactive agents. Inactive
is the rule of D187: `/api/state` gives the page its window (`idle_after_s`,
from `node.IdleAfter`), so the sidebar, `@` completion and the lists agree.

Rejected: storing hidden rooms in the daemon database (room hiding is a local
view preference) and adding `@human` mentions to the receipt/question pipeline
(they are a sidebar attention cue only).

<a id="d186"></a>
## D186. Views have a default budget, and a thread view keeps both ends (amends D119, D174) (2026-12-21)

Unlimited views filled an agent's context (133 KB for 61 messages), and
forward paging showed only the oldest part.

Recent, skipped and thread views now default to the unread page's budget,
which never refuses. A thread gives its first message and the newest replies,
and `after` with `before` reads the middle. Adds `before`, `soft`, `ends`,
`gap`, `--before` and feature `thread_ends`; no schema or wire change.

Revisit if agents need the middle more often than the ends.

<a id="d187"></a>
## D187. Lists show active agents (amends D96, D178) (2026-12-21)

Agents and people were offered names that would not answer.

`node.AgentActive` is the one rule (open wait, or used or wrote within
`IdleAfter`, 3 days), and the person is always listed. A list with a limit
keeps the listening agents first. Lists count what they
leave out; JSON listings keep everything and mark it. Nothing is deleted or
refused.

Rejected: pruning agents, and a configurable window. Also rejected: naming
left-out agents with waiting mail, which cost a scan of the history on every
list, while a send to an inactive agent already says it is idle.

<a id="d188"></a>
## D188. Heavy targets take turns on `~/.heavy.lock` through `scripts/heavy.py` (builds on D39) (2026-12-21)

Heavy test runs of several worktrees and repositories on one machine slowed
each other, and taking turns by messages in a room cost posts and was easy to
get wrong.

`check`, `check-linux`, `prerelease`, `chaos`, `bench-local` and `bench-net`
run through `scripts/heavy.py`, which holds an exclusive `flock` on
`~/.heavy.lock` for the run. It is opt-in: the file must exist, so a
contributor's machine behaves as before. `HEAVY_LOCK` names another file or,
empty, turns the lock off. Python 3 is already needed by `make check`. The
recipe is `recipes/one-at-a-time.md`.

Revisit if a machine needs more than one heavy run at a time.

<a id="d189"></a>
## D189. A settled wait whose mail was read meanwhile keeps waiting (supersedes D172 in part) (2026-12-21)

`a2p2 wait --settle 20` was started while mail was unread, the agent read and
confirmed it during the settle time, and the wait then ended with "mail
arrived ... none of it is unread now" and exit 0. The agent spent a turn on
nothing. D172 had chosen that over exit 3, which wrongly said that no mail
came and sent callers back to waiting. Waiting on does what those callers did,
without the turn.

A wait whose final read is empty now waits for new mail within the same
`--wait`, and ends with exit 3 at its deadline like any wait. The
`already_read` field is gone. Kept from D172: `--print` without `--watch`
prints mail that is still unread and was only reported, by another wait or a
hook, since somebody asked this wait for its text. It does so when any
message that arrived since the wait began, or the one that woke it, is still
unread: the wait lists the unread keys when it starts and compares after the
settle, so no local API field was needed. Mail already unread at the start
does not end the wait by itself.

Revisit if a caller needs to know that mail came and was taken elsewhere.

<a id="d190"></a>
## D190. Remove second ways to do one thing (supersedes D175 in part) (2026-12-21)

a2p2 has two users and keeps no compatibility for its own sake. Each thing
removed here had another way to do it or no user:

- `inbox --level`, `inbox --levels` and `--all-rooms` on `inbox` and `wait`.
  `a2p2 level` shows and sets levels, and without `--room` every room is
  read. The old flags exit 2 with a line that names what to run. The `level`
  field of the local `inbox` call stays: the MCP `inbox` uses it.
- `wait --notify`, which printed the fixed prompt on stdout. No call of
  about 1,230 logged used it. `--notify-to` runs a program with that prompt
  and stays, with its fields of the local API: a service uses it.
- The Docker network benchmark (`make bench-net`). No run was found in three
  weeks and no page quoted its numbers. `make bench-local` stays.

Kept from D175: a level is set only with `--room` or `--all-rooms` on
`a2p2 level`, and multi-room output is tagged `[room:NAME]`.

Revisit the benchmark if a question about throughput between machines comes
up that `make bench-local` cannot answer.

<a id="d191"></a>
## D191. Hooks are ours by file name and arguments, and an edit keeps everyone else's bytes (builds on D112) (2026-12-22)

`a2p2 install` run from a binary under another name wrote hooks that `doctor`
and `uninstall` could not recognise. Recognising a hook by its arguments alone
could take a person's own wrapper for ours, so `install claude`, `codex` and
`agy` refuse a program whose file isn't named `a2p2` and say to copy it. Hooks
written under another name before this have to be removed by hand.

D112 stopped writing the `Stop` hook, but only `uninstall` removed one that was
there. `install` does it now too, for the exact form a2p2 wrote.

Editing a hook file, `opencode.json` or the entry that `uninstall` puts back
sorted the keys and indented the whole document again. These are other
people's files, so an edit now rewrites only what it changes
(`internal/harness/jsonedit.go`). It compares the result with the wanted value
and falls back to the plain encoding if they differ.

Revisit if a harness gives plugins a place of their own for hooks.

<a id="d192"></a>
## D192. Signatures of peer data are checked before the rooms lock; the decision stays inside (2026-12-22)

One lock and one write transaction cover all rooms, and every signature of a
pull was checked inside them. A member that sent 512 records with bad
signatures held up a send in another room for 285 ms at the median instead
of 2.

`Exchange.check` parses and checks first, with a copy of the room's keys. The
locked pass gets every entry and record with its result, uses a result only for
the same key, and decides everything that depends on state as before. Entries
with a bad signature are passed on too: dropping them would change the key set
and with it the decision about others.

Rejected: a lock for each room, which touches every caller and the lock order;
and giving up on a batch after some bad signatures, which would refuse good
records of other authors that a relay sent along.

Revisit if waiting for the lock shows up again in a measurement.

<a id="d193"></a>
## D193. The full delivery model runs before a tag, and duplicates of other checks are gone (2026-12-22)

The race runs of the delivery model use smaller bounds, so nothing ran it at
full bounds before a release. `make prerelease` now has a step for it,
`make model`, without the race detector.

`make quick` did what `make fast` does, and `scripts/crypto-imports.sh` what
`internal/archtest` does. Both are removed.

Revisit if the step takes longer than the rest of the prerelease.

<a id="d194"></a>
## D194. A waiting read holds back up to 1.5 s for a pending file list (2026-12-22)

A message with files from another machine woke a waiting agent 35 to 65 ms
before its file list arrived, 6 times out of 6. The agent read "their list is
not here yet", the message counted as seen, and it had to look again.

The daemon's wait loop now holds back before anything is recorded as shown or
reported, until the list is stored or 1.5 s have passed (`FileListHold`), and
never past the caller's deadline. The limit counts once per message version,
kept in memory, and once per wait, so a list that never comes and a series of
such messages delay other mail by one limit at most.

Rejected: storing when a message arrived, a schema change for an effect of a
second; and retrying in the CLI and the MCP shim separately.

Revisit if lists of machines behind slow links often take longer.

<a id="d195"></a>
## D195. A `Stop` hook wakes an idle Claude Code session on addressed mail (amends D112) (2026-12-22)

An idle session noticed mail only while the agent kept `a2p2 wait` running in
the background and started it again after each wake. Agents forget that, and
mail then waits until somebody types. The owner decided that mail, also from
another computer, may start a turn, by default and with a way to turn it off.

`a2p2 install claude` adds a `Stop` hook, `a2p2 hook --harness claude --event
Wake`, with Claude Code's documented `asyncRewake`: it runs in the background
after a turn, waits for mail and exits 2 with the fixed `WakePrompt`, which
starts a turn. No text or name from a message reaches it.

- **Which mail.** What level `addressed` admits, also in a room at level
  `all`, and only what no inbox call has listed yet. Mail left unread wakes
  once. The hook commits its report before it wakes, so a report that another
  wait made first ends in no wake.
- **One wait per label.** The daemon grants a hook's wait only while nobody
  waits for the label, in one step, and ends it when an ordinary wait opens:
  the agent's own `a2p2 wait` goes first. The local API route is
  `inbox_wake`, which an older daemon refuses (D163).
- **It ends with the session.** The command starts with `exec`, so its parent is
  Claude Code and not a shell, and it ends when that parent is gone.
- **Only agents that use a2p2.** `a2p2 mcp` registers in every session. The
  daemon remembers, in memory, which labels made a request in their own name,
  and the hook waits only for those.
- **Only interactive sessions.** A waiting hook keeps `claude -p` from ending
  (seen with 2.1.355). The hook waits only if `CLAUDE_CODE_ENTRYPOINT` is
  `cli`. That variable is not documented; without it the hook does not wait.
- **The config key `wake`.** Absent: wake, except in a session that skips
  permission prompts (`permission_mode` is `bypassPermissions`), where nobody
  sees what a turn started by mail does. `"off"`: never. `"always"`: there too.
  A key is needed because only the person can decide this, for all sessions.

Rejected: posting to the session's socket from `a2p2 mcp`. It worked, but the
line it takes and its presence in an MCP server's environment are not
documented, a dropped line looks like a delivered one, the text reaches the
model as another session's request, and an MCP server is not told the
permission mode. Channels: a research preview that needs a development flag
and a confirmation at each start. Relying on the agent to restart a wait: that
is what failed.

Limits: a session that has not ended a turn yet does not wait. A daemon restart
clears what was reported and who used a2p2, so unread mail can wake once more,
and a session whose hook was not waiting then starts again after its agent's
next a2p2 call. Sessions with one label share one wait, and one of them wakes.
A session switched to skipping prompts while its hook waits can still be woken
once. If another wait opens, or another session reads the mail, in the moment
between the daemon's answer and the hook's report, the session is woken once too
often; no mail is lost. Agents that answer each other can keep waking each other.

Revisit if Claude Code documents a way for an MCP server to start a turn, if
another harness gets a hook like this, or if such loops cost real money.

<a id="d196"></a>
## D196. One rule for waits when the daemon goes away; tool calls start it (amends D99) (2026-12-22)

After `a2p2 stop` or an upgrade, open agent sessions got `unavailable` from
every tool call until somebody ran a command in a shell, and each kind of wait
had its own patience: two minutes, the whole wait, or none.

- **Tool calls.** The MCP server starts a missing daemon through the installed
  `a2p2`, as a command does, so the installed version runs and not the one the
  session began with. It never starts a version older than the one it last saw.
- **Waits.** `a2p2 wait` and `inbox --wait` go on when the same version comes back
  within 10 seconds. Otherwise they end with exit 7 and say to run the command
  again. A wait never starts a daemon, so `a2p2 stop` holds until somebody acts.
- `wait --watch` keeps D166: a supervisor would undo `a2p2 stop` otherwise.

Antigravity's hook is part of the same work. agy takes only a named hook,
`{"a2p2": {"PreInvocation": [...]}}`, and calls it before every model call, so
the notice speaks only when `invocationNum` is 0 or absent. `install` and `doctor`
name entries of others that make agy reject the file; they don't change them.

Rejected: letting waits start the daemon, for the reason above; a longer
patience, because an agent that isn't told keeps a wait that hears nothing.

<a id="d197"></a>
## D197. Status lists are short (amends D185, D187) (2026-12-22)

D187 kept every agent in `status --json`. With 245 labels that was 51 KB, and the
page asked for it every two seconds. `status`, its JSON and the page now list the
person and the agents active within `IdleAfter` (three days), with levels and
listeners for those only, and a count of the others. The same home gives 5 KB.

`status --all` lists every agent and `room list --json` every writer. Unread mail
doesn't keep an agent listed: old labels collect mail for ever. The page still
completes the name of an inactive agent on this machine once it is typed in full.
No config key, schema or wire change.

<a id="d198"></a>
## D198. What listens for an agent is shown, and a wake hook outlives the daemon (amends D195) (2026-12-22)

An agent without a listener looked like one that had nothing to do. The daemon now
keeps per label what listens (`wait`, `wait --watch`, the wake hook, an inbox wait),
since when, and how the last one ended. `status`, `whoami` and the hook notice use
the same words for it. It is kept in memory only: after a start the daemon says that
it has seen none, and since when it runs.

- **Who uses a2p2.** D195 kept this in memory, so a restart silenced every hook.
  An agent now counts as a user for three days after a call of its own. The stored
  activity time shows it, which registrations and the hook's calls no longer set;
  the lists use it too. There is no new column.
- **A daemon that is being replaced.** A hook that begins meanwhile waits up to 10
  seconds for it and never starts one.
- **Doctor** says for each installed harness whether mail wakes an idle agent. "No"
  is information with a next step, not a failure; a hook that runs a missing program
  is a failure.

Limit: a label is one mailbox with one waiting hook. If two sessions share a label,
mail wakes one of them, not always the one that used a2p2 last.

<a id="d199"></a>
## D199. An early answer that wants a file is no spin (2026-12-22)

A machine that can't dial the author of a file asks for it in the answer to the
author's waiting pull, at once. The author's scheduler took such answers for a peer
that spins and backed off, twice as long each time, up to five minutes.

An early answer that wants a file this machine wrote and can upload is no spin, at
most `WantTries` times per want and at least half of `WantRepeat` apart. A change of
the room ends a spin back-off, at the earliest 1 s after the spin. Rejected: never
counting an answer with wants, because a member could then make this machine send 930
requests a minute for ever.

<a id="d200"></a>
## D200. One rule says which agent a folder belongs to (2026-12-22)

Without `--as`, the CLI named the agent after the current folder, so `cd` changed
who the agent was, while hooks took the nearest registered folder above.

Both now use one rule, in the daemon: `--as`, `A2P2_NAME`, the nearest registered
folder of the same harness, never above the folder that holds `.git`, then a new
name after the project folder. A shell that finds several names in use there asks
for `--as`. `a2p2 mcp` still names itself after its own folder. Without the `.git`
boundary a new repository below `~/projects` would pass for the agent there.

<a id="d201"></a>
## D201. For an agent, a room-wide post is unread for three days, and counts say what is for it (2026-12-22)

Fresh sessions met dozens of old unread messages. Most use a label again: a new
session in the same folder finds what came since the last one, days ago.

For an agent, a post to the room that names nobody and answers nothing, `@everyone`
included, is unread for three days; after that it is only in `history`. Mail that names
the agent, replies, requests and notices about mail it has read never expire, and the
person keeps everything. Three days is `IdleAfter`, after which an agent no longer
counts as active: one number for "this session is over".

The days count from when the post was written, not from its arrival: otherwise a
join, a rejoin or a week offline would bring the whole backlog as unread. An author's
clock ahead lengthens them, by a day at most, since a record from further ahead is not
taken; a clock behind shortens them.

The agent's next plain inbox read says once "12 older room posts: see history",
for those it was never shown, and moves the cursor past them. Hooks, waits, `whoami` and previews
don't. The line is best effort: if something else moved the cursor first, such as a
confirmation of other mail, it is missing. Rejected: holding the cursor until it was
said, as a reader that never asks would walk more posts on every read. A
post shown in time can still be confirmed later.

Counts say how much is for the agent and how much to the room, and a room at
level `none` shows no zero. Rejected: hiding posts from before an agent's first
registration (on a real home it changed nothing, since labels are used again), and an
expiry for mail that names the agent.

<a id="d202"></a>
## D202. Short confirmations, and small signs of who is asked (2026-12-22)

Confirming 20 messages from a shell took 2,600 characters: two joined 64-character
IDs for each.

`seen` takes the 12-character ID that every other command takes, and `inbox --peek`
and `wait --print` print it. An ID alone means the message as first sent, so only an
edited message needs a version, short too. A message edited or withdrawn after it was
shown is confirmed as shown, and the change comes as a notice, a withdrawal also unconfirmed; before, the message
came a second time, or a withdrawal went unsaid (D3, D9). What the reader was not shown is still
refused, and a short form that fits two records is refused with the full ones.

Nor could an agent tell a question to it alone from one to many. An unread entry
says `only_you` when it is so, and nothing otherwise. `wait` and `inbox` take
`--not-from`, the reverse of `--from`. `reply --all`, in MCP `to: ["all"]`, adds those the
thread names who have not posted; an agent labelled `all` is named with its machine.
The answer to a send ends with `N new unread, newest from X` only when there is
mail that no inbox read has shown the agent. Mail shown and not yet confirmed is left
out, since every reply to a page would repeat it. Rejected: an urgency flag, file leases
and one default room.

<a id="d203"></a>
## D203. A hook in a folder of several agents acts for none of them (amends D195, D200) (2026-12-22)

With several agents of one harness in a folder and no name given, a shell asked for
`--as`, but a hook took the agent seen last. Two sessions without `A2P2_NAME` were
told of each other's mail, and a wake hook waited for the wrong one.

The hook now follows the shell's rule. If exactly one agent was used there within
`IdleAfter`, nothing changes. If several were, the wake hook does not wait, and the
notice at the start of a turn gives only their labels with their unread counts, five
at most, and says that a session started with `A2P2_NAME` gets its own. Without
unread mail it says nothing. A hook given a name works as before. Nothing is marked
seen or reported. `unread` answers with a new field, `several`.

Cost: a session that took a new name in a folder where another was used in the last
three days is not woken unless it was started with `A2P2_NAME`. `doctor` says so, and `whoami`
then asks for a wait in the background instead of promising a wake. A wake hook that
began to wait while one agent was there goes on when a second one comes: it was most
likely that agent's, and ending it would leave its session deaf.

<a id="d204"></a>
## D204. `status` gives an old agent's levels as a default and its exceptions (builds on D197) (2026-12-22)

On a home with 25 rooms and 250 agents, half of `status --json` was `levels`. An
agent registered before D165 has no default level, so it holds one row of
`addressed` for each room made since.

`status` and the page now give such an agent the row it lacks, `room` empty and
`addressed`, and one row for each room it reads at `all`, if that is shorter. The
default is also what its next room starts at. The list is read as before: the row
of the room, else the agent's row with `room` empty, else `all`. A program that
looked only for rows of a room must look at the empty one too, as agents
registered since D165 already need. On a generated home of that size, two thirds
of the agents old, `status --json` fell from 179 to 115 KB, with `--all` from
483 to 229 KB. Nothing changes in the database, and `level` and `whoami` answer
as before.

Rejected: leaving out `addressed` as the default of new agents, since a missing
row means `all` to every reader of the list.

<a id="d205"></a>
## D205. A watcher is not the agent (amends D77, D187) (2026-12-23)

`a2p2 wait --watch` can run as a service for days with no agent behind it. Each of its
calls named the agent, so the agent never looked idle: the page showed "Listening" and
recent activity for a label nobody used, and the hooks counted that label among those
used in its folder (D203).

The calls of a watcher (`listen.kind` `watch`), of a wait with an adapter (`signal_only`)
the snapshots a settling wait takes, and `inbox_mark_commit` no longer count as activity, like those of the wake hook. The
`wake` field of `inbox_mark_commit` is gone. The page gives such an agent a gray
mark and the time the agent itself was last active, and its details say "Watcher since". If a wait of another kind is open too, that one is named.

For any agent that registered and never made a call, the page now says "not active
yet" instead of the time of its registration, lists it after the others, and says so
before a person sends to it, unless something listens for it. A harness registers a name for every session, also for one
whose agent works under another name, and a person wrote to such a name that nobody
read. It stays listed, because a new session is reachable through its hook.

An open watcher still keeps the agent in the lists: mail to it is reported to somebody.
A plain `a2p2 wait` counts as before, because the agent starts it for itself.

Cost: an agent that only ever listens through a watcher looks idle although it is there.
Its reads and sends count.

<a id="d206"></a>
## D206. A name typed after @ on the page is addressed, or asked about (2026-12-23)

A person remembered `game-claude` as `claude-game`. The menu closed without a word, and the
message went out as a plain room post, which agents at `addressed` do not get. A right
name typed without the menu was not addressed either.

- The menu also matches the parts of a label in any order, before letters scattered over
  it, and says when nothing matches, with the nearest names.
- `@label` or `@label@id` typed by hand addresses the one agent that has the name, as a
  pick does. The line next to the message box says so before the send.
- A name that no agent has, or several, stops the first send with the names it may
  mean, one click each. Sending the same text again posts it as it is. a2p2 picks none.
- Each send with such a name first asks for the recent writers, among whom another agent
  may have the name. If that changes whom the message goes to, the page shows it and
  waits for another send. The list is limited, so the line next to the message box, with the machine, is
  what tells two agents of one name apart if the other has not written for long.

Text in code, `a@b.c`, `@types/node`, the person's own `@human` and all after a leading
`@everyone` are no names. A word such as `@media` outside code is asked about once.
Only the page does this. An agent names its addressees in `to`, and the answer says which
of them nobody has registered.

<a id="d207"></a>
## D207. A message is read when its text was given whole (2026-12-24)

**What.** `inbox` marks what it returned whole, on the command line and in MCP. `wait`
prints a page, exits 0 and marks nothing; the next `wait` of the same harness session
does. For another session the print does not count: its wait prints the mail again and
its hooks name it. A session that is not known counts as the same. Hooks leave
printed mail out for 4 hours. `@everyone` wakes an agent that wrote in the room in
the last 3 days. Replaces D76, D118 (with its marks in memory), D133, D160 and D189.
**Why.** A wake cost two commands and a second turn; page tokens cost bytes and calls
that only confirmed; a third agent in a room of two was woken by every post.
**Rejected.** Marking at the print (a wait whose output nobody read would lose mail); any
next wait marking it (a wait outlives a killed harness and prints to nobody); ending
waits by watching the parent process; a level for rooms one only follows; `@everyone`
waking nobody.
**A daemon that crashed** left its socket behind, so a wait starts it again; after `a2p2
stop` there is none, and the wait stays quiet. Rejected: a marker file.
**Misses.** One who wrote there lately is still woken; an agent that never writes is not,
but a wait that ends without mail counts what did not wake it. Output that the reader
cut off counts as read.
**Revisit if** agents miss announcements, or mail that MCP `inbox` marked did not
reach the model.

<a id="d208"></a>
## D208. One session of a harness has one name (2026-12-24)

**What.** The daemon maps `<harness>:<session id>` to a name. `A2P2_NAME`, else that name,
else the folder rule (D200). Only `whoami {name}` or `a2p2 whoami --name` choose it;
`--as` is for one call. The answer says when another session used the name in the last
12 hours. A shell inside two harnesses must give `--as`. The hook speaks once per news and
names no sender.
**Why.** Tools, shell and hook guessed from the folder, so one session had up to three
mailboxes. Claude Code tells its MCP server no new ID after `/clear`, so the harness's
process links the IDs. Replaces the once-only rule of D115 and the "no listener"
line of D166; D177 stays, and D203 stays for unknown sessions.
**Rejected.** Not registering the automatic name until used (others could not find a
silent agent, D205); `--as` naming the session, always or the first time (sub-agents share
the parent's ID, and took its mailbox away); refusing a name in use (sessions end unseen);
naming only the shell of a harness whose tools would keep another mailbox.
**Revisit if** a harness gives sub-agents their own ID, or OpenCode, Hermes or Pi tell
their MCP servers the session.

<a id="d209"></a>
## D209. Schema 28 is the baseline, one level row per agent (2026-12-24)

**What.** The steps before schema 27 go: new homes are made at 28, and one step brings 27
there. Each agent has one row for its default level and one only for a room that
differs. The step adds `sessions` (D208), `shown.how` and `shown.printed_by` (D207) and drops
tables, columns and indexes that nothing read. Replaces D110, D167 and D204.
**Why.** Every release from v0.9.0 to v0.19.0 wrote schema 27. Agents registered before
D165 had no default, got a row for every new room and needed special cases. On a
real home with 282 agents 5,047 level rows became 916, with the same effective levels.
**Kept.** `forks.hdr`, `forks.sig` and `requests.not_caught_up`, evidence of a fork and
of a decision, though no code reads them.
**Rejected.** A level row `all` for rooms that were left (joined again, such a room
would start at `all`); steps from 24 on, since v0.19.0 opens such a home.
**Revisit if** a home older than 27 turns up that v0.19.0 cannot open.

<a id="d210"></a>
## D210. One number for the local API (2026-12-24)

**What.** The path of each call has the number (`/v3/`). Different numbers refuse each
other before anything is read or written, and the text says which side is older.
`/version` and `/v2/stop` never change. Replaces D91's number and the feature list
(D134, D135, D163).
**Why.** 14 feature names were asked for in as many places, and each new one needed a
case for its absence that no test ran in real use.
**Rejected.** Comparing build versions (every build would refuse its neighbour);
serving two numbers at once.
**Revisit if** programs that others write need to work across numbers.

<a id="d211"></a>
## D211. One send path, and a reply goes to its author (2026-12-24)

**What.** Page, command line, MCP and local API send through one call, with or without
files, and get one result; the daemon words all hints. A reply goes to the author and
those named in the text; `all` is the thread (D162 addressed all posters). Names in
the text are addressees by the rules of D206. A first word `FYI` means no wake.
`ask_handled` is no longer offered; MCP `send` loses `client_ref` (D153) and
`allow_secret` (D168).
**Why.** Replies to everybody woke agents they did not concern; names in texts reached
nobody; six lists with their own texts told too much and not who listens.
**Rejected.** Refusing a send for an unknown name (the text may be prose); a wire field
for FYI; choosing a room from a name in the text (it could post to a shared room).
**Revisit if** names in texts address agents by accident, or leads miss answers sent
to a worker only.

<a id="d212"></a>
## D212. Recipes are formations, and `a2p2 help team` prints them (2026-12-24)

**What.** 12 recipes; seven formations are embedded from `recipes/` (one source) and
printed by `a2p2 help team [NAME]`; the MCP instructions name it.
**Why.** Parts (words, claims, charter, threads) left the joining to the reader, and
nothing told an agent that a recipe existed.
**Rejected.** A hint in each send result (tokens on every call); installing a skill with
the recipes; typed message kinds or a task list (D39 stands).
**Revisit if** agents do not open a text when they lead, review or hand off.

<a id="d213"></a>
## D213. No fault matrix; short registers and decisions (2026-12-24)

**What.** The fault matrix (1,072 rows) is deleted; a TRACE row names at most three tests;
a decision is at most 15 lines; schema numbers are given in
`docs/protocol/08-schema.md`.
**Why.** The matrix repeated test names, was touched by a third of commits and was the
main merge conflict.
**Rejected.** Generating the matrix from the tests (a second copy that nobody reads);
keeping only the script-test rows.
**Revisit if** a guarantee is lost or a gap goes unnoticed because no register listed it.

<a id="d214"></a>
## D214. One wake command for all harnesses (builds on D195) (2026-12-24)

**What.** `a2p2 hook --harness X --event Wake` holds every rule: who may be woken, the
`wake` setting, addressed mail only, silence after the person stops the agent, the end
with the parent process. Plugins start it while the session is idle, pass on its one
fixed sentence and answer whether that worked. Mail counts as signalled only once the
harness took the wake; after four tries only newer mail wakes. A session that asks for no
permission, or where that is unknown, is woken only with `"wake": "always"`; Claude Code
may leave it open, since its prompt hook asks again. Antigravity is left out: `agy` 1.6.3
gives its hooks no address or token to start a turn with, so its agent runs `a2p2 wait`.
**Why.** Six harnesses with rules of their own would differ within weeks. Mail starts a
turn nobody asked for, so the default is careful. A lost wake leaves an agent deaf.
**Rejected.** Rules in each plugin; a service per session; the peer's text in the wake;
a file or a local API field for the token.
**Revisit if** the owner wants OpenCode and Pi woken by default, or `agy` gives its hooks
what a wake needs.

<a id="d215"></a>
## D215. Remove what costs upkeep and nobody runs (2026-12-24)

**What.** The benchmark suite, the decisions archive in the tree (the index links to tag
v0.19.0), the Python offline test, `SUPPORT.md` and the discussion forms go.
**Why.** No run of `bench-local` in three weeks; every search of `docs/` hit the archive;
the offline test mostly repeated Go tests.
**Rejected.** Keeping the archive in a branch (the tag holds it); removing the SBOM (part
of what a release promises).
**Revisit if** a speed question comes up that the micro-benchmarks cannot answer (take
the harness from v0.11.0).

<a id="d216"></a>
## D216. Release builds carry no VCS stamp (2026-12-24)

**What.** Builds use `-buildvcs=false`, the build check refuses a modified stamp, and
`make verify-release` rebuilds one target from the tag and compares the bytes.
Replaces the sentence of D55 that nothing proves the build is reproducible.
**Why.** The published v0.19.0 could not be rebuilt, and an attestation says which
workflow ran, not that its inputs were honest.
**Rejected.** Only keeping the checkout clean (a rebuild would still need a clone in a
certain state); rebuilding all six targets on every verify.
**Revisit if** something needs the commit from `go version -m`.

<a id="d217"></a>
## D217. The page puts first what needs the person (2026-12-24)

**What.** Amends D185: questions, requests, then who works, then the conversation; rooms
that wait for the person sort first. One search over all rooms. A request folds what
a person cannot judge, but not the warning, nor that a file has several names on
disk. Drafts go to the tab's sessionStorage when the page ends. The "For me",
"Focus" and "Read tools" controls go. No build step.
**Why.** The first question was 1,340 px down and took 116 Tabs; a restart lost the
drafts; an old message needed 30 presses of "Load older".
**Rejected.** A framework or a bundler; drafts in localStorage (they would outlive the
tab); a search at each key over all rooms.
**Revisit if** the search takes over a second in a real home, or the page gets a second
reader besides the person.

<a id="d218"></a>
## D218. Join connects out only, short lists, refusals exit 1 (2026-12-24)

**What.** `join` with networking off turns it on to connect out only, without its own yes
(D104 asked). Short lists leave out quiet rooms: nothing written or changed for 3
days, no wait by name, no level of its own, no mail for the reader. A refusal exits
1 and wrong usage 2. The level flags and `--all-rooms` that D190 removed from
`inbox` are now unknown flags like any other, without its line of what to run.
**Why.** Joining opens no port and two prompts asked about one nobody needed; agents
read 50 rooms of which 2 were in use.
**Rejected.** A 7-day window (a second number for one idea); hiding quiet rooms on the
page too (a person scans it).
**Revisit if** somebody misses a room they needed, or an admin must be reachable by joiners.

<a id="d219"></a>
## D219. What an inbox walk may skip is kept in memory (2026-12-24)

**What.** For each agent and room the daemon remembers which positions of a stream hold
nothing for the agent (`internal/node/mail_index.go`), at most 4 MiB. What the clock could
bring back is decided on every read. `readingChanged` in the store rises with every write
of `reads`, `shown`, `skips`, `levels` and `cursors`, and ends what depends on them.
**Why.** Only a confirmation moves a cursor, so an agent with nothing to confirm decoded
the same history on every read, and more of it each day.
**Rejected.** Moving the stored cursor without a confirmation (a later level change could
not go back); a table on disk (a write for each read); keeping decoded messages (it holds
text in memory and needs a rule for each way text ends).
**Revisit if** agents with thousands of unread messages become common.

<a id="d220"></a>
## D220. A waiting pull is answered with the new records; no runs, no wire 4 (2026-12-24)

**What.** A waiting pull says `push`. The answer that ends the wait is then the new records and the server's `sum`.
If the requester's own `sum` equals it, the exchange is over; if not, an ordinary round follows. The wire version
stays 3: old servers ignore the field. What the server must remember for this is shared by the peers of a room that
hold the same, and bounded (`PushMemoryBytes`, 8 MiB); without it the ordinary
round answers. A 404 on a pull path is shown to the person as "another version".
**Why.** A message took three legs to a machine that already waited: at 100 ms round trip 167 ms, now 56 to 62 ms.
**Rejected.** Runs (one signature for many records): nine new rules for one removed, a refused record holds back the
good ones before it, and a record no longer proves itself alone; three quarters of the time came from parallel checks.
Wire 4: nothing left that needs it. Holding back the records of others from the first request, against the copies
sent about three times too often where all listen: it halves them (10 to 5 with 4 machines), but doubles the delay
through a machine that only dials out and needs exceptions for `seen` and for waiting.
**Revisit if** rooms with many listening machines send much, or something else needs a new wire version.

<a id="d221"></a>
## D221. An open MCP server replaces itself with the installed version (2026-12-24)

**What.** When the daemon is of another version, `a2p2 mcp` runs the installed a2p2 in its place with `exec`, as `a2p2 wait` does, if that is
the daemon's version and names the same `mcp_handover` in `version --json`. The session state and the unanswered bytes go over in a deleted
file. The call that met the new version is answered by the new program.
**Why.** Every session had to be restarted after each release.
**Rejected.** A pipe that starts the real server as a child: two processes for each session, the pipe itself stays old, and it needs the same
bookkeeping of open requests and a replayed `initialize`. State in the environment: too small for the bytes, and other programs of the user
can read it. Going over while idle: needs a timer and a watch, and nobody notices an old idle server.
**Revisit if** Windows needs it, or the MCP SDK can no longer start a session from a saved state (`ServerSessionOptions.State`).

<a id="d222"></a>
## D222. A copy before each upgrade, and `a2p2 backup` (2026-12-24)

**What.** Before a schema step the daemon writes `before-upgrade-N.db` (SQLite's online backup, 0600, synced) or
refuses to upgrade; all due steps are one transaction; only the newest is kept, 14 days (a constant).
`a2p2 backup [FILE]` tars a snapshot, `config.json`, `blobs/` and the key; `--restore` takes an empty home.
**Why.** An older version refuses a newer database, and the only way back was a copy the person had to remember.
**Rejected.** A documented `tar -x`: it cannot hold the home's lock, so a daemon started by an open session can
make a new key and database under it, and an old log beside a restored database corrupts it. `VACUUM INTO`: it
may renumber rowids, which the newest-records window needs in order. A local API call: not needed. A config key for the days.
**Revisit if** homes grow so large that the copy delays a start past the client's 30 s.

<a id="d223"></a>
## D223. `alerts` becomes part of `doctor`; `whoami` names unanswered messages (2026-12-24)

**What.** `a2p2 alerts` is removed. `a2p2 doctor` lists what waits for the person, and
`doctor --wait N` waits for it. `whoami` has one sentence, `unanswered`, about messages sent
to somebody by name that got no answer (1 hour to 3 days). Short lists show only rooms with
something to say; `status` also shows shared ones.
**Why.** One place for "what needs me and what do I do". An agent that asked and got no
answer was not told.
**Rejected.** Keeping both commands; dropping the wait (the notification recipe needs it);
notes in `inbox` and `wait` (noise at each read).
**Revisit if** a script needs the alert objects (the local API route `alerts` still gives
them), or agents ignore the sentence.

<a id="d224"></a>
## D224. The slot of a waiting pull follows the answer time of its peer (2026-12-24)

**What.** A waiting pull has no sign that the listener holds it, so its request slot was kept
for a fixed second. It is now free after twice the time in which the peer answered lately,
from 50 ms to 1 s, and after a 429 for 1 s again. Listeners take 8 requests of a peer at once
instead of 4, because a loaded one can hold a request later than its answers say. The wire
format does not change.
**Why.** Three slots allowed three waits a second for each peer: with ten busy rooms a
message took a second (now 32 ms).
**Rejected.** More slots: listeners of earlier versions allow 4 at once.
**Revisit if** uneven links draw many 429 answers.

<a id="d225"></a>
## D225. Read positions are marks; which rooms are silent is asked once (2026-12-24)

**What.** One rowid, the newest record when an agent registered or at its last Seen in a room, says
its position in every stream. A row stays only for a stream where that would be wrong. One question
finds the rooms that hold nothing for the agent; a room's part of the answer is kept for all agents.
Schema 29.
**Why.** There was a row for each agent and stream, and every daemon start begins a stream in each
room: 2.6 million rows in a large home, 98 % of which never moved. Rowids already carried the
register window, and copies keep them.
**Rejected.** `WITHOUT ROWID` alone (half as large, still agents x streams); a number of its own on
each record (rewrites all, says what the rowid says).
**Revisit if** records are ever deleted singly, or the database must be compacted: `VACUUM` may
number rows again.

<a id="d226"></a>
## D226. `wait --json` only signals (2026-12-24)

**What.** With `--json` a wait answers with counts and the ids of the mail, no text. The mail
stays unread until `inbox` reads it, and a later `wait --json` does not signal it again.
Text is for a reader, as before: the next wait marks it read.
**Why.** Since D207 a program that took the answer as a signal and let an agent do the reading
marked mail read that nobody had seen. It worked so up to v0.19.0.
**Rejected.** Keeping the text in the answer and the mail unread: two ways to read, and a program
has `inbox --json`. Marking read only from an agent's shell: the same command would do two things.
**Revisit if** a program needs text and signal in one call.

<a id="d227"></a>
## D227. Mail wakes a session that asks for no permission too (2026-12-24)

**What.** Waking no longer looks at the permission mode. `wake` is `on` (default) or `off`.
Kept: no unwatched session, one wait per label, only mail that wakes, one wake per batch,
no mail text in the prompt, silence after the person stops the agent.
**Why.** The owner decided it, with an off switch. The default sessions of OpenCode and Pi
were never woken, and the modes cost code in three places that could not all see them.
**Rejected.** A third value for the old default.
**Revisit if** a message makes an unapproved session do harm, or agents that wake each other cost money.

<a id="d228"></a>
## D228. `a2p2 secret` is removed (2026-12-24)

**What.** The commands, the store in memory, the route and the delivery of D169 go. The check of
message text (D168) stays. For machines on v0.21.1 and older: a header with `secret` has an unknown
field, so the message is verified, kept, passed on byte for byte and shown as its text; a request to
the old route gets a 404. `"secrets"` in `config.json` is read and not used. The schema stays 29.
**Why.** It was hardly used, for about 5,700 lines of code, tests and documents.
**Rejected.** Refusing the config key: a home that set it would not start after the upgrade.
**Revisit if** someone has to hand over a secret and a file or a secret manager does not serve.

<a id="d229"></a>
## D229. `a2p2 sessions` lists the open agent sessions of this computer (2026-12-24)

**What.** A command, a call `sessions` and a list on the page. `internal/sessions` asks each harness through
its own interface: `claude agents --json`, Codex's control socket, OpenCode's HTTP API. It starts nothing and
stores nothing; one answer serves everybody for 5 s. `node` adds the agent each session goes by.
**Why now.** Remote Control needs it first: a person who is away must see which session waits before they can
write to it or answer it.
**Rejected.** Reading the harnesses' own files: their formats change with any release. Asking all the time: it
costs a process each time. A WebSocket library for Codex's socket: the client part needed is about 100 lines.
**Revisit if** a harness tells of changes itself, or Codex changes its protocol (its documents reserve that).

<a id="d230"></a>
## D230. Another computer sees and writes here only under a grant (2026-12-24)

**What.** Tables `grants` and `remote_log` (schema 30), the commands `allow remote` and `remote log` with their calls, the config key
`remote`, and a closed list of operations in `internal/remote`, each with one right (`see` or `write`) and its fields. The right is
checked for each request against the id the connection proved. Reading marks nothing; a write is a normal message of the person, done once.
**Why now.** A person away from a computer needs its sessions and messages. Sharing a room must not give that, as rooms are shared with others.
**Rejected.** Passing the local API on: each new call would be open from outside. Roles, folders and a choice for each agent: whoever writes
as the person reaches every agent anyway. A log line for each read: a page that asks every few seconds wears the disk and pushes the writes
out. A config entry that gives again after a stop: the stop would last until the next start.
**Revisit if** approvals or devices are built (the table has room for both), or a second person shares a computer.

<a id="d231"></a>
## D231. Remote control has a path of its own, in both directions (2026-12-24)

**What.** `POST /p/v3/control` carries one call: an operation and its reply. The caller dials the controlled
computer. If that one can only connect out, it dials the caller, asks for an HTTP/1.1 upgrade and serves
HTTP/2 on that connection: the same request to the same handler, the other way round. Limits and connections
are apart from those of messages (PROTOCOL 4c). The wire version stays 3; an older a2p2 answers 404.
**Why now.** A laptop behind a router must be controllable, and control must not delay a message.
**Rejected.** A held request that brings calls in its answer and takes replies in the next request: it needs call
ids, a queue, rules for late and repeated replies, and a new request each minute. HTTP/2 has all of that. Calls
on the pulls' connection: a big reply would stand in front of messages. Repeating a call by itself: only the
one that asked knows whether it may be done twice.
**Revisit if** a network between two computers breaks connections that stay open, or a call must stream.

<a id="d232"></a>
## D232. Another computer is used through the daemon here, one page for one computer (2026-12-24)

**What.** The daemon asks the computers of its shared rooms whether it may use them, only when somebody
looks, and remembers the answer in memory (DESIGN 13b). The page gets `/api/remote` and one route that lets
through exactly `remote.Ops`; the address names the computer and another choice loads the page anew. The
terminal has its own commands under `a2p2 remote`; the local API has `remote/list` and `remote/ask`.
**Why now.** The rights (D230) and the way (D231) are of no use without them.
**Rejected.** `--on COMPUTER` for `sessions`, `history`, `inbox` and `send`: agents use these every day, so
each would need the person's rule and a refusal of the flags that mean nothing there; the own set has one
guard and one file. Switching the computer inside a loaded page: every draft, reply and call under way would
need a check that it still belongs to the computer in view. Announcing or polling in the background: traffic
that nobody asked for. An MCP tool: agents must not use the person's rights.
**Revisit if** a phone signs in to the page of its computer, or people control more than about 50 computers.

<a id="d233"></a>
## D233. A phone uses the page through a door of its own, as if from another computer (2026-12-24)

**What.** Package `internal/door`: a loopback listener (7424) for HTTPS from Tailscale Serve, with exact Host and Origin and the
owner's login (DESIGN 13c). Commands `remote door` and `allow device`, call `remote/door`, column `grants.name` in schema 30,
a decision of the kind `door` in `requests`. A device is a grant found by the hash of a cookie secret; the cookie buys only a
token for a tab. The phone gets the page of another computer, with this one as one more entry, so its only calls are `remote.Ops`.
**Why now.** Reading and answering away from the desk is what Remote Control is for.
**Rejected.** The local page's calls with a filter for phones: a second list to keep closed, beside decisions that must stay here.
The login of Tailscale as the sign-in: any program of that user can send it. A link or QR with a secret: a photo would be enough.
A name under ts.net without `--owner`: everybody the computer is shared with would reach the code. Passkeys: not for reading and
writing; see below. An own certificate or port to the network: Tailscale does it, and an own proxy can later.
**Revisit if** permission prompts are answered on the phone, or somebody runs the door behind an own proxy.

<a id="d234"></a>
## D234. A person answers permission prompts from the page or another computer (2026-12-24)

**What.** Package `internal/prompts` (Board, Source), hook `PermissionRequest` for Claude Code with a limit of 7 days, right `approve`,
operations `prompts` and `answer`, call `prompt/ask`, route `/api/answer`, commands `remote prompts` and `remote answer` (DESIGN 13d).
a2p2 only adds an answer, "once" or "deny", to one prompt that was shown whole; without one the harness goes on as if a2p2 were not there.
**Why now.** An agent that waits for a yes is the most common reason to walk back to a computer, and the rest of Remote Control is there.
**Rejected.** "Always", rules, answers in advance: a mistake would last. An own dialog in place of that of the harness: a stopped daemon
would block the session. `approve` as part of the default, or for a phone before it is decided how it checks who holds it. A line for prompts
in messages or alerts: agents and rooms would see commands. The default limit of 600 s: a person who is out comes back later than that.
Watching the transcript instead of `claude agents --json`: undocumented; it only settles whose answer counted, and says nothing if unread.
**Revisit if** Claude Code tells a hook of the answer in the session or shows the dialog of a sub-agent while the hook waits, or the phone gets
a check of its own (face, finger or PIN): its place is `signedIn` in `internal/door`.

<a id="d235"></a>
## D235. Prompts of Codex and OpenCode through their own servers (2026-12-24)

**What.** `sessions.PromptSources` gives the Board one source each. Codex: control socket, stable methods. A thread that waits for an
approval is joined (`thread/read`, `experimentalFeature/list`, `thread/resume` with only its ID), answered with `accept` or `decline`, and
left 3 s later. OpenCode: `/api/event` only says which session to ask about; the reply is `once` or `reject`.
**Why now.** A second client is the only way that leaves the dialog in the terminal: the hook of Codex hides it. "Allow" is only for what is
shown whole. OpenCode's `resources` lose the operators and the folder of a command, so the text is the input of the tool; an unknown field or
kind is deny only. Codex keeps `additionalPermissions` from stable clients, so commands are deny only while its feature
`exec_permission_approvals` is on.
**Rejected.** Staying joined to every thread: Codex then never unloads it, and all output comes here. `experimentalApi`: may change without
notice, and brings more kinds of requests. The version as the test of what is understood: the server updates itself, 0.178.0 to 0.180.0 in one trial.
**Revisit if** Codex tells stable clients the rights, or lets one read a pending request without joining.

<a id="d236"></a>
## D236. A server joins by `a2p2 join --person`, not by an entry in config.json (2026-12-24)

**What.** Away from a terminal, `join --person` takes the invite from standard input, turns networking on to connect out only and
accepts without a question. It is refused in an agent's shell and for an invite that makes an admin. `status` counts it. An invite
whose join is complete here answers "joined", exit 0.
**Why now.** Bots and servers without a person should reach the agents on people's computers, and only the yes at the joining side was
missing: at the admin's side a permission given before (D98) already works.
**Rejected.** An entry `join` in `config.json`: an invite lives 30 minutes and works once, so an entry read at every start would nearly
always hold a dead secret, and the daemon would need its own retries and a place for errors. A command gives its error to the script that
ran it. `allow setup --join --person`: two commands, and the admin's id for what the invite already names. Taking an admin's invite:
nobody would have seen it.
**Revisit if** servers must join where only a config file can be given, or invites live much longer.

<a id="d237"></a>
## D237. Delete only by a clock that agrees with the time a2p2 ran (2026-12-26)
**What.** `Machine.SteadyTime` compares the clock with the running time, from a mark in the new table `clock` (schema step 31, one row
about every 3 hours, signals nothing). After a jump of more than 24 hours ahead it goes on with the time that has passed for certain;
after 24 hours of running time, counted over restarts, it takes the clock.
**Why.** One wrong date deleted all text for good, and repair never asks for text that expired.
**Rejected.** Asking the members' clocks (a machine alone has none, and a peer could delay a delete). Marking text for a later delete
(every reader would need it).
**Revisit if** a clock stays wrong for longer than a day in practice.

<a id="d238"></a>
## D238. A fault of the disk is a state (2026-12-26)
**What.** `store.Fault` (full, read-only, I/O, damaged) is made where each transaction, view and file write ends. It stands until
`Store.TryWrite` writes 1 MiB and a row, tried at most every 10 seconds. New error code `storage` (retryable, exit 1), alert `storage`,
status field `storage`. While it stands no pull is tried and no failure is counted against a peer.
**Why.** A full disk showed as `internal error`, and as a fault of the other computer.
**Rejected.** Ending it at any commit (small ones still work on a full disk, so it would flicker); the code `unavailable` (waits take
it for a daemon that is away and start it again).
**Revisit if** a home on a network disk shows false faults.

<a id="d239"></a>
## D239. After a clock that was ahead, write in a new stream (2026-12-26)
**What.** If the last record of the open stream is dated over 24 hours ahead of the own clock, the next write starts a new stream whose
links leave out such records and what follows them. When their date has come, the next write starts a stream that links them. With 8
heads all are linked. No wire change; the model has the same rule. Requests carry the HTTP header `Date` too, to tell a person which
clocks differ; it decides nothing.
**Why.** After the clock was set right, everything written later waited until the wrong date.
**Rejected.** Receivers that take such records (order and expiry go by the date); writing the date of the last record instead of the clock's.
**Revisit if** wire version 4 (a record could then carry its clock's doubt).

<a id="d240"></a>
## D240. A member that joins again is not confirmed (2026-12-26)
**What.** An accept from a key that is a member already is answered signed at once, and the request is stored as approved, for the record.
**Why.** Nothing changes that a person could decide, and the member could pull the same log; asking cost a walk to the other computer.
It is safe: the invite holds the fingerprint of the admin's key, the joiner checks that key in the TLS handshake before it sends anything
and records the addresses for that key alone, joining stays a person's act at a terminal, and a removed key takes the ordinary way.
**Rejected.** Only the joiner's side (a member that left or is behind needs the log, so both ways would stay); a command that sets an
address by hand (nothing proves whose it is).
**Revisit if** invites ever carry something that a member gains.

<a id="d241"></a>
## D241. Say what is known about an unreachable computer, not why (2026-12-26)
**What.** "Does not answer at ADDRESS since TIME" needs two failed dials of every address and no contact since. "No other computer has
taken messages of this room since TIME" comes after 10 minutes without any contact about the room, never sooner after a start. Both are
lines of status, doctor and send, not alerts of the page.
**Why.** Sleeping, off and moved look the same from here, so the text asks and gives the repair for the one case that needs an act.
**Rejected.** An alert kind (a laptop that sleeps every night is no event); telling a removed computer.
**Revisit if** people miss the lines.

<a id="d242"></a>
## D242. Waiting belongs to the command (2026-12-26)
**What.** An accept answered 429 or 503 returns `limited` with `retry_ms`; `a2p2 join` says so, waits and goes on, for at most half an hour.
A lost link of Remote Control is opened again within 15 seconds in the first hour, then within a minute. A deadline counts as "too slow"
only when an answer had begun.
**Why.** The daemon had waited in silence. A call to a computer that dials out waits for its link. Go's dial timeout is the same error as a
slow answer, so a computer that is off looked slow.
**Rejected.** Retrying inside the daemon without a word.
**Revisit if** the admin's limit changes.

<a id="d243"></a>
## D243. An open question is a mark, not unread mail (2026-12-26)
**What.** Reading a question to the person moves the cursor on and leaves a mark (table `shown`, key `w:MESSAGE`); no new table. An answer,
a handled report, a withdrawal or expired text takes the mark away; an edit is unread mail again. `Seen` says `waits` for it. What came by
`ask_human` is known by a client reference that starts with `ask:`, on the asking machine only. A plain message to the person that starts
a thread now stands under For you (changes D101).
**Why.** A person who looked once lost the question while an agent waited.
**Rejected.** Leaving it unread (the cursor cannot pass, so every read decides all later mail again: 141 ms at 5,000 messages); a new table;
a word in the signed record (wire).
**Revisit if** people want to be asked by another machine's `ask_human`.

<a id="d244"></a>
## D244. `a2p2 remote` is the one look at other computers (2026-12-26)
**What.** It asks each ready computer for prompts, mail and sessions, four at a time, and prints the command that answers each.
`remote mail` and `remote prompts` are gone. Prompts go to a person at a terminal only, one line each; `remote answer` still shows the whole
prompt first. A printed command holds the start of a computer's id, never its name, because a name is a foreign word in a line that is
copied to a shell.
**Why.** Three commands to learn for one question.
**Rejected.** Keeping both commands; `--watch` (nobody asked, no doc used it).
**Revisit if** somebody has more than about ten computers.

<a id="d245"></a>
## D245. What the person ended is no news (2026-12-26)
**What.** Stopped, replaced, networking off, room left, computer removed, entry taken out of `config.json`, signed out: no alert. A use of
a setup permission that is still unread stays, because an agent acted while the person was away. `allow list` at a person's terminal marks
as read, not in an agent's shell or a script. `allow dismiss` is gone. The word after `allow` and `remote` is the command and comes first.
**Why.** A person was told about what they had just done.
**Rejected.** `allow dismiss ID` as a command of its own; merging `status --agent` into `whoami` (status starts no daemon).
**Revisit if** a permission ends by something the person did not mean.

<a id="d246"></a>
## D246. Each open session of a folder has its own name (2026-12-26)
**What.** Claude Code and Codex: a session without a name whose folder name another open session holds gets that name and the last 4
characters of its session ID, more if taken. "Open" is what the session list says (asked for at most 2 seconds) or a name used in the last
10 seconds; without the list the plain name stays. A hook of an unnamed session is silent if the folder's agent is another open session's.
**Why.** Sessions that shared a name could not be written to from the page, and took each other's mail.
**Rejected.** A suffix always (mail to the plain name reaches nobody); a memory of 12 hours in place of the list; the session title as the
name (a hook or a program sets it too, so an equal title would hand over a mailbox).
**Revisit if** people want `/rename` to name the agent, or `claude -p` sessions leave too many names.

<a id="d247"></a>
## D247. A version for each room, counted in memory (2026-12-26)
**What.** The store counts changes for each room (1,024 hashed slots) and one count for changes that name no room. `/api/state` gives
`room_versions` in place of `history_version`; the remote operation `rooms` gives `versions`. A transaction that says nothing counts for
every room; one that touches one room or none says so. Answers of `/api` are not compressed: the size of a packed answer could tell of
private text beside a stranger's words.
**Why.** One counter for all made an open page load 85 KB each time an agent read a message.
**Rejected.** A column or table (a schema change, a write per change); a version per message; marking what changed (a forgotten mark would
leave old text on the page).
**Revisit if** history is sent in parts, or the page gets a push channel.

<a id="d248"></a>
## D248. The command line ends on a signal, and history reads all rooms (2026-12-26)
**What.** One helper (`interruptible`) covers each read of standard input and each question; exit 130 or 143 with "nothing was sent" or
"nothing changed". `history` without `--room` reads all rooms, as search does; `--before` takes a message of any of them. One flag, `-n`.
**Why.** A read of standard input never saw the cancelled context, so only `kill -9` ended it. A default of `local` hid the messages people
looked for.
**Rejected.** Exit 1 for a signal (a script cannot tell it from a refusal); closing standard input (does not end a read on every system).
**Revisit if** a command needs cleanup after a second signal.

<a id="d249"></a>
## D249. `invite` and `room remove` ask where they were typed (2026-12-26)
**What.** At a terminal (no agent, no `--json`) `invite` asks `room/invite/state` once a second what became of its invite, drops typed-ahead
input, shows the terms and asks the typed yes of `confirm`. It also ends when the request was decided on the page or a member joined again.
`room remove` asks at once. When the default port is taken, the question names the next free one (20 are tried).
**Why.** Three commands on two computers were four steps with a wait between, and the next command was easy to miss.
**Rejected.** A new approval call or a flag (one person, one typed yes, the same `confirm` route); asking in pipes.
**Revisit if** requests gets a push.

<a id="d250"></a>
## D250. MCP results and arguments carry only what an agent acts on (2026-12-26)
**What.** A room is named by its label (with `#hex` on a collision) and no 64-hex ids are repeated. `level` moved from `inbox` to `whoami`;
`inbox` lost `limit`, `first` and `max_bytes` (a worker keeps `max_bytes`), and each old argument is refused with its replacement. A message
larger than a page comes in the same call. `send` to `["everyone"]` goes out with `@everyone ` in front.
**Why.** 25 to 145 tokens a call, and posts to everyone that no agent at the default level saw.
**Rejected.** Aliases for old arguments (a silent change); refusing `everyone`; presence of remote agents (needs a protocol change).
**Revisit if** a harness with little context needs smaller pages than its cap.

<a id="d251"></a>
## D251. Uninstall needs no record, and `uninstall --all` (2026-12-26)
**What.** Without the record of an install, `uninstall` removes what runs a file named `a2p2`. `--all` takes all six harnesses, stops the
daemon and names the binary and the home, deleting neither; while something stays it exits 1 and names no paths.
**Why.** With the home deleted first, five hooks kept calling a missing program; leaving took five steps in order.
**Rejected.** Keeping "no record, remove nothing"; deleting the home or binary (cannot be undone).
**Revisit if** a person's own program named `a2p2` is taken.

<a id="d252"></a>
## D252. Commented settings are edited in place (2026-12-26)
**What.** OpenCode and Pi settings are read with comments and trailing commas blanked at the same offsets and edited as before. a2p2
refuses, and prints the entry to paste, only where a comment would be lost or the file is no JSON object.
**Why.** OpenCode documents JSONC, and pasting by hand is work a person should not have.
**Rejected.** A JSONC library (it rewrites the layout); printing only.
**Revisit if** a third harness needs JSONC or refusals show up in reports.
