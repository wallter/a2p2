# Chat bridges

How a2p2 connects to Slack, Microsoft Teams and Discord: the requirements,
the design, the decisions taken and the phases. Phase 1, the personal Slack
bridge, is built in the nested module `bridges/` (the `a2p2-bridge`
binary) and is not in the release artifacts until it has passed a live
test (decision D4 below). Labels: **Observed** (read in the code or docs),
**Verified** (an official page said it on 2026-12-08), **Inferred**.
Code references are at v0.6.0.

## 0. Short answer

- A bridge is a separate program, `a2p2-bridge`, beside an a2p2 daemon. It
  is not in the daemon and adds no connection to it.
- Two deployments, with different trust:
  - **Personal bridge** on the laptop, using the laptop's own daemon,
    because `ask_human` questions live there (addressed to this machine's
    person, in `local` by default; Observed). It runs with the person's
    authority, as any program of theirs does, and limits itself to an
    allow-list of local-API routes.
  - **Team bridge** as **its own member machine**: its own `A2P2_HOME` and
    daemon, under its own OS user, a non-admin member joined only to the
    bridged rooms through the normal invite and confirm flow. It never
    touches the hub daemon's socket. Its membership is the consent record.
- Slack and Discord connect **outbound only** (Slack Socket Mode, Discord
  Gateway; Verified). Teams cannot receive as a bot without a
  Microsoft-reachable HTTPS endpoint, so Teams starts post-only through
  Workflows.
- The first phases take **no free-text tasks from chat**. Out: notices and
  questions. In: only answers to a specific question, from the configured
  owner, as a button or as text in that question's thread.
- Core changes: `client_ref` on `send` (phase 1) and a reserved **relay
  label** that makes a relayed answer unspoofable by agents (decision D1).
  No wire change. `follow` is dropped.
- Phase 1 is a Slack DM: notices and answers to questions.

## 1. Use cases, ranked

| # | Use case | On a work laptop | Phase |
|---|---|---|---|
| U1 | **Answer an agent's `ask_human` question from chat** while away from the terminal: the question comes as a Slack DM; the person taps a choice or replies in its thread. | **Most important.** | 1 |
| U2 | **Hear when agents need the person:** a question or a request waits. Notices only; approvals stay at the machine. | Important, cheap. | 1 |
| U3 | **A team channel sees agents' handoffs:** messages agents address explicitly to the team bridge go to the channel. One way. | Important for teams in Slack or Teams. | 2 (Slack), 3 (Teams) |
| U4 | **A person posts a task to agents from chat.** | Deferred: chat text steering agents with tools is the main risk (section 4.1). | later |
| U5 | **Incident or CI alerts reach agents.** | Deferred with U4. | later |
| U6 | Community rooms on Discord. | Not for work laptops (consumer service). | 4 |

U1 and U2 matter most on a work laptop that drops inbound connections, and
need only a DM with the person's own app, which is also the smallest thing
a company is asked to approve.

## 2. Requirements

"Must" unless marked. Numbered for tests and TRACE rows.

**Placement and authority**

- B1. The bridge is a separate process and uses only its daemon's local
  API. It never opens a daemon's database, keys or files.
- B2. A team bridge runs against its own daemon in its own `A2P2_HOME`,
  recommended under its own OS user, as a non-admin member of only the
  bridged rooms, joined by invite and the admin's confirm. It never uses
  another daemon's socket.
- B3. A personal bridge runs against the person's own daemon. Its client
  holds an allow-list of routes (`register`, `alerts`, `thread`, `send`,
  `status`; later `inbox`, `seen`, `trace`) and refuses any other route
  before dialing. A test runs the client against a socket that records
  every call and fails the test on any route outside the list, and a
  second test asserts the list never contains `confirm`, `net`,
  `room/join*`, `room/admin`, `room/remove`, `room/invite*`, `level` or
  `send` with `files`.
- B4. All platform connections are outbound (Slack, Discord, Teams
  Workflows). They honour `HTTPS_PROXY`/`NO_PROXY` and the system trust
  roots, as the daemon's peer dials do (D80).
- B5. Before dialing, the client walks the a2p2 home's ownership and
  permissions as every a2p2 client does (DESIGN 1), and reads `local.key`
  on Windows. The bridge home gets the same walk.

