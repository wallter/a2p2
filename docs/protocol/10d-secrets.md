## 10d. Secrets: the route

The route of [DESIGN 12b](../design/12b-secrets.md) (D169). The bytes of a
secret are never in a record; a `message` carries only the header field
`secret` ([section 1](01-record-header.md)).

### 10d.1 `GET` and `PUT /p/v3/secret/<room id>/<message id>/<secret id>`

Over the pinned mutual TLS of the pull connection. The room id, the message
id and the secret id (32 lowercase hex) are checked strictly; any other path,
or a missing or extra part, is answered as a refusal of 10d.3. The requesting
machine is the TLS peer key, never a field. The route has its own rate limiter,
separate from the pull and file routes. It is served on every listening
machine, whatever the `secrets` setting: with `off` each request is a refusal.
No capability is advertised.

| Method | Request | Answer |
|---|---|---|
| `GET` (a recipient asks the author) | no body | `200`, `Content-Type: application/octet-stream`, `A2P2-Secret-Remaining-Ms: <integer ms>` (rounded up, at least 1) and the bytes as the body |
| `PUT` (the author pushes to a recipient) | the bytes as the body (1 to 65,536, `Content-Length` required), `A2P2-Secret-Remaining-Ms: <integer ms>`, at least 1 and at most 2^63/10^6 | `204`, also when the same secret is already held from the author (a repeat never extends the local expiry) |
| any other | | `405` with `Allow: GET, PUT` |

### 10d.2 Who may be answered

Both methods require the carrying message to be stored on the answering
machine in the room named, to be a `message` whose header `secret` equals the
path, to be live (not withdrawn, not replaced, its text not expired), and the
answering machine to be a member.

- `GET`: the answering machine is the message's author, the asker is a
  current member of the room and is listed among the machines the author
  chose when it sent, and the secret is held and not expired.
- `PUT`: the asker is the author of the carrying message and a member, the
  secret is not withdrawn (a tombstone, or an expiry, is remembered for the
  longest lifetime), and the store has room (bytes, entries, tombstones). A
  push that arrives before the carrying message is stored is refused; the
  author tries again later.

Validity is checked on every read, `GET`, `PUT` and local use alike, from
one consistent snapshot of the room's members and the stored record: the
carrying message is live, this machine is a member, and, for a copy from
another machine, so is the author. When the carrying message is withdrawn,
replaced or expired, or a membership check fails, a held secret is
invalidated (zeroed and tombstoned) and the read is refused. A message that
is not stored here, or whose `secret` differs from the path, only refuses.

### 10d.3 Refusals

An unknown room, or an asker that is not a member, on `GET`: `403
not_member`. Every other refusal is `404` with the body
`{"error":"not_held"}` and the same bytes, whatever the reason (secrets off,
absent, expired, withdrawn, not listed, wrong id, not the author, budget full,
bad lifetime, a body too large or empty); a `PUT` has no `403`. A busy
answerer gives `429` or `503` with `Retry-After`, as for files. Bodies are
never logged.
