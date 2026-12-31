# Decision log

Append-only. One entry per decision: what, why, and what would change our mind.
Supersede an entry by adding a new one that names it; do not rewrite history.

The index lists every decision, one line each, so that every D number resolves. The
entries from D207 are in full below it. Older entries are linked: those that still
shaped the code at v0.24.0 are in [that tag's copy of this
file](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md), the rest in the
[archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md) of
v0.19.0. The entries are dated history: file and package names in one are those of its
date. Append a new entry at the end of the file, with its index row.

## Index

| Id | Decision | Date | Status | Text |
|---|---|---|---|---|
| D1 | Build a small new core; use existing projects as reference only | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d1) |
| D2 | Go, not Rust | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d2) |
| D3 | Mutual TLS over TCP with Ed25519 node keys; plain HTTP+JSON on top | 2026-11-22 | partly superseded by D75 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d3) |
| D4 | The node is the security principal; agents are labels | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d4) |
| D5 | Owner-authoritative room membership, no signatures | 2026-11-22 | partly superseded by D12 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d5) |
| D6 | Outbox retry is the only recovery mechanism | 2026-11-22 | partly superseded by D14 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d6) |
| D7 | Every room member receives every room message | 2026-11-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d7) |
| D8 | Delivery modes are `pull`, `next_turn`, `wake`; default is the first two | 2026-11-22 | superseded by D214 and D227 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d8) |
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
| D27 | Signed formats frozen in `internal/core` | 2026-11-23 | partly superseded by D75 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d27) |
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
| D70 | The reader sets a byte budget on the inbox, and the daemon pages by it | 2026-11-26 | partly superseded by D72 and D119 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d70) |
| D71 | What a key that is not a member leaves behind, and what a member makes this machine dial | 2026-11-27 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d71) |
| D72 | The inbox's byte sizes follow measured tokens: 18,000 by default, 32,000 at most | 2026-11-27 | partly superseded by D152 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d72) |
| D73 | A message addressed to an agent before it registers is unread when it does | 2026-11-27 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d73) |
| D74 | Under Claude Code the inbox is capped at the harness's token limit, read as bytes | 2026-11-27 | partly superseded by D119 and D152 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d74) |
| D75 | Wire version 3: composite post-quantum signatures, a hybrid key exchange and SHA-384 | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d75) |
| D76 | An inbox page is confirmed when the model passes its seen token back | 2026-12-07 | superseded by D207 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d76) |
| D77 | Agents record when they were last active; the hook sends its session's name | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d77) |
| D78 | The join proves the invite secret instead of sending it; the joiner's key is kept with its invite | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d78) |
| D79 | A budget of failed handshakes per source; the binding extension's OID stays fixed | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d79) |
| D80 | Peer dials can go through an HTTP proxy that a person names | 2026-12-07 | superseded by D114 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d80) |
| D81 | An inspectable link: HTTPS that an intermediary can read, every message signed by machine keys | 2026-12-07 | superseded by D114 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d81) |
| D82 | The release run is sized to the machine and tests the hub deployment | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d82) |
| D83 | Short invite codes for people: a 6-character code resolved at a machine the joiner already pins | 2026-12-07 | superseded by D103 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d83) |
| D84 | Releases publish third-party notices and an SBOM | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d84) |
| D85 | A bounded memo of composite signatures that verified | 2026-12-07 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d85) |
| D86 | Two flags and a shorter answer for scripts: status --fingerprint, trace --wait, net on's result | 2026-12-08 | current | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d86) |
| D87 | A record-stream fork is an alert; a failed start-up removal is queued; foreign files are sized | 2026-12-08 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d87) |
| D88 | Router port mapping removed | 2026-12-08 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d88) |
| D89 | One baseline schema at version 18; refusals are no longer counted | 2026-12-08 | partly superseded by D110 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d89) |
| D90 | `client_ref`: a key that makes a send safe to retry | 2026-12-08 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d90) |
| D91 | Local API version 2, checked in both directions | 2026-12-08 | superseded by D210 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d91) |
| D92 | Codex tool approvals and the `listen` config key removed | 2026-12-08 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d92) |
| D93 | Decisions are archived behind an index | 2026-12-08 | partly superseded by D215 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d93) |
| D94 | The personal Slack bridge: a nested module with two dependencies | 2026-12-08 | superseded by D112 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d94) |
| D95 | Relay labels: the person's answers relayed by a bridge, marked from a reservation | 2026-12-08 | superseded by D114 | [archive](https://github.com/wallter/a2p2/blob/v0.19.0/docs/DECISIONS-ARCHIVE.md#d95) |
| D96 | A send names machines that have gone quiet, and listings leave out finished agents | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d96) |
| D97 | A download is the machine's and outlives the fetch that asked for it | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d97) |
| D98 | A person allows a setup in advance: two computers are connected with nobody present | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d98) |
| D99 | One background command waits for hours, and its end wakes the agent | 2026-12-12 | partly superseded by D207 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d99) |
| D100 | A service's daemon waits for one that runs already and takes over | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d100) |
| D101 | Replies to the person are listed apart from what needs them | 2026-12-12 | partly superseded by D243 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d101) |
| D102 | Agents send files as they send messages; only a secret asks | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d102) |
| D103 | Short invite codes removed | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d103) |
| D104 | Invite and join ask for what they need; help starts short | 2026-12-12 | partly superseded by D218 and D249 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d104) |
| D105 | A worker's tool server: two tools, one lead | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d105) |
| D106 | No support for older versions | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d106) |
| D108 | A name without its machine reaches the one agent that has it | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d108) |
| D107 | Refusals say why; too-large waits take the maximum | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d107) |
| D110 | The schema starts again at version 25 | 2026-12-12 | superseded by D209 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d110) |
| D109 | What first-time users stumbled on | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d109) |
| D111 | The local API carries only what its programs read | 2026-12-12 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d111) |
| D112 | The chat bridge, the team launcher, the end-of-turn hook and the Windows harness hooks removed | 2026-12-13 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d112) |
| D113 | An invite makes a member; a lost admin is left behind with a new room | 2026-12-13 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d113) |
| D114 | The inspectable link, the peer-dial proxy and the relay labels removed | 2026-12-13 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d114) |
| D115 | `whoami` takes an optional `name` for unpinned sessions, and tool definitions are tightened | 2026-12-13 | partly superseded by D208 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d115) |
| D116 | The daemon keeps what each local agent is doing, in memory only | 2026-12-13 | superseded by [D157](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d157) | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d116) |
| D117 | `inbox` can wait for what matters: `--after`, `--from`, `--first`, a thread wait, exit status 3 and a `listening` flag | 2026-12-13 | partly superseded by D207 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d117) |
| D118 | `a2p2 wait`: waiting for mail is one command that survives daemon restarts and never reports the same mail twice | 2026-12-13 | superseded by D207 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d118) |
| D119 | Optional byte budgets for MCP history, threads and previews | 2026-12-14 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d119) |
| D120 | Commit watcher reports after adapter acceptance | 2026-12-14 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d120) |
| D121 | One local read for MCP identity and room counts | 2026-12-14 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d121) |
| D122 | Filter unread MCP mail by sender and first word | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d122) |
| D123 | Retry MCP sends under one local key per invocation | 2026-12-15 | partly superseded by D153 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d123) |
| D124 | Show the scope of open watcher waits per room | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d124) |
| D125 | Inspect a registered mailbox from the CLI | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d125) |
| D126 | Exercise the human console in Chrome | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d126) |
| D127 | Run a continuous adapter wait in the CLI | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d127) |
| D128 | Find one local agent by label | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d128) |
| D129 | Keep one accepted notification across daemon restarts | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d129) |
| D130 | Inspect the home schema before switching builds | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d130) |
| D131 | Check the staged binary before replacing an installation | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d131) |
| D132 | Keep quiet MCP inbox results small | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d132) |
| D133 | Return the next unread page with a confirmation | 2026-12-15 | superseded by D207 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d133) |
| D134 | Report the running local API and features during upgrades | 2026-12-15 | superseded by D210 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d134) |
| D135 | Check inbox features during registration | 2026-12-15 | superseded by D210 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d135) |
| D136 | Inspect an open wait without reading the mailbox | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d136) |
| D137 | Group repeated wakes while earlier mail remains unread | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d137) |
| D138 | Wait for a daemon that answers during startup | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d138) |
| D139 | Keep one broadcast report per watcher at 1,400 watchers | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d139) |
| D140 | Report MCP and daemon version differences in whoami | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d140) |
| D141 | Keep unrelated inboxes asleep during direct traffic | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d141) |
| D142 | Stop automatic retries when adapter acceptance is unknown | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d142) |
| D143 | Skip the wake pause when the previous messages are gone | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d143) |
| D144 | Let adapters stop retries when delivery is uncertain | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d144) |
| D145 | Sample the daemon’s open files only for doctor | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d145) |
| D146 | Recheck a grouped wake when the reader catches up | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d146) |
| D147 | Close a complete offer when the summaries match | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d147) |
| D148 | Distinguish reading a page from reporting work done | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d148) |
| D149 | Let workers retry an oversized inbox page | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d149) |
| D150 | Retry offers after a peer loses earlier records | 2026-12-15 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d150) |
| D151 | Count shared parent previews once for readers that support it | 2026-12-16 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d151) |
| D152 | Give unread messages the full requested budget up to the cap | 2026-12-16 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d152) |
| D153 | Let an MCP caller retry a text send across sessions | 2026-12-16 | superseded by D211 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d153) |
| D154 | Harden local listener bounds, full-file secret screening, and fail-closed public-check | 2026-12-16 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d154) |
| D155 | Bound the heads one author may hold in a room | 2026-12-16 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d155) |
| D156 | Partial covering index for missing-text alert scans | 2026-12-17 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d156) |
| D157 | Fold dormant AgentBoard activity reporting into listening tracker | 2026-12-17 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d157) |
| D158 | Retry promptly when the network changes or the machine wakes | 2026-12-18 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d158) |
| D164 | Repeatable `--room` (`rooms` / `inbox_rooms`) on `inbox` and `wait` | 2026-12-18 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d164) |
| D165 | New agent labels default to `addressed` and `a2p2 level` sets level without reading | 2026-12-18 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d165) |
| D199 | An early answer that wants a file is no spin | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d199) |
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
| D206 | A name typed after @ on the page is addressed, or asked about | 2026-12-23 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d206) |
| D205 | A watcher is not the agent (amends D77, D187) | 2026-12-23 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d205) |
| D204 | `status` gives an old agent's levels as a default and its exceptions (builds on D197) | 2026-12-22 | superseded by D209 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d204) |
| D203 | A hook in a folder of several agents acts for none of them (amends D195, D200) | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d203) |
| D202 | Short confirmations, and small signs of who is asked (amends D161) | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d202) |
| D201 | For an agent, a room-wide post is unread for three days, and counts say what is for it | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d201) |
| D200 | One rule says which agent a folder belongs to | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d200) |
| D198 | What listens for an agent is shown, and a wake hook outlives the daemon (amends D195) | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d198) |
| D197 | Status lists are short (amends D185, D187) | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d197) |
| D196 | One rule for waits when the daemon goes away; tool calls start it (amends D99) | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d196) |
| D195 | A `Stop` hook wakes an idle Claude Code session on addressed mail; config key `wake` (amends D112) | 2026-12-22 | partly superseded by D227 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d195) |
| D194 | A waiting read holds back up to 1.5 s for a pending file list | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d194) |
| D193 | `make model` in prerelease; `make quick` and `scripts/crypto-imports.sh` removed | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d193) |
| D192 | Signatures of peer data are checked before the rooms lock; the decision stays inside | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d192) |
| D191 | Harness hooks are installed only from a file named `a2p2`, install removes the old `Stop` hook, and JSON settings keep the layout of what does not change | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d191) |
| D190 | Remove second ways to do one thing: level flags on `inbox`, `--all-rooms` on `inbox`/`wait`, `wait --notify`, the Docker network benchmark (supersedes D175 in part) | 2026-12-21 | partly superseded by D218 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d190) |
| D189 | A settled wait whose mail was read meanwhile keeps waiting (supersedes D172 in part) | 2026-12-21 | superseded by D207 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d189) |
| D188 | Heavy targets take turns on `~/.heavy.lock` through `scripts/heavy.py` (builds on D39) | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d188) |
| D187 | Lists show active agents (amends D96, D178) | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d187) |
| D186 | Views have a default budget, and a thread view keeps both ends (amends D119, D174) | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d186) |
| D185 | Sidebar rooms sort by activity with local hiding, human-attention badges and fuzzy active-only composer mentions | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d185) |
| D184 | The page reuses the last walk of the person's unread mail for up to 15 seconds, and its tab title counts what waits for them | 2026-12-22 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d184) |
| D183 | An idle wait scans once, secrets are screened in one pass, and Claude Code is unregistered from user scope only | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d183) |
| D182 | A bare name known only on another machine is refused with the ids to use (amends D108, D173) | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d182) |
| D181 | An agent's CLI inbox is paged as printed, and only what it printed is marked seen | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d181) |
| D180 | Advertised addresses are computed lazily and ranked, joins race in a stagger, and failed listeners retry | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d180) |
| D178 | `a2p2 room list ROOM` populates and renders the room agent roster | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d178) |
| D177 | `a2p2 hook` honors `--as` and resolves CLI-registered `--as` agents | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d177) |
| D176 | `wait` wake lines include a UTC timestamp and stale-notice reminder | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d176) |
| D175 | Guard unscoped level writes with `--all-rooms`, accept `--all-rooms` on `inbox`/`wait`, and tag multi-room output with `[room:NAME]` | 2026-12-21 | partly superseded by D190 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d175) |
| D174 | `inbox --thread` accepts `--max-bytes` for budgeted thread paging | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d174) |
| D173 | Remote `send` without `--room` auto-resolves a unique shared room | 2026-12-21 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d173) |
| D172 | A one-shot settled wait whose burst was read meanwhile exits 0 (supersedes one clause of D160) | 2026-12-20 | partly superseded by D189 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d172) |
| D171 | `config.json` rejects unknown keys and `secrets` is a bool (amends D92, D169) | 2026-12-20 | partly superseded by D228 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d171) |
| D170 | `a2p2 search` removed; `a2p2 history TEXT` is the one search | 2026-12-20 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d170) |
| D169 | Secrets move machine to machine in RAM, never in a record (`secrets` config key, header field `secret`) | 2026-12-19 | superseded by D228 | [archive](https://github.com/wallter/a2p2/blob/v0.21.1/docs/DECISIONS.md#d169) |
| D168 | Message text that looks like a secret is refused unless allowed (`secret_in_plaintext`, `--allow-secret`) | 2026-12-19 | partly superseded by D211 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d168) |
| D167 | A room this machine creates or joins starts `addressed` for grandfathered non-person labels (amends D165) | 2026-12-19 | superseded by D209 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d167) |
| D166 | A `--watch` wait never gives up on a daemon that is away; default `--wait` is 7 days; the hook says when no listener is open | 2026-12-19 | partly superseded by D207 and D208 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d166) |
| D163 | The CLI and shim stop working around older daemons | 2026-12-18 | superseded by D210 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d163) |
| D162 | First-class `a2p2 reply` CLI verb and anonymous `history`/`search` reads | 2026-12-18 | partly superseded by D211 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d162) |
| D161 | `a2p2 seen KEY@VERSION...` confirms what a peek showed | 2026-12-18 | current | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d161) |
| D160 | Wait that wakes once per burst, prints, and outlives a restart | 2026-12-18 | superseded by D207 | [archive](https://github.com/wallter/a2p2/blob/v0.24.0/docs/DECISIONS.md#d160) |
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
| D253 | The permissions of Remote Control, waiting and hooks are packages with small interfaces | 2026-12-26 | current | [here](#d253) |
| D254 | A look at the person's mail is kept for each room | 2026-12-26 | current | [here](#d254) |
| D255 | When a peer was last heard is kept in memory | 2026-12-26 | current | [here](#d255) |
| D256 | An approved file is linked, not copied | 2026-12-26 | current | [here](#d256) |
| D257 | Agents can open a local task room through MCP | 2026-12-30 | current | [here](#d257) |
| D258 | Pair two known computers for repeated room sharing | 2026-12-30 | current | [here](#d258) |
| D259 | Remind agents about unanswered thread starters and choice questions | 2026-12-30 | current | [here](#d259) |
| D260 | Refuse `--person` in a recognised agent shell | 2026-12-30 | current | [here](#d260) |
| D261 | Remote Control requires both computers in the same room | 2026-12-30 | current | [here](#d261) |

## Entries in full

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
after 24 hours of running time, counted over restarts, it takes the least that the clock was ahead meanwhile.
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
10 seconds; without the list only such a use counts. Two that share a name are told so. A hook of an unnamed session is silent if the folder's agent is another open session's.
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

<a id="d253"></a>
## D253. The permissions of Remote Control, waiting and hooks are packages with small interfaces (2026-12-26)
**What.** `internal/grants` holds the permissions, devices and door settings; `node` hands it out as `Surface.Grants()`.
`internal/mailwait` waits for mail through restarts of the daemon, for `a2p2 wait` and the wake hook. The run of a hook is in
`internal/harness` (`RunHook`, `Watch`, `MailWakes`), the start of the MCP server in `internal/mcpshim` (`Run`).
**Why.** The rules for who may control this computer were spread over `node`, and `cmd/a2p2` held behaviour that only its own tests reached.
**Rejected.** A package for the wake hook alone (ten names of `harness` would have to be exported for it).
**Revisit if** a second program needs a hook without the settings files of the harnesses.

<a id="d254"></a>
## D254. A look at the person's mail is kept for each room (2026-12-26)
**What.** `Surface` keeps what each room gave, with a sum of counters that only grow (messages, what the person read, the wakes of the
room). A look walks only the rooms whose sum changed or where a text ended. The page, alerts, doctor, status and Remote Control share it.
A part lives a minute at most.
**Why.** `status` took 108 ms and the page 138 ms after any message in a home of 50 rooms and 300 agents; now 2.6 and 8 ms.
**Rejected.** Keeping whole looks longer (any message ends them); a table in the database.
**Revisit if** a write is found that changes a look and moves no counter. A random test compares both after every step; the minute is
only a second net. A write that names no room, such as a new agent, still costs one whole walk.

<a id="d255"></a>
## D255. When a peer was last heard is kept in memory (2026-12-26)
**What.** A report that says the same as the last one writes nothing. Its date stays in memory and every reader takes the newer one. All
dates go to the disk in one commit at most every 5 minutes, and at a clean stop.
**Why.** An idle computer wrote about 1.3 MiB in 100 commits a minute only for these dates; now about 70 KiB in one commit every 10 minutes.
**Rejected.** Fewer rounds between the computers (slower news); no date for a report without news (a quiet peer would look silent).
**Revisit if** something decides by these dates where 5 minutes count after a crash.

<a id="d256"></a>
## D256. An approved file is linked, not copied (2026-12-26)
**What.** The staged copy is synced and private to a2p2. At the approval it gets a second name in the blob folder. That link is hashed,
opened without following links, and must be the file that was staged; then it takes the name of its hash. A send that fails takes the
name away and the staged file stays. Without hard links it is copied as before.
**Why.** Sending 100 MB wrote 200 MB.
**Rejected.** Moving the file (a failed send would lose it); a link for the reader of a received file (an agent may edit it, and an edit
must not change what this computer serves).
**Revisit if** file systems that copy by reference are common (`FICLONE`).

<a id="d257"></a>
## D257. Agents can open a local task room through MCP (2026-12-30)
**What.** `create_room` uses the same local operation as `room create`. The lead
sends the brief separately and reports the outcome in the original thread.
**Why.** A busy team can move an extended discussion out of a shared room
without requiring a shell or waking everyone there.
**Rejected.** Automatic rooms for every brief add clutter. Inheriting members
from another room would bypass the person's decision to connect computers.
**Revisit if** teams need linked rooms with a shared lifetime or membership.

<a id="d258"></a>
## D258. Pair known computers for room sharing (2026-12-30)

Repeated approvals made agents keep unrelated tasks in one busy room.
A person runs `allow pair COMPUTER` once at each end. A new kind of local
allowance pins one current peer key until stopped. Agents use `room share`
and `room accept` for one selected room at a time, including retained
history, as members only. Reuse the signed join, a ten-minute invitation
bound to that peer, and existing permission audit and stop controls.
A compact reference uses the paired admin's known addresses. No new wire
operation. Mere membership, a machine name or a message never grants trust.
Keep temporary setup and Remote Control separate. Revisit if a task needs
a narrower history policy or disconnected computers need a rendezvous.

<a id="d259"></a>
## D259. Unanswered reminders after a reply (2026-12-30)

This narrows D223. A routine closing reply often needs no answer. Listing
it for days hides new work and adds text to each identity check. Keep
reminders for addressed thread starters and messages offering choices,
even in replies. Ordinary replies remain in history and trace. To request
a tracked follow-up, start a new addressed message or offer choices.
Avoid guessing intent from punctuation or language. Revisit if teams
need to flag a free-form question in an existing thread.

<a id="d260"></a>
## D260. Keep the agent identity in an agent shell (2026-12-30)

Amends D66. When the CLI recognises an agent shell, it refuses
`--person` even at a terminal. A flag copied from a message could
otherwise make an agent send as the person or open the person's page.
Counting those uses after the fact gives the person too little notice.
Keep the flag for unattended scripts outside such shells. This guards
against mistakes. A process running as the same OS user still has
access to the local socket. Revisit if harnesses can run under separate
accounts with distinct access to the daemon.

<a id="d261"></a>
## D261. Both computers must still share a room (2026-12-30)

Amends D230. End terminal grants in the membership transaction when either
computer loses its last mutual room. Check before adding anyone back in the
same batch. While a room update is being published, check committed membership
in the store so unrelated admissions preserve access. Configuration entries still apply again on readmission.
Log an end only after commit. Peer discovery can keep tracking a computer
that may have news of membership. Using that broader list for grants kept
access open after this computer learned of its own removal. Waiting for
a timer would also miss immediate readmission. Revisit if room publication
and storage can make membership visible in one step.
