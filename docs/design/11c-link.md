## 11. Reachability (continued)

- **A person can name an HTTP proxy for peer dials (D80).**
  `peer.ProxyDialer` (`internal/peer/proxy.go`) reaches an address with
  `CONNECT host:port` through an `http://` proxy, with Basic credentials
  from the URL if it has any, and returns the raw connection; the pinned
  mutual TLS and the session proof run inside the tunnel, so the proxy
  sees addresses, sizes and timing, never content. The answer is read to a
  fixed size and only a 2xx passes; a 407 and other codes are errors that
  never hold the credentials. A `NO_PROXY` list (hosts, suffixes, IP
  literals, CIDRs) is matched as `httpproxy` does, except that loopback is
  not exempt unless listed. `PullClient`, `JoinClient` and `Prober` take
  one in their `Proxy` field, used by pulls and file fetches, joins and
  probes, never by dial-back answers; a name another machine gave is
  refused rather than handed to the proxy to resolve, since the address
  rule could not check it. With the field unset, dialling is as before.
  Only a networking decision sets it: `a2p2 net on --outbound-only
  --proxy URL` or `--proxy env`, which reads `HTTPS_PROXY` and `NO_PROXY`
  from the person's terminal when they decide. An `https://` or SOCKS
  proxy, a proxy on a machine that listens (dial-back answers go to the
  asker's address) and credentials in the recorded URL are refused. The
  decision records the word `proxy` in its role and the URL without user
  information and the `NO_PROXY` list as JSON in its draft column; the
  credentials go to `proxy-credentials` in the home (mode 0600, replaced
  by rename, removed by a decision without a proxy) under the id of their
  decision, written before it is recorded; the daemon adds them back to
  the URL when it builds the dialer for the run, and only if the id is
  the decision's, so a decision that failed to record, or one recorded
  concurrently, never runs with another's credentials. Before the
  `yes` the CLI shows the proxy's host and port, whether it has
  credentials (never them) and the `NO_PROXY` list. The daemon never reads
  a proxy from its own environment. Under a proxy, a name another machine
  gave is skipped at the dial and does not count in `PinnedFailing`
  either way (`AddrBook.SetProxied`); status lists it as held.
- **Link URLs are an address kind of their own; only the link client
  dials them.**
  A link URL (`https://host[:port][/prefix]`, PROTOCOL 5.1; `core.ParseLinkURL`)
  is the address of the inspectable link and is kept apart from host:port
  addresses: in a token (the 78-character code is unchanged; after the
  `@`, at most 8 entries, at most 2 of them links, the host:port ones
  first), in `core.Token.Links` beside `Addrs`, and in the address book in
  a list per node that never mixes with the pinned list or takes one of
  its 8 slots. Only a person's word makes one dialable: an invite they
  accepted (the join record keeps it and `SeedBook` gives it again at each
  start; it is stored in `peer_addrs`, where the `https://` prefix is the
  kind, and is held, not given, until `SeedBook` runs) or `config.json`
  `link_peers` (node id to URL, applied with `AddrBook.SetLinkPeers` at
  each start and kept apart so that `Keep` does not drop it before the
  node is a member). `AddrBook.LinkURLs` returns those, `link_peers`
  first. A link URL another member gives (in its `addrs`, or in the
  `peers` of a response) is held in memory, at most 2 per node, shown by
  `OfferedLinks` ("offered by the member, not dialled") and never
  dialled, because a machine behind a proxy cannot check where a name
  resolves and members do not choose what it dials (D71); `status` and
  `net check` list it per member with "add it to link_peers in
  config.json to use it", and a person adopts it that way; a member's own
  held URL is passed on in `peers` (its room is reserved before the pinned
  addresses are capped), one a person gave here is not; an advertisement
  from the member itself replaces its earlier links, even with none in it,
  in the same step as its pinned addresses.
  `config.json` `link_advertise` is this machine's own URL: while
  networking is on it goes into the `addrs` of its pulls and into its
  invites, beside the host:port ones (8 in all, so the cap cuts the last
  host:port address; an invite needs at least one host:port address until
  joins over the link exist, so a machine with only a link URL issues none
  and says why); a value that is not a link URL is left out and
  listed with the addresses not advertised. An invite's link URLs are
  used only if the person agreed: `a2p2 join` names them and asks before
  the preview dials anything (only under a decision with `--link`; at no
  terminal it does not ask), and the preview and the accept carry that
  answer (`links` in the local API). Without it the link URLs are left
  out of the join altogether: not dialled, recorded or given to the book.
  With it the joiner hands the join transport the host:port addresses and
  then the link URLs, and the admin's node id from the token
  (`node.WithJoinServer`), also for the polls that follow an accepted
  join. Accepting is bound to the link URLs of the token the preview was
  made from, and to the same answer: a token with others is refused and
  nothing of it is recorded. `AddrBook.PinnedFailing(peer)` is the one
  predicate for moving a peer to its link (units L3 and L4): failing only
  if the peer has a pinned address that is dialled (an address the rule
  refuses never is) and every such address, good or never verified, has
  failed since it last worked, with the earliest first failure as the time
  (an address that has aged out, 24 hours and 5 failures, is kept while it
  is the peer's last and a person gave the peer a link URL, so the peer
  stays eligible for its link, also after a reload);
  only `Failed` counts (transport failures), never an authenticated refusal,
  a skipped dial or a link URL.
- **The link server: every request verified before its body is read.**
  `config.json` `link_listen` (absent: none) opens the inspectable link's
  listener (PROTOCOL 11) while networking is on, beside the pinned one and
  stopped with it: plain HTTP/1.1, loopback only unless
  `link_listen_public` is true, which `status` warns about since room text
  then crosses that network in clear; an address refused or not bound is
  logged and the rest runs. It serves only `<prefix>/l/v3/<route>` and
  reaches the node through the same interfaces as the pinned routes, so a
  request is authenticated in exactly one way. Each listener start draws a
  run, 16 random bytes; a request names it, so one captured before a
  restart is refused whatever its time. The order is PROTOCOL 11.5's.
  Before the signature (steps 0 to 7) the server reads at most the
  envelope's head, taking from the connection up to the shortest signed
  head at once and then one byte at a time, so that no byte of BODY is
  read before verification; it signs nothing but `hello` answers and
  touches no database. Behind an ingress there is no source to limit by,
  so the limits are global or per claimed node (PROTOCOL 11.6):
  connections, header admission, a budget of early refusals (once empty,
  such requests are closed unanswered) kept apart from the strangers'
  verification budget so a flood cannot shut out a joiner, a budget per
  claimed current member, a failure budget charged only by strangers'
  failed verifications that shuts out strangers and not members (8 at
  2/s, so stranger traffic alone trips it and forged member claims never
  do; a stranger reserves its failure before verifying and gives it back
  on success, so strangers verifying at once cannot fail past it), a global verification budget and 8 verifications at once; a
  request a later budget refuses gets its tokens back, to the very bucket
  it was charged. AUTH's `key` is
  checked for form by the parse and parsed once, at step 4, only when no
  log here holds the node's key.
  Membership for these comes from two node lookups: `Rooms.KeyOf`, every
  key a held room's log carries (historical, a map kept where entries are
  kept and rebuilt when a room is dropped), and `Rooms.IsCurrentMember`,
  the members of held rooms now (rebuilt wherever a room's published
  membership changes); a former member verifies with its old key but is
  a stranger. After verification a nonce is claimed under one lock over
  the members' and strangers' caches, on an acceptance clock that never
  goes back, and never released: two copies racing, or a copy replayed
  after its sender became a member, cannot both pass, and a body cut
  short keeps its claim. Then a body slot (16 at once, 2 per node, 64 MiB
  reserved; strangers together at most 4 and 16 MiB, so stalled strangers
  leave members their slots) is held only while the body is read, within
  30 s, so a stalled body holds a slot, not a verifier; the read deadline
  is then cleared, so a pull the route holds waiting lasts its own wait. Every answer from then on is
  signed. Pulls keep the pinned route's per-peer rate and concurrency;
  joins are all from one source, `link`, for the join route's budgets,
  and the join server is given the key whose signature verified; a file
  request moves at most 1 MiB, a fetch answered 200 only for the whole
  file, and its lease and transfer slot are held until the chunk is
  written, so a revocation before then refuses it and one during it cuts
  it. A refusal sent before a body was read closes the connection, so the
  HTTP server never drains an unauthenticated body. Nothing is stored: the
  run, caches and buckets are memory only.
