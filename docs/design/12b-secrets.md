## 12b. Secrets

How a secret moves from one machine to another through a room without being
written into the log (D169). Built so far: the store, the route and the delivery
(sections 4 and 5; [PROTOCOL 10d](../protocol/10d-secrets.md)). The commands
come in a later step and are described in D169 until then.
Invariants S1 to S5 are in the
[delivery findings](../../internal/model/delivery/FINDINGS.md#secrets-d169).

1. **The header names the secret, never holds it.** A `message` may carry the
   optional top-level header field `secret`: 32 lowercase hex characters
   (see [the record header](../protocol/01-record-header.md)). A malformed
   value, or one on another kind, is stored and read as no secret, so
   machines never disagree about the room; this holds only when the header
   passes the existing syntax checks (a `null` is refused, as for every
   field).
2. **The `secrets` setting.** `config.json` key `secrets`: `off` (default; an
   empty or absent value is the same) or `on`. Any other value, `null` included, stops the
   daemon at start with an error naming the key. The person sets it by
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
     tombstone for the longest possible lifetime.
   - `List` returns metadata only.
4. **The route** (`internal/peer/secrets.go`, `internal/node/secrets_serve.go`).
   `GET` and `PUT /p/v3/secret/<room>/<msg>/<secret>` over the pinned mutual
   TLS, with a limiter of its own. `node.SecretServer` decides from the store:
   the carrying message must be held, a live `message` with that `secret`
   header, not withdrawn or replaced; a `GET` is answered only by its author
   to a listed member (`403` for a non-member), a `PUT` is admitted only from
   the author of the carrying message. Every other refusal is the same `404
   not_held`, so a machine learns nothing about what is held. A secret that
   is never asked for is not read from the store. `node.SecretTransport`
   (`peer.SecretClient`) is the client side, mapping `404`, `403` and
   `429`/`503` to `ErrSecretNotHeld`, `ErrSecretNotMember` and
   `SecretRetryError`.
5. **Delivery** (`internal/node/secrets_deliver.go`). `node.Secrets` is built
   with the transport and run by the daemon only when `secrets` is `on`
   (with networking off the machine is rebuilt without them and holds no secret). It works on a
   tick every `SecretsInterval` (15 seconds) and on a wake for one room, sent
   after `HoldSecret` and after a pull stores records, either way off the
   pull's critical path; the transfers run in background goroutines, four at
   once, at most one per (secret, machine, direction).
   - **Push.** For each author entry, each listed machine that is still a
     member and has not acknowledged: `PUT` with the remaining lifetime.
     `not_held` (the recipient lacks the carrying message, has secrets off,
     or cannot be dialled), a refusal or an error back off 5 seconds doubling
     to 2 minutes until the entry expires; a busy answer waits at least its
     retry-after; a not-member answer stops that machine. The acknowledgement
     is kept in the daemon's memory, so a recipient that restarts and
     lost its copy fetches it again (below).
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
