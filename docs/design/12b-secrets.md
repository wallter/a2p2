## 12b. Secrets

How a secret moves from one machine to another through a room without being
written into the log (D169). Built so far: the store and the route
(section 4; [PROTOCOL 10d](../protocol/10d-secrets.md)). The delivery and the
commands come in later steps and are described in D169 until then.
Invariants S1 to S5 are in the
[delivery findings](../../internal/model/delivery/FINDINGS.md#secrets-planned-d169).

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
   `SecretRetryError`; nothing calls it yet.