- **The link client and the per-peer choice (D81).** `peer.ILinkClient` (`internal/peer/ilink_client.go`)
  pulls, joins and moves files to a link URL (PROTOCOL 11): plain HTTPS
  verified against the system's roots, through the person's
  `ProxyDialer` when it applies (the proxy resolves the name; otherwise
  the name is resolved once per dial and refused if every answer is
  loopback, unspecified or link-local), never through a proxy from the
  environment, HTTP/2 when ALPN gives it. Each request is signed and
  carries a new nonce; an answer is taken only in this order: headers of
  at most 16 KiB with no content coding (none is asked for and nothing is
  decompressed), the envelope head, cheap binding checks (`r`, `rh` of
  this live attempt, `node` the peer meant, `aud` this machine, `st` the
  HTTP status, `run` the attempt's), the signature, and only then BODY and
  CHUNK within the route's limits and a global 64 MiB of buffered answer
  bytes (HTTP/2 receive windows are kept small, 1 MiB per connection, as
  those bytes arrive before the reservation), checked against `h`, `ch`
  and `cl`. The transport never sends a request's bytes again by itself
  (no `GetBody`): a retry is a new attempt. Redirects are not followed
  and HTTP `Retry-After` is never read: waits come from the signed `ra`.
  An answer that is unsigned or does not verify is never data and never
  a refusal: an unsigned 401 `clock_skew` or `stale_run` brings one
  `hello` (at most one per URL every 10 s) and one new attempt, an
  unsigned 401 `unknown_key` one new attempt carrying `key` (and `key` on
  that URL's later requests), anything else, an unsigned 413 included,
  is a transport failure; one such recovery per logical call, every
  request after a call's first charged to `node.PullAttempt` for pulls.
  Run, server key and clock offset are kept per (peer, URL) from the last
  live `hello`, sent with the unadjusted clock on first use; its offset is
  the server's `t` against the midpoint of a round trip of at most 10 s,
  and a slower answer leaves the offset as it was. A waiting pull's
  `wait_ms` is held to a per-URL estimate (25 s; two cuts in a row within
  2 s of each other and 2 s short of it, of pulls that asked for the
  whole hold and timed from the attempt itself, lower it to 80 % of that time, at
  least 10 s; ten full holds raise it 5 s, up to 55 s; it returns to 25 s
  an hour after the cut that lowered it). Files move in link requests of
  at most 1 MiB, with the range and total from signed fields only; an
  upload whose acknowledgement is lost ends with an error, so the next
  upload starts at offset 0, which the receiver accepts. A link 404 is
  never read as an old version. A join sends `hello` first, needs the
  admin's node id for its audience (`WithJoinServer`), checks that the
  answer's key hashes to it, calls the joiner's check before any body is
  sent, and signs the request with this machine's key, which the server
  takes as the joiner's.
  `peer.Chooser` (`internal/peer/ilink_choose.go`) implements the pull,
  file and join transports per peer. Without a link client it is the
  pinned clients alone. With one and a link URL a person gave for the
  peer: link only sends everything to the link URL and never dials or
  probes pinned, and with no such URL dials nothing; otherwise the peer is
  on pinned until
  `AddrBook.PinnedFailing` holds, the one predicate for pulls, files and
  restarts. A pull whose every pinned address failed in that call goes on
  to the link URL in the same call once `node.PullAttempt` admits it; in
  fallback, calls go to the link alone, and `Chooser.Run` probes one
  pinned address of the peer every 15 minutes (±20 %), the one probed
  least recently, good or never verified, with the dial-back probe
  (handshake and session proof, no request) at the targets a pull would
  dial (a name another machine gave is looked up and only addresses the
  rule allows are probed), charging a name's lookup and a never-verified
  literal to the unverified-dial budget; a probe that reaches the peer clears that
  address's failures and the peer is on pinned at once. Joins go to the
  token's host:port addresses first, then its link URLs (link only: the
  link URLs alone); a failed key check stops them. `Chooser.Status`
  reports the transport (`pinned`, `link`, `link (fallback)` with the time
  pinned began failing) apart from reachability: the last verified
  success (a signed answer or a pinned session) with its time and
  transport, and the current failure, and, when the peer has something
  to dial, since when it has gone without a verified success (the last
  one, or the Chooser's start).
  The daemon builds a Chooser in every run and gives it to the exchange,
  the file transfers and the joiner; with no `link` in the decision it
  has no link client and is the pinned clients alone, but still keeps
  reachability. `a2p2 net on --outbound-only --link [--link-only]` records
  the words `link` and `link_only`; the prompt says that the network's
  operator, or the platform in front of a member, can read room text,
  membership, keys and addresses over the link and cannot forge, change
  or replay a message. The link client goes through the decision's proxy
  when it applies.
- **Network alerts and status for the proxy and the link.** Three kinds
  of `network` alert are derived, never stored, so they survive a
  restart and need no acknowledgement: for 24 hours after a decision that
  adds, changes or drops a proxy or the link ("networking decision ID at
  TIME: what changed", against the decision before it; a later decision
  that repeats the settings does not end it); a peer is counted as
  unreachable from its last verified answer or from when the Chooser
  first saw it with something to dial; for the whole of
  a peer's automatic fallback ("PEER: pinned connections fail since
  TIME; using its HTTPS address, which the network operator can read",
  from the predicate, so from its first moment); and, while networking is
  not off and in every mode, for a peer with something to dial and no
  verified success for 10 minutes ("PEER unreachable over TRANSPORT since
  TIME: REASON"). `status` shows the proxy without credentials (and
  whether it has some), whether the link is on and in which mode, and per
  member its transport on one line and, on the next, its last verified
  answer and current failure, its link URLs and the ones members offered.
  `net check` shows the same per member, and probes a member's pinned
  addresses only where the pulls would dial them: none under
  `--link-only` for a member with a link URL a person gave, and no name
  another machine gave that the proxy would resolve. With `--invite` it
  lists the invite's link URLs and contacts them only with `--link`, one
  fixed `hello` each. The `HOST:PORT` and `--invite` forms go through the
  decision's proxy, read from the daemon or, when none runs, from the
  home's database; when the decision cannot be read, nothing is dialled.
- **The address others see is shown, never advertised.** The dial-back
  answer carries the IP address the responder saw the request come from
  (`saw`). `net check` shows it ("members see this machine as"). It never becomes an address to advertise, even after a
  dial-back to it succeeds: the member that reports it is the one that
  would test it, so one lying member could make this machine publish
  someone else's address to every other member. A person who forwarded a
  port by hand says so with the existing `advertise` key, and `net check`
  prints the exact line when members see a public address this machine
  does not advertise.
- **No router port mapping (D88).** a2p2 asks no router to forward the
  listening port: a router's answers carry no authentication, and the
  core case (laptops that connect out, a hub that listens) does not need
  it. A machine that must be reached forwards its port by hand and names
  the address in `advertise`, or lives behind a hub or an overlay network.

Interfaces are read through `internal/daemon` (build-tagged per system).

