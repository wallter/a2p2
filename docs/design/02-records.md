## 2. Records

A record has a signed header and an optional body [R1]. The four kinds
are `message`, `handled`, `withdraw` and `replace` (delivery FINDINGS,
"Record"). `ask_human` sends a message to `human` on this machine.
`human` answers with a reply. See [Protocol sections 1 and 2](../protocol/01-record-header.md#1-record-header).

- To store a record, the receiver checks PROTOCOL 2, the stream's next
  position and its matching `prev`. For a stream's first record it must
  hold every link by room, author, epoch, sequence and id [R4]. A record that would
  leave its author with more than 16 heads in the room is not stored
  (`too_many_heads`, PROTOCOL P7b): an admission can always name every head
  (`streams.linked` keeps the count cheap, D155). The exception is one
  page or offer: it may store a 17th head together with the merge that
  links it, when no author it placed records of is over 16 afterwards. The receiver
  refuses a second record at a held position as a fork. It repairs text
  for a held header only when the machine still wants and may read it.
- After a restart, the first write in each room starts a stream linking
  every head of the author’s history held here [R2]. The delivery model
  has no link limit. The writer enforces the limits below.
- **A clock that was ahead (D239).** Members do not take a record dated more
  than 24 hours ahead of their clock, nor what follows it. So when a machine writes and
  its stream's last record is that far ahead of its own clock, it
  begins a new stream, as after a restore. The links of a new stream leave
  out such records and all that follows them. What is written from then on
  arrives at once; the records left out arrive when their date comes, marked
  late, and the next write then begins a stream that links them. With
  8 heads (`maxAheadHeads`) a new stream links every head all the same, so that a clock
  that is wrong at every start stays under the bound of 16
  (`TestMessagesWrittenAfterAClockAheadWasSetRightArrive`).
- The writer sets a replacement's version to one above the winning version
  it knows (the model's `World.amend`). Only an agent shown the text can
  report handling [R7]. Receivers do not check these writer rules. They
  pick the highest version, then the highest id [R7], in any arrival order.
- **Not modelled: references.** A record whose `ref` or `parent` is not held
  is stored and resolved when the target arrives. Then: a withdraw or
  replace needs a `message` by the same author machine (any agent there,
  T2); a handled needs a `message` its author's agent may report (an
  addressee, or any agent on a room-wide post with `ask_handled`, which
  nothing writes since 0.20, the
  model's `canHandle`); a reply's `thread` must equal its parent's thread
  (or the parent's id). One that fails has no effect; a reply that fails is
  shown without its parent. Records of other rooms are never targets.
- Text expires 30 days after `created` by the holder's clock, recorded and
  never undone [R6]. A record dated more than 24 hours
  ahead of the receiver's clock is not accepted yet; its stream waits
  (the model's `World.FutureSlack`).

**Who may author [RM1].** A machine stores a record if its author is or was
a member in its view, and only from a peer that is a member now. A record by
an author not a member now is shown marked "author removed", whoever
relayed it. A voided author's records are no longer shown or served; agents
shown one get a "voided" notice
(`TestVoidedAdmissionHidesAndDropsItsRecordsAndTellsReadersWhoSawThem`).
With no cut-off on records, a removed machine's later writes can reach
informed machines through a member not yet told
(`TestRecordWrittenAfterRemovalReachesNoHonestMemberButARelayedCopyIsKeptMarked`),
so after a removal T1 holds only in this weaker, marked form.

**"Was a member"** means the machine has ever had an effective admission
in `members.State.Admitted` [M13], regardless of membership period.
`Admitted` can shrink as entries arrive
(`TestAdmittedCanShrinkWhenMoreEntriesArrive`). The store must keep
records when that is the only reason to drop them [M13]. **Not modelled.**
The store keeps these records hidden and does not serve them. They return
if the machine re-enters `Admitted`. The delivery model drops them [RM1].

**Finding heads.** A head is a record that no other held record by the
same author follows. Only the last held record of a stream can qualify.
A later stream can reach that last record only through a direct link to
it, since every intervening stream must already be held [R4]. Scan the
author’s first records once, then load only the tips no link covers.
A link to an earlier position leaves a later recovered tip in the result.
Sort the heads by record ID for both new streams and membership grants.

**Limits outside the model.** Repeated restores without catching up can
leave several heads. A first record can link at most 100 and its whole
header must fit 12,288 bytes. A grant can name at most 16 per author.
The writer refuses an oversized record or grant and keeps every branch.
See [Requirements section 6](../REQUIREMENTS.md#6-limits-in-plain-words).

**Identity, signatures and sizes (wire version 3, D75).** A machine's
identity is a pair of keys, ML-DSA-87 (post-quantum, lattice) and ECDSA
P-384 (elliptic curve), so that a break of either mathematics alone does
not let anyone forge a record. Its node id is the first 32 bytes of
SHA-384 of a domain and both public keys: 64 hex, worked out from the keys
and never taken from a field. A record or log-entry signature is the
composite of RFC 10073 (ML-DSA-87 and ECDSA P-384 over the same message,
the ECDSA half as 96 bytes `r || s`), always 4,723 bytes, and **both
halves must verify**: a signature with one bad half is refused
`bad_signature`, and both are always checked. The one exception is
bytes already checked: a record or entry signature that verified in
full is remembered in memory, keyed by a hash of the domain, the whole
key, the message and the signature, and the same bytes again are not
checked a second time (D85); any changed byte is checked in full, a
failure is never remembered, and the memo is empty at every start. Ids and content hashes are
SHA-384 (record, entry and node ids 64 hex; body, file, manifest, digest
and terms hashes 96 hex).

- **Keys travel in the log, not in headers.** A public key is 2,689
  bytes, so records carry the author's node id only. The `create` entry
  carries its creator's key and every `add` and `admin` its target's; a key
  must hash to the node id it is given for. An admin also keeps the key a
  joiner's link proved (its session proof), with the invite that joiner
  opened with a valid proof, in the database (how it learns a joiner's key
  before signing its `add`, across a restart; D78). A refused join request
  keeps nothing. A signature by a node whose key no entry gave is
  refused `unknown_key`, so the room's log is fetched again, not a forgery
  reported.
  A batch of log entries never keeps an entry whose author's key the log
  it leaves would not carry (its only key source was refused in the same
  batch, or leaves the log): that entry is dropped `unknown_key`, to be
  received again once its key is held, so a start can verify every kept
  entry. Records placed in the transaction that applies a batch are
  checked under the keys of the log as that batch leaves it, so a new
  author's grant and its first record commit together.
- **The link proves the whole identity.** Go's TLS cannot carry a
  composite certificate, and RFC 10073 forbids using a composite's
  component key alone, so the certificate's key is a separate ML-DSA-87
  TLS key, made fresh by each process and never stored, and an extension
  carries the identity's public key and its composite signature of the
  TLS key. That binding is checked during the handshake, so a dialler
  still pins the node id before it sends anything. The handshake proves
  only the TLS key, so each connection then runs one round trip of
  session proofs (PROTOCOL section 0): each side signs, with both halves
  of its identity, the TLS exporter, both node ids and its role. The
  server checks the client's proof before signing its own; the client
  checks the server's before it writes a request. Someone with only the
  ML-DSA half (an ML-DSA break, or that half stolen) gets a handshake and
  nothing more, in either direction. A per-process TLS key was chosen over
  a stored one because the proof shows the identity on every connection
  anyway: a stored TLS key would add a file and a rotation question and
  gain nothing, and one in memory ends with the process. Its cost is one
  ML-DSA-87 key and one composite signature at start, and per new
  connection two composite operations on each side and the round trip
  (measured in D75).
- **Cost.** Measured by stage 1 on a MacBook (Apple silicon): composite
  sign about 0.96 ms and verify about 0.74 ms per record or entry. A record is now about 4.7 KB larger
  on the wire and in the database (the signature), and a header carries
  64-hex ids (twice the old size); the header limit grew from 4,096 to
  4,608 bytes. A first pull of a long log pays the verify time per record
  and the keys once per member. A lone message's cost is in the
  changelog.
- **Old homes.** A home made by a2p2 0.4 or earlier (an Ed25519 identity
  file, or a database written before version 3) is refused at the start
  with a line saying to move it aside. The identity file, the database
  and its write-ahead log are left unchanged; nothing is deleted
  or converted, and no key is made beside it. A database of version 3
  carries its own application id in the SQLite header; one without it is
  an old one. The schema version and application id are read through a
  read-only connection before any writable open, so a version still only
  in an uncheckpointed write-ahead log counts, and refusing writes neither
  the database nor its log (SQLite may make its shared-memory index,
  `-shm`, which it derives from the log). Where the file system has no
  hard links, a new identity file is published by rename under a system file lock
  (flock, LockFileEx) that a crash releases.

