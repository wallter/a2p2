## 12b. Secrets

How a secret moves from one machine to another through a room without being
written into the log (D169). Built: the store, the route, the delivery and the
commands (sections 4 to 6; [PROTOCOL 10d](../protocol/10d-secrets.md) and
[PROTOCOL 7](../protocol/07-local-api-and-cli.md)).
Invariants S1 to S5 are in the
[delivery findings](../../internal/model/delivery/FINDINGS.md#secrets-d169).

1. **The header names the secret, never holds it.** A `message` may carry the
   optional top-level header field `secret`: 32 lowercase hex characters
   (see [the record header](../protocol/01-record-header.md)). A malformed
   value, or one on another kind, is stored and read as no secret, so
   machines never disagree about the room; this holds only when the header
   passes the existing syntax checks (a `null` is refused, as for every
   field).
2. **The `secrets` setting.** `config.json` key `secrets`: a bool: `false` (default;
   absent is the same) or `true`. Any other value stops the daemon at start with an error
   naming the key, as does any key a2p2 does not read (D171). The person sets it by
   editing the file; it applies to all rooms and is read once at start
   (`daemon.Config.SecretsEnabled`, passed to `node.MachineOpts.Secrets`).
   With `off` the daemon will refuse to keep or use a secret.
3. **The in-memory store** (`internal/node/secrets_ram.go`). One mutex, no
   I/O, time passed in by the caller. An entry is keyed by room, message
   and secret id, and holds its role (author or recipient), the author's
   machine id, the machines allowed to ask (the author's snapshot), the
   bytes, an absolute local expiry and a bounded log of deliveries. Bounds:
   64 KiB per secret, 1 MiB and 256 entries in all, 24 hours at most
   (default 30 minutes), 64 events per entry, 1,024 tombstones.
   - Expiry cannot be renewed: a secret that expires leaves a tombstone for
     its message, like a withdrawal, so a repeat delivery is refused.
   - Tombstones fail closed: none is ever evicted, `Invalidate` always
     records (updating in place), and while 1,024 are held `Hold` and `Admit`
     refuse ("too many withdrawn secrets remembered; try later") until some
     end. A secret has at most 64 recipients, refused before anything is
     copied. The store exists only when `secrets` is `on`.
   - `Hold` (author) and `Admit` (recipient) store a copy; `Admit` is
     idempotent, never extends an expiry, never replaces another author's
     entry, and refuses a withdrawn message. Neither evicts a live secret.
   - `Serve` (author, to a listed machine) and `Take` (local use) return a
     copy and check expiry themselves.
   - `Invalidate` zeroes and removes every secret of a message and leaves a
     tombstone for the longest possible lifetime. `InvalidateIfHeld` does the
     same only when the message has a held secret, so local `replace` and
     `withdraw` commits drop secret RAM immediately without adding tombstones
     for ordinary messages. `DropRoom` zeroes and removes every secret held for
     a room when this machine leaves it and records a tombstone for each
     dropped carrier so a concurrent or delayed push cannot re-admit it.
   - `List` returns metadata only.
4. **The route** (`internal/peer/secrets.go`, `internal/node/secrets_serve.go`).
   `GET` and `PUT /p/v3/secret/<room>/<msg>/<secret>` over the pinned mutual
   TLS, with a limiter of its own. `node.SecretServer` decides from the store:
   the carrying message must be held, a live `message` with that `secret`
   header, not withdrawn or replaced; a `GET` is answered only by its author
   to a listed member (`403` for a non-member), a `PUT` is admitted only from
   the author of the carrying message. `ServeSecretPut` acquires `Rooms.mu`
   before calling `Admit` and refuses the request (`404 not_held`) if the room
   is already gone, serializing admission with `Rooms.leave` and `DropRoom`.
   Every other refusal is the same `404
   not_held`, so a machine learns nothing about what is held. A secret that
   is never asked for is not read from the store. `node.SecretTransport`
   (`peer.SecretClient`) is the client side, mapping `404`, `403` and
   `429`/`503` to `ErrSecretNotHeld`, `ErrSecretNotMember` and
   `SecretRetryError`, and zeroing temporary request and response secret
   buffers once transferred.
5. **Delivery** (`internal/node/secrets_deliver.go`). `node.Secrets` is built
   with the transport and run by the daemon only when `secrets` is `on`
   (with networking off the machine is rebuilt without them and holds no secret). It works on a
   tick every `SecretsInterval` (15 seconds) and on a wake for one room, sent
   after the carrying record is stored (section 6) and after a pull stores
   records. The pending-set insert of discovery runs inline in the apply, after
   its transaction commits, and is cheap; only the transfers are off the pull's
   path, in background goroutines, four at once, at most one per (secret,
   machine, direction).
   - **Push.** For each author entry, each listed machine that is still a
     member and has not acknowledged: `PUT` with the remaining lifetime.
     `not_held` (the recipient lacks the carrying message, has secrets off,
     or cannot be dialled), a refusal or an error back off 5 seconds doubling
     to 2 minutes until the entry expires; a busy answer waits at least its
     retry-after; a not-member answer stops that machine. The acknowledgement
     is kept in the daemon's memory. An acknowledged (secret, machine)
     becomes due again `secretRepushEvery` (5 minutes) after its
     acknowledgement, until expiry; a `PUT` is idempotent on the recipient, so
     a repeat is harmless, and a listening recipient that restarted and lost
     its copy gets it again even if the author is dial-out only. Only the
     first acknowledgement is logged as an event. A successful push resets the
     failure count, so the first failure after many healthy repeats backs off
     from 5 seconds. A recipient that restarts
     also fetches again (below).
   - **Discovery comes from what is applied.** `Secrets` keeps in memory
     the set of pending fetches (secret key, author, creation time). When a
     pull response or a served pull stores or repairs a message record whose
     header has `secret`, the apply loop collects it (`secretCarrierOf`), and
     after the transaction commits `Machine.secretsFound` hands the carriers
     to `Secrets.found`, which adds them to the set and wakes the room's
     worker; a carrier already pending gets its retry state cleared, so a
     repair is fetched at once. A wake reads nothing from the store. At `Run`
     start one read per room (`store.Reader.SecretCarriers(room, since)`: the
     live messages of the last 24 hours with a `secret` header, decoded with
     the record decoder, no page limit) fills the set, so a restarted
     recipient fetches again; there is no later full pass. Every wake (and
     tick) first checks each pending carrier of the room, before any backoff
     is looked at, so a withdrawal applied during a long retry-after clears
     the entry and its retry state at once. The set holds only fetches in
     progress: one that is held, ends after three `not_held`, or expires (24
     hours after the message) leaves it and its key goes into a small bounded
     `finished` set (`secretMaxPending`, oldest dropped first), so a later
     apply of the same record does not start it again. A carrier found dead
     (withdrawn, replaced, not live, or its author or this machine removed) is
     dropped with its retry state and not remembered, since a repair may make
     it live; an absent one keeps being retried. Limit: the pending set holds
     at most `secretMaxPending` (1,024); a newcomer beyond that evicts the
     oldest by creation time, which is then not fetched unless applied again
     or found at the next start (more than 1,024 live unheld secrets addressed
     to one machine within 24 hours). Turning networking off (`a2p2 net off`)
     rebuilds the machine and drops every secret held, as does a restart.
   - **Fetch.** For each pending entry that is ready: `GET` from its
     author, after checking that the carrier is live and the author a member,
     and again in the worker right before the call (as a push does). Backoff is 10 seconds doubling to 10 minutes. Success checks
     validity, `Admit`s with the returned remaining time, and checks again,
     so a withdrawal that landed meanwhile zeroes the copy.
   - **Wake on a free slot.** A freed transfer slot wakes the room of its job.
   - **Hold before publish.** An author entry whose carrying message is not
     yet in the store is kept for `secretAbsentGrace` (1 minute) after it was
     held; older and still absent, or dead at any age, it is zeroed.
   - **Sweep.** The tick, which reads no database table for discovery, drops expired entries and checks every held entry
     with the same single snapshot the routes use; a carrier that is
     withdrawn, replaced, no longer live, absent from the store or of a room
     this machine left zeroes the copy and leaves the tombstone, even if
     nobody reads it; state of a room this machine left is forgotten.
   - Machines not listed are refused by the author (`404 not_held`). Three
     consecutive `not_held` answers for one secret (`secretFetchMaxNotHeld`)
     end the fetch, since the author holds the bytes before the message is
     visible and the answer is then permanent. Any other outcome (a
     transport error, a busy answer, a not-member answer) resets the count;
     a not-member answer keeps backing off until the 24 hours end.
   - **At dispatch.** The worker checks again, right before `Take` and
     `PutSecret`, that the carrier is live and the recipient still a member;
     if not it sends nothing. A busy answer's retry-after is honoured even
     above the backoff ceiling (the wait is the greater of the two).
   - **Limit.** A push that passed its last membership check before a removal
     committed may still complete.
6. **Sending, using and revoking** (D169, step 4). The CLI is
   `a2p2 secret send | exec | list | revoke`; none is an MCP tool or a button
   of the page. They act as the person at a terminal, or as `--as LABEL`, like
   `send`. The local calls are `secret_send`, `secret_take`, `secret_list` and
   `secret_revoke` ([PROTOCOL 7](../protocol/07-local-api-and-cli.md)).
   - **Hold before publish.** `Machine.Send` takes a `Draft.Hold`
     (bytes, allowed machines, lifetime; not persisted, not logged). Inside the
     critical section of the write and inside the store transaction, after the
     record is built and signed and its id is known, it calls the store's
     `Hold` with that id, and only then does the transaction commit. No pull can
     see the record before the bytes are held, so a recipient's `GET` is
     never answered `not_held` for want of a copy. If the hold is refused (too
     big, empty, memory or entries full, too many recipients) nothing is
     stored; if the transaction fails after the hold, the secret is invalidated
     (a tombstone for an id that was never used). The delivery wake is sent
     after the commit, so the push finds its carrier at once. Test hook
     `secret:held` sits between the hold and the commit.
   - **`send`.** The daemon makes the secret id (16 random bytes, 32 hex). With
     `--room-members` it snapshots the room's current members other than this
     machine; with `--to-machine` each machine (full id, or a unique prefix of
     at least 8 characters) must be a current member and not this machine. At
     least 1 and at most 64 machines; 1 to 65,536 bytes; a lifetime of at most
     24 hours (default 30 minutes; the CLI refuses less than 1 ms and the local
     call takes `ttl_ms` as an integer from 1 to 86,400,000 or absent, checked
     before it becomes a duration). The text defaults to "secret for N
     machine(s), expires in T" and passes the D168 guard like any text. A custom `--text` that holds the secret
     or any masked form of it (the list under `exec`, one shared generator,
     `node.SecretForms`, generated for both the raw stdin bytes and the
     trailing-newline-trimmed bytes, with each temporary form slice zeroed
     before return) is refused, with a message that does not repeat the
     text, before anything is held. The CLI
     reads the bytes from stdin, up to the cap plus one byte to refuse a larger
     input, drops one trailing newline (`\n` or `\r\n`) so a secret read from a
     file is masked when a program prints it trimmed, refuses an empty (after
     that) or terminal stdin, and keeps every other byte exactly. It prints
     the message id and the secret id, never the bytes.
   - **`exec ID --env VAR -- CMD...`.** ID is a message id or a secret id, or a
     prefix of at least 8 characters; `--room` narrows it. The CLI asks the
     daemon for the bytes (`secret_take`, which checks validity as every read
     does), refuses bytes with a NUL, runs CMD with `VAR` added to its
     environment, stdin attached, and masks the secret in the child's stdout and
     stderr. The masked forms are the bytes, standard base64 (padded and not),
     URL-safe base64 (padded and not), the query- and path-escaped forms and the
     JSON-escaped (with and without HTML escaping) and Go-quoted forms, without their quotes; each is replaced by
     the marker, longest form first. The marker is the first of `[secret]`, `[masked]`, `<secret>` and NUL that holds a byte no masked form holds and holds no form whole, so no output spanning a marker can spell a form. The scrubber writes at once every byte that
     cannot begin a masked form and holds back only the longest tail that is a
     proper prefix of some form, until more output arrives or the child ends,
     so a secret split across writes is still caught and a prompt without a
     newline appears at once. The child is started with the CLI's context, which
     SIGINT and SIGTERM cancel: cancelling a2p2 kills the child. The exit code is
     the child's (1 if it died by a signal); the secret copy is zeroed after the
     child ends.
     The value is still in the child's environment and anything it derives
     (hashes, other encodings, files) is not masked: masking is a safety net
     for accidental echoes, not a sandbox.
   - **`list`.** A table: room label, message (short id), role, time left, the
     allowed machines (short ids) and the delivery events (`put_acked`,
     `get_served` per machine). Never the bytes.
   - **`revoke ID`.** Only the author may. ID is a message id or a secret id or
     prefix, found in the stored carrying messages this machine wrote, not in
     RAM, so it works after a restart. It drops the local copy first (if it is
     still held), then withdraws the carrying message through the ordinary
     withdraw path, so other machines drop theirs when they apply it (section 5).
     If the withdrawal cannot be sent the copy is already dropped and the error
     says so; running the revoke again sends the withdrawal. A message
     already withdrawn is reported as such and the revoke succeeds.
   - Example: `printf %s "$TOKEN" | a2p2 secret send --room ops --room-members --ttl 1h`
     on one machine, then on another `a2p2 secret exec 3f9a1c2b --env API_TOKEN -- ./deploy.sh`.
     Turn the feature on first with `"secrets": true` in `config.json` and restart
     the daemon.