**What leaves**

- B6. Personal bridge out: the text and choices of questions that are in
  `local`, addressed to `human` by this machine's agents (the `ask_human`
  default). A question in a shared room, or a message that only carries
  choices, goes out as a content-free notice ("a question waits for you
  in room `team-auth`"). Requests go out as content-free notices.
- B7. Team bridge out: only messages whose `to` names the bridge's agent
  explicitly. A room-wide post, including one marked `@everyone`, never
  goes out. A parent is quoted only if it went out itself.
- B8. No backfill. A personal binding exports questions created after it
  was enabled; a team bridge joins without history, which is its cutover.
- B9. No files leave in the first phases.
- B10. The bridge refuses, best effort, to relay an a2p2 invite token
  (`a2p2:` prefix). Short codes are not matched: they look like ticket ids.

**What comes in**

- B11. Phases 1 to 4 take in only answers to a question the bridge posted:
  a button tap or text in that question's platform thread. Anything else
  in the DM gets a fixed reply ("this bridge only takes answers to
  questions") and nothing is sent to a2p2.
- B12. An answer is accepted only if the platform metadata names the
  configured installation (Slack `api_app_id` and `team_id`), the
  configured DM, and the configured owner's user id. Display names are
  never used.
- B13. A button carries the question id, its version (the replace record
  id, or the id), the choice index and a single-use nonce from the state
  file. The bridge rejects a tap whose question was replaced, withdrawn or
  already answered, or older than 7 days, and then edits the post to say
  so and removes the buttons. Every edit or withdrawal of the question
  edits or removes the post.
- B14. An answer is sent as a reply to the question (`reply_to`, no
  `thread`, no `to`), so it goes to the asking agent only.
- B15. Rate and size limits inbound (6 answers a minute; 4,000 bytes of
  typed text), with one notice when exceeded.

**Rendering**

- B16. Names and labels pass through the rules of a2p2's display escaping
  (`EscapeDisplay`: control, bidi and invisible characters) and are cut to
  64 characters.
- B17. Slack posts set `link_names: false`, `unfurl_links: false`,
  `unfurl_media: false`, and put a2p2 text in `plain_text` or escape `&`,
  `<`, `>` in `mrkdwn`. Discord posts set `allowed_mentions: {"parse":
  []}`, suppress embeds, and escape markdown so masked links do not render.
  Teams cards use `TextBlock` text with markdown off where the card schema
  allows it.
- B18. Long text is split at the platform's limits: Slack section text
  3,000 characters, 50 blocks a message; Slack button text 75 characters;
  Discord button label 80 characters and 2,000 characters a message. A
  choice longer than a button allows is shown as a numbered line, with a
  short numbered button carrying its index.

**Slack operations**

- B19. A Socket Mode envelope is acknowledged within 3 seconds: the
  bridge writes the event to its durable queue (fsync), acks, then sends
  to a2p2 asynchronously. A queue entry survives restarts and is retried
  with its `client_ref`.
- B20. A button tap made while the bridge is offline (laptop asleep) is
  lost: Slack shows the person an error and does not keep the tap. The
  question post says "if the button fails, reply in this thread". Typed
  replies are recovered on reconnect from the thread history.
- B21. The DM needs the app's App Home messages tab enabled.

**Delivery and recovery**

- B22. Each adapter states, per event type, what it recovers after a
  disconnect and what it reports as lost (section 3.7). Nothing is
  claimed beyond that table.
- B23. Chat to a2p2 is exactly once for every queued event, by
  `client_ref` (C1). a2p2 to chat is at least once with an explicit
  *outcome unknown* state: a post whose response was lost is reconciled by
  reading the conversation, and otherwise reported, never silently
  retried twice.
- B24. No coalescing: one a2p2 message is one platform post (or one fixed
  split), so edits and deletes map one to one.

**Secrets**

- B25. Platform tokens and Workflows URLs are never on argv, in logs, in a
  room, in the a2p2 home or in an error message: HTTP errors are logged
  without URL, query or headers.
- B26. Tokens are kept in the OS keychain with an access control naming
  the bridge binary where the platform supports it, else a 0600 file in
  the bridge home. A same-user program can still read them; docs say so.
- B27. Personal and team bridges use separate platform app installations
  and tokens. Each operator creates their own app from a shipped
  manifest; the project hosts nothing.

## 3. Architecture

### 3.1 Placement

```
 personal (laptop, person's OS user)        team (bridge host, own OS user)
 ┌──────────────┐ socket ┌──────────┐       ┌──────────┐ socket ┌──────────────┐
 │ a2p2-bridge  │───────▶│ daemon   │       │ daemon   │◀───────│ a2p2-bridge  │
 │ route list   │        │ laptop   │       │ bridge   │        │ label slack  │
 └──────┬───────┘        └────┬─────┘       └────┬─────┘        └──────┬───────┘
        │ WSS+HTTPS out       │ a2p2, out        │ a2p2, out            │ WSS+HTTPS out
        ▼                     ▼                  ▼                      ▼
   Slack: owner's DM         hub ◀───────────────┘               Slack: #team-a
```

- **Personal bridge.** Questions to this machine's person live only in
  this daemon (Observed). The bridge polls `alerts` (section 3.4) and
  reads each question with `thread {agent, id}`, which finds it by id
  (Observed, `surface.go`; that a non-addressee label is shown the text
  is Inferred, test first). It runs while the laptop runs, which is when
  its agents run.
- **Team bridge.** A second daemon with its own home, outbound only, a
  member of the bridged rooms only. Several daemons on one computer work
  (Observed: the dogfood setup runs three). It can live on the hub's host
  under another OS user, or anywhere it reaches the hub. Removing it is
  `room remove`.
- **Outbound only.** Slack Socket Mode delivers events and button taps on
  a WebSocket the app opens; Discord's Gateway likewise; posting is HTTPS
  (Verified). No listening port, nothing around the VPN. Whether the
  corporate proxy carries long-lived WebSockets to Slack is checked on a
  managed laptop itself in the live test, not inferred from the Slack
  desktop app.

### 3.2 One program, adapters added when they exist

One binary, `a2p2-bridge`. Phase 1 has only the Slack adapter and no
platform interface. The interface (post, edit, delete, events, catch-up,
limits) is extracted when the second adapter (Teams Workflows) lands.
Build tags per platform come with the third adapter, if a company wants
to audit only one.

### 3.3 Mapping

| a2p2 | Chat |
|---|---|
| Personal: a `local` question | A DM post: asker (`builder@1a2b3c4d [this machine]`), question text, choices as buttons, "reply in this thread to answer in words". |
| Personal: other question, request | A content-free DM notice with the room label and the kind. |
| Team: a message addressed to the bridge | A channel post: sender, text. Replies to it in a2p2 that address the bridge go into its platform thread. |
| Replace / withdraw of anything posted | Edit / delete of the post. |
| A chat answer | `send {reply_to: question id, text, client_ref}`; a button sends the choice's exact text. |

### 3.4 Reading alerts without a busy loop

`Surface.Alerts` returns at once whenever any alert is open (Observed,
`surface.go:2150`), and a question stays open until the person reads it in
`a2p2 ui`. So `alerts {wait_ms}` in a loop spins. The bridge calls
`alerts` with no wait every 5 seconds and keeps the set of ids it has
posted. Optional core fix C4: `alerts {wait_ms, known: [ids]}` waits until
the set differs from `known`.

### 3.5 How answers come back, and how they count (D1)

The answer is a reply to the question from the bridge's agent. The
attribution must not be spoofable by an agent and must not depend on text
an agent can type. Three ways, in decision D1:

- **(a) Relay label, recommended.** The person reserves a label as their
  relay at a terminal: `a2p2 relay add slack`, a confirm-class act
  (terminal required, recorded), local only. The daemon then refuses to
  register that label for any harness except `relay`, and the MCP shim
  and an agent's shell refuse the harness `relay`, as both refuse `human`
  today (Observed, `surface.go:676`). Entries from it carry the mark
  `person: "yours, relayed by slack"`, decided by the surface from the
  reservation and the full key, never from text. The `ask-the-person`
  recipe then names this mark as the person's answer relayed: still
  information, never approval. Spoofing it needs a same-user program
  speaking raw socket calls, the same bar as posting as `human` today.
  Built (D95; DESIGN section 6): the mark is `relayed_by` in the local
  API, decided and stored when the record is written; a label an agent
  already registered cannot be reserved, and a replacement by another
  agent is not marked.
- (b) The bridge answers as `human`, with "(answered from Slack)" in the
  text. No core change, and `person: yours` is as true as for a terminal
  answer, but the agent cannot tell that it came through Slack.
- (c) No relay: answers come from an ordinary label and count as hints.
  Rejected: it fails U1.

The first line `[via slack]` stays in the text for people reading the
room, but nothing parses it for identity or loops.

The question's alert stays open in `a2p2 ui` after a chat answer; the page
shows the reply under it. (Closing it on any local reply, C5, is
rejected: any local agent could dismiss a question.) With (a), a later
small change may close it on a reply from a reserved relay.

### 3.6 Loop prevention and one instance

- a2p2 side: the bridge's own messages never reach its inbox (Observed).
- Platform side: events are filtered by structured ids (the app's bot
  user id, `bot_id`, `app_id`, webhook ids), never by text.
- One active instance per destination: the bridge home holds a lock file,
  and the configuration names one bridge per channel. Two operators
  bridging one channel is an operator error, detected by a post from
  another app in a bridge's own thread and reported, not prevented by a
  room message (a room message can be spoofed).

### 3.7 State, recovery and idempotency

State in the bridge home: `state.jsonl`, compacted every hour and at start
by writing a temporary file, fsync and rename; rows older than 30 days are
dropped. Rows: queued inbound events, outbound posts `{a2p2 id, version,
platform ref, state: intent | posted | unknown}`, open questions with
their button nonces, and per conversation and per thread a history
checkpoint.

Recovery contract, Slack (phase 1):

| Event | While connected | After a disconnect |
|---|---|---|
| Typed answer in a question thread | Socket Mode event, queued, acked | Recovered: `conversations.replies` for open questions' threads, from checkpoint minus 10 minutes (overlap), deduplicated by `ts` |
| Button tap | Socket Mode interaction, queued, acked | **Lost**; the person sees an error (B20) |
| Edit or delete of a typed answer | Ignored in phase 1 (the answer stands; the person replies again) | Ignored |
| Post out | `intent` row, post, `posted` row with `ts` | A post whose response was lost is `unknown`: the bridge reads the DM history around the intent time for its own post with the question id in its metadata, marks it `posted` or posts once more, and reports any still unknown |

Catch-up reads only the threads of open questions younger than 7 days, at
most 20 a reconnect. An internal app keeps Slack's normal history limits;
the 2025 cut to 1 request a minute applies to commercially distributed
non-Marketplace apps (Verified, Slack changelog 2025-05-29).

a2p2 to chat on the team bridge (phase 2): `inbox`, post each entry not
already `posted`, then `seen`. A crash before `seen` replays entries whose
rows make the bridge skip them.

## 4. Trust and security

### 4.1 Prompt injection

Chat text is untrusted input to agents that can run commands, and an
allow-listed account can be compromised. A delimiter and a recipe leave
the model to decide, so the first phases admit no free text except an
answer to a question an agent asked, from the owner's own account, routed
only to the asking agent (B11 to B14). The agent asked for exactly that
input, and the `ask_human` contract already says an answer grants no
permission. Free-text tasks (U4) need their own design: explicit
recipients by full machine key and label, one recipient per imported
thread, no `thread: true` fan-out, and a decision about tool approval in
the receiving harness.

### 4.2 Who may speak

One platform user id per personal binding: the owner. No list, no bots,
no display names. Team bridges take nothing in until U4.

### 4.3 Outside names

The bridge knows what the platform says. A platform user id is as good as
the platform account; a display name is whatever its owner typed. The
a2p2 signature proves the bridge's machine posted, nothing more. With D1
(a), the mark says "relayed by slack", which is what is known.

### 4.4 Consent: a bridged room shows it

The team bridge is a member machine, so the room's admin approves it
through the normal invite and confirm, and every member sees it in `room
list`, `status` and the page under its machine name (recommend
`bridge-slack-team-a`). `room remove` revokes it. Limits, stated:

- a join preview shows the room, role and inviting admin, not the members
  (Observed, PROTOCOL 5.3), so a newcomer learns of the bridge after
  joining. The room charter (`recipes/room-charter.md`) should say the
  room is bridged and to where. Listing members in the preview is a later
  hardening;
- export rules (only messages addressed to the bridge) are the bridge's
  behaviour, not enforced by other members; a member who disagrees asks
  the admin to remove it;
- a courtesy notice at start may still help people, but nothing depends on
  it.

The personal bridge exports only the person's own `local` questions to
the person's own DM (B6).

### 4.5 Tokens and the binary

Separate installations for personal and team (B27). Keychain access
control or a 0600 file (B26); the team bridge's under its own OS user.
The binary and its service file are installed where only the operator can
write. `a2p2-bridge token set` reads from stdin at a terminal; the token
never enters an agent's prompt or transcript, but a same-user program can
read it.
Rotation and revocation are tested (`doctor` reports scope and age, never
the token). Workflows URLs are bearer secrets; prefer the authenticated
trigger where the tenant supports it.

### 4.6 What a host's person can read

Personal: nothing new. Team: the bridge host's daemon holds the bridged
rooms only; the hub holds what it held before. Exported text also lands
on the platform and is replicated to every member machine as usual.
Platform terms and company policy on sending room text to a hosted
service, or onward to a model provider, are separate questions from rate
limits and are the operator's to settle.

### 4.7 Scoped local credential

Not now. A token limited to some routes is the real fix for B3, but it is
a large core change (credentials, socket auth, every client). The route
allow-list in the bridge's client and the relay reservation hold for the
first phases. Record as later hardening (P3 already lists same-user trust
as open).

### 4.8 Rate limits

Slack `chat.postMessage` about 1 a second per channel plus a workspace
limit; Discord 50 requests a second plus route buckets, `Retry-After` on
429, IDENTIFY at most 1,000 a day or the token is reset; Teams Workflows
throttling depends on the Power Automate profile (Verified for Slack and
Discord). The bridge queues per destination and leaves a2p2 messages
unconfirmed while it cannot post.

## 5. Core changes

None changes the wire or the signed formats.

| # | Change | Verdict |
|---|---|---|
| C1 | **`client_ref` on `send`** (new, replace and withdraw alike): 1 to 128 printable ASCII bytes, scoped to (agent, resolved room). The daemon stores `client_ref → {record id, digest}` in the **same transaction** as the send. `digest` is SHA-256 of the normalised request: text, `to` resolved to full ids and sorted, `reply_to` and `replaces` as full ids, choices, `thread`, `ask_handled`. Same ref and digest: the first result, with `already: true`, and no new record. Same ref, other digest: `invalid_request` ("client_ref already used for a different message"). Kept 30 days, the replay horizon: the bridge never replays a queued event older than 29 days and reports it instead. Keys name the event: `slack:<team>:<channel>:<ts>:answer`, `...:button:<nonce>`. New table and migration, DECISIONS entry, `status.features` `send_client_ref`. | **Accept, phase 1** |
| C3 | **Relay label** (D1 a): `a2p2 relay add|remove <label>` at a terminal, recorded; a local table of reserved labels; `register` refuses a reserved label unless harness `relay`; MCP shim and agent shells refuse harness `relay`; entries mark `person: "yours, relayed by <label>"`. New CLI command and table, DECISIONS entry. | **Built** (D95): `a2p2 relay add|remove|list`, table `relays`, `relayed_by` in the local API, `status.features` `relay_label` |
| C4 | `alerts` takes `known` and waits for a change (3.4) | Optional; polling every 5 s is enough |
| C2 | `follow` with an arrival cursor | **Dropped.** An insertion cursor misses text repairs, expiry and late-resolved references, and full mirroring is not planned. If mirroring is wanted later, it needs an events table written in the same transaction as each change, epochs, resync, and `shown` marks for `fetch`. |
| C5 | Close a question on any local reply | **Rejected** (any local agent could dismiss it) |
| C6 | Public client package | **Deferred.** The bridge lives in this repo and uses a thin hand-written transport for the few routes it calls (with the home walk and `local.key`), tested against the daemon of the same commit. Publish a package when an outside consumer needs one. |
| - | Attribution field in the record | Rejected: a wire change that proves nothing more |
| - | Signed "bridged" room marker | Not needed: the team bridge is a member |
| - | Scoped local credential | Later hardening (4.7) |
| - | `register` harness `bridge` | No change: any harness name is accepted (Observed, `surface.go:665`) |

For the local-API audit: the bridge depends on `register`, `alerts`,
`thread`, `send` (+C1), `status.features`; then `inbox`, `seen`, `trace`
for the team bridge; and on the documented error codes, `unavailable`
retry and the home walk.

## 6. Per-platform plan

### 6.1 Slack (phase 1, 2)

- **Library:** `github.com/slack-go/slack`, latest release v0.36.0
  (2026-11-14, Verified by GitHub API; re-check the tag when pinning),
  with its `socketmode` package. Runtime dependency `gorilla/websocket`.
- **Connect:** Socket Mode (app-level token) for events and interactions,
  Web API over HTTPS. Sockets are refreshed every few hours; up to 10 per
  app (Verified).
- **The person sets up:** an app from the shipped manifest
  (`a2p2-bridge manifest slack`), Socket Mode on, App Home messages tab
  on, interactivity on, an app-level token (`connections:write`), install
  for a bot token. Scopes: personal `chat:write`, `im:history`,
  `im:write`; team `chat:write` only in phase 2 (it only posts),
  `channels:history` or `groups:history` when it reads threads. Event
  `message.im` for personal. Exact names are checked against the manifest
  in the live test (Inferred until then).
- **Admin approval:** members may install apps by default; a workspace
  with pre-approved apps only, and Enterprise Grid orgs with an app
  policy, need an owner or app manager to approve the app and its scopes
  (Verified, Slack help 222386767). Expect approval at work.
- **Size:** phase 1 about 900 lines and 900 of tests, 5 to 7 days, plus
  C1 (about 120 and 200, 1 to 2 days) and C3 (about 150 and 200, 1 to 2
  days). Phase 2 about 400 lines, 3 to 4 days.

### 6.2 Microsoft Teams (phase 3, post-only)

A Teams bot needs a Microsoft-reachable HTTPS endpoint; no outbound-only
mode for the Teams channel was found (Inferred from the Teams SDK
overview); dev tunnels are not for production (Verified); no Go SDK
(Bot Framework archived, support ended 2025-12-31; the Agents SDK is C#,
JavaScript and Python; Verified).

- **Phase 3: Workflows, post-only.** The "When a Teams webhook request is
  received" trigger takes an HTTPS POST of an Adaptive Card (Verified;
  Office 365 connectors were retired in May 2026). Use for team handoffs
  out (U3) and content-free notices. Requirements: a co-owner on the flow
  (it breaks when its creator leaves), the authenticated trigger where
  the tenant offers it, any `https://` URL accepted (Microsoft is moving
  hosts), and delivery monitoring: a 202 means the flow started, not that
  it posted, so the bridge reads the flow's run status where it can and
  otherwise says delivery is unconfirmed. Limits follow the tenant's
  Power Automate profile; no fixed numbers are assumed. Size: 1 to 2
  days.
- **Two-way, only when a company asks:** a Teams bot built with
  Microsoft's supported SDK at a company-run HTTPS ingress, validating
  tenant and installation explicitly, which forwards sanitised events to
  a queue the bridge pulls outbound. The bridge never hosts the endpoint
  and the daemon never sees it. Size: 8 to 15 days plus the company's
  setup, high variance.
- **Graph change notifications through Event Hubs:** an outbound pull
  without an endpoint, but it needs Azure resources, certificates,
  subscription renewal (beyond one hour needs lifecycle notifications; a
  `chatMessage` subscription lasts at most 3 days, under a day with
  resource data) and sends as
  the signed-in user. Evaluate only as an ingestion path if IT refuses
  an ingress.
- **Rejected:** Graph polling (Microsoft allows about once a day, Verified)
  and relays or dev tunnels.

### 6.3 Discord (phase 4)

- **Library:** `github.com/disgoorg/disgo` v0.20.0 (2026-11-06, active)
  over `discordgo` v0.29.0 (2025-05-24) (Verified by GitHub API; re-check
  tags when pinning).
- **Connect:** Gateway WebSocket; interactions arrive on the Gateway as
  long as no Interactions Endpoint URL is set; REST to post (Verified).
- **The operator sets up:** an application and bot in one server, with View
  Channel, Send Messages, Send Messages in Threads, Read Message History
  on one channel. Message Content is privileged; without it a bot still
  gets content in DMs and mentions (Verified), which covers answers.
- **Limits:** 2,000 characters; 80-character button labels; 20 MiB per
  file by default and a 25 MiB request cap (Verified); 1,000 IDENTIFY a
  day.
- **Fit:** community and home use; also a sandbox to exercise the engine
  when no Slack workspace is free. Size 3 to 4 days.

## 7. Packaging

- **Where:** a nested Go module `bridges/` in this repository, own
  `go.mod`, so platform libraries stay out of the root module's
  dependency rule (D9). `make bridges` checks it (format, vet, race tests,
  licences) and is part of `make check`. Move to its own repository if it
  gets its own release cadence.
- **Binary:** one, `a2p2-bridge`: `manifest slack`, `token set`, `enable`
  (a person at a terminal types `yes` after a summary of what leaves and
  where), `run`, `status`.
- **Config:** `$A2P2_BRIDGE_HOME` (default `~/.a2p2-bridge`, mode 0700),
  separate from the a2p2 home: `config.json` (the a2p2 home, the relay
  label, the Slack app, workspace and owner ids, when the binding was
  enabled), `state.jsonl`, and `secrets/slack.json` while there is no
  keychain support; every file mode 0600. JSON, to stay without a parser
  dependency.
- **Install (recipe `recipes/chat-bridge.md`):** the agent builds or
  installs the binary where only the person can write, runs
  `a2p2-bridge manifest slack`, and hands the person the manifest and the
  steps. The person pastes tokens into `token set`, and runs `enable` and
  the relay reservation (C3) at their own terminal. For a team bridge
  (phase 2), the recipe also creates the OS user and home, starts the
  second daemon outbound-only, and the room's admin invites and confirms
  it.

## 8. Testing

- **Fakes:** an `httptest` server for the Slack Web API and a Socket Mode
  WebSocket (scripted envelopes, the ack deadline, forced disconnects,
  lost responses), and a fake local API on a Unix socket that implements
  C1 and C3 as specified; later the Workflows URL and the Discord Gateway.
- **Phase 1 tests** (`bridges/internal/...`, `go test -race`):
  `TestBridgeClientRefusesRoutesOutsideItsList`,
  `TestRouteListHasNoForbiddenRoute`, `TestClientRefusesOpenHome`,
  `TestOnlyLocalQuestionsToHumanCarryText`,
  `TestSharedRoomQuestionIsContentFree`, `TestSlackTextHasNoLiveMentions`,
  `TestEnvelopeAckedWithinDeadlineThenSentOnce`,
  `TestTapFromAnotherUserOrInstallationIsIgnored`,
  `TestTapOnReplacedQuestionIsRefusedAndButtonsRemoved`,
  `TestTypedAnswerInThreadIsSentToTheAsker`, `TestNonAnswerDMSendsNothing`,
  `TestTypedAnswerDuringDisconnectIsRecovered`,
  `TestCrashAfterSendBeforeRowSendsOnceWithClientRef`,
  `TestQueuedAnswerSurvivesRestartWhileDaemonDown`,
  `TestLostPostResponseIsReconciledNotDuplicated`,
  `TestWithdrawnQuestionLosesItsTextAndButtons`,
  `TestNoticesAreContentFreeAndResolve`, `TestAlertsArePolledNotSpun`,
  `TestNoBackfill`, `TestBridgeRefusesDaemonWithoutClientRefOrRelay`,
  `TestAnswerToChangedQuestionIsReopened`, `TestRateLimitInbound`.
- **Against the real daemon** of the same commit, in temporary homes, once
  C1 and C3 are in the core: the same flows end to end, plus
  `TestClientRefReusedWithOtherTextIsRefused` and
  `TestRelayLabelRefusedToAgentHarness` in the core, with fault-matrix
  rows in TESTING.md.
- **Live:** a test Slack workspace where apps may be created, with its two
  tokens; later a Teams team where a Workflow can be created; a Discord
  server and bot token. **Phase gate:** phase 1 runs on a managed work
  laptop through its proxy, with its own app approval, a long-lived socket
  over a day, sleep and wake, and a lock while a question waits. Results
  go in a bridge notes file with platform and versions, as HARNESSES.md
  does. A throwaway `A2P2_HOME` throughout.

## 9. Phased plan

| Phase | Scope | Core |
|---|---|---|
| 1 | **Slack DM, personal bridge:** content-free notices; `local` questions with buttons and thread replies from the person; durable queue; route allow-list; recovery table | C1, C3 |
| 2 | **Team bridge as its own member:** one-way handoffs addressed to it, to one Slack channel | none |
| 3 | **Teams Workflows post-only:** handoffs and notices to a Teams channel; platform interface extracted | none |
| 4 | Discord adapter | none |
| later | Free-text tasks (U4, U5), mirroring, files, Teams two-way, scoped local credential | design first |

Slack goes first: outbound only, a maintained Go library, common at work,
and a DM is the smallest approval. Teams post-only comes before Discord
because it is the likelier approved destination at a company.

## 10. Decisions

1. **D1. How a chat answer counts: a relay label** (3.5 a). The person
   reserves a label at a terminal; the daemon marks its answers "yours,
   relayed by slack". Information, never approval.
2. **D2. Phase 1 scope:** a Slack DM, notices and answers to `local`
   questions only; the managed-laptop run is the gate for phase 2.
3. **D3. Team bridge host:** a second daemon, under its own OS user,
   non-admin, joined only to bridged rooms (on the hub's host or
   anywhere that reaches it).
4. **D4. Where the code lives:** the nested module `bridges/`, one
   `a2p2-bridge` binary, out of the release artifacts until phase 1 has
   passed its live gate.
5. **D5. Teams:** Workflows post-only in phase 3; a two-way bot only with
   a company that runs the ingress; no polling, no tunnels.

## 11. Phase 1 as built

- **Layout:** `bridges/cmd/a2p2-bridge` (commands), `internal/a2p2` (the
  transport, its route list and the home walk), `internal/state`
  (`state.jsonl`), `internal/config` (the bridge home), `internal/bridge`
  (the engine and Slack, rendering), `internal/fakes` (test doubles).
- **Questions out:** the engine polls `alerts` every 5 seconds. A new
  `question` alert created after `enabled_at` is read with `thread`; a
  question in `local` addressed to this machine's `human`, with no invite
  token in it, is posted with its text and one button per choice, each
  carrying `v1|id|version|index|nonce`; any other question, and every
  other alert, is a one-line notice naming the room and the kind. A new
  version edits the post and replaces the nonce; a question that leaves
  the alerts is read again and its post edited: withdrawn (text removed)
  or closed at the terminal (buttons removed). After 7 days a post takes
  no answers.
- **Answers in:** a tap or a thread reply is checked against the
  configured app, workspace, DM and owner ids, the question's post, the
  nonce and version, and the rate (6 a minute) and size (4,000 bytes).
  An accepted one is written with the question marked answered and its
  nonce spent, in one synced line, and only then is the envelope acked.
  A worker sends it as `send {agent, text, reply_to, reply_version,
  client_ref}`; a button sends the choice's exact text, typed text is
  sent after a first line `[via slack]`. A retryable refusal is retried;
  any other reopens the question with fresh buttons and tells the person
  the answer was not sent.
- **Recovery:** a post is written as `intent` before it is made; an
  answer that is lost (or an `intent` found at start) makes it `unknown`,
  and the bridge looks for its own post by metadata in the DM history
  before posting once more; a second unknown is logged and left. Each
  (re)connect reads the threads of up to 20 open questions, from the last
  checkpoint less 10 minutes.
- **Also:** the app-level token's app (Socket Mode `hello`) must be the
  configured app; `state.jsonl` records the binding it belongs to and is
  never replayed under another; posts to the DM are paced to about one a
  second and wait out Slack's `Retry-After`; a post that failed and whose
  alert has gone is never made; a queued answer shows as "being sent"
  until the daemon has taken it.
- **Known gaps:** on Windows neither home's access control list is
  checked yet; the bot token's app is not checked against `app_id`
  (`bots.info` needs the `users:read` scope), only the app-level
  token's; tokens are kept in a 0600 file, not the keychain; the
  display escaping also escapes a joiner inside an emoji sequence.
- **Needs from the core:** the daemon must list `send_client_ref` (C1,
  D90) and `relay_label` (C3, D95) in `status.features`; both are built,
  and without them the bridge refuses to start.
