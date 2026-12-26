## 11. Reachability (continued)

**More machines reachable without a third party.** N1 lets a machine that
cannot accept connections take part through a member that can. Two
machines behind ordinary home routers have no such member. What a2p2
does below widens who can be reached without a service run by anyone
else; for the rest there is a hub that members reach
([INSTALL](../INSTALL.md#hub-deployment)), a port forwarded by hand and
named in `advertise`, or an overlay network
([guide](../INSTALL.md#reaching-a-machine)). a2p2 asks no router to forward
a port (D88).

- **Not classic hole punching.** Punching needs a rendezvous machine that
  both unreachable peers reach at the same time. In a2p2 such a machine is,
  by construction, a member that already carries their messages, so the
  direct path would add much code (simultaneous opens, keep-alives, NAT
  behaviour classes) to save one hop that costs nothing. It is not done.
- **IPv6.** Many home networks hand out global IPv6 addresses with no NAT,
  only a firewall that may let a port in. Under a networking decision taken
  with this version, a listener on the wildcard address (`0.0.0.0` or `::`)
  is one dual-stack socket, and `a2p2 net on` says so and names the IPv6
  addresses it will advertise. A decision recorded before keeps the scope
  it was taken with: an IPv4 listener and no IPv6 address, until the
  person runs `a2p2 net on` again; `status` and `net check` say so. An
  `advertise` entry the listener cannot serve under that scope (an IPv6
  address under an IPv4-only decision) is not advertised, and `net check`
  says why. A person who wants IPv4 only gives `a2p2 net on` one IPv4 address
  of the machine; without an address it listens on `0.0.0.0:7423`.
  `config.json` has no `listen` key any more: the daemon refuses to start on it, as on any other key a2p2 does not read (D171). The machine advertises its IPv4 addresses (not loopback, not
  link-local) and its global IPv6 addresses, never link-local ones, and a
  temporary (privacy) address only if the interface has no stable one.
  Unique-local addresses (`fc00::/7`) are advertised after the others, and
  every dial path (pulls, dial-backs, probes, joins) tries one only if this
  machine holds an address in the same `/48` now, so a peer elsewhere never
  waits on an address it cannot route. Which addresses are temporary is
  read from the system where it says so (Linux `/proc/net/if_inet6`, the
  macOS `SIOCGIFAFLAG_IN6` ioctl); where it cannot be read (Windows) every
  global address counts as stable. Advertised addresses are computed when
  needed (with a cache of a few seconds that a network change expires) rather
  than frozen at startup, and ranked before cutting at 8: (1) the source
  address the kernel picks for a UDP connect to `192.0.2.1` or `2001:db8::1`
  (no packet is sent), (2) point-to-point overlay interfaces, (3) all other
  interfaces, and (4) container and virtual bridges (`docker*`, `br-*`,
  `virbr*`, `cni*`, `podman*`, `veth*`, `bridge*`, `vmnet*`). Within each
  rank, IPv4 and IPv6 alternate with global IPv6 before unique-local; no
  address is dropped by interface name, addresses past the 8-address limit
  are reported in `NotAdvertised` (`net check` lists them), and `advertise`
  in `config.json` still replaces all of this. A machine's own list in a pull replaces what was learned
  from it before; an empty list changes nothing, so a listener that once
  advertised nothing is not forgotten by members that can reach it only
  at a stored address. The limit: an address of a machine that other
  members passed on (not its own word) stays in a book, tried last, until
  it has failed for a day and five attempts; and a machine that stops
  listening altogether is still dialled at its last list until then.
- **A name in `advertise`.** An entry can be `NAME:PORT` with a DNS name, so that a
  computer whose address changes is found again without a new invite. Members look it up
  at each new connection and dial only what the rule below lets through; the key is
  checked as for any address. Members test IP addresses only, so `reachable by peers`
  stays unknown for a computer that advertises names alone.
- **What is dialled on another machine's word** (`internal/addrbook/rule.go`,
  F5 and F54 of the 2026-11-25 review, D71). An address a member gives
  for itself in its own request, or lists for another member in a
  response, is its free choice, so it is kept only if it could be a
  member's (`AddrRefusal` finds nothing): a port of 1024 or more, or 443;
  an IP address that is not loopback, unspecified, in `0.0.0.0/8`,
  multicast, broadcast or link-local, has no zone, and is not an IPv6
  form that carries such an IPv4 address (NAT64, 6to4) or any IPv4
  address (IPv4-compatible, IPv4-translated, the local NAT64 prefix);
  or a host name that is not `localhost` and does not end in a number.
  Loopback is refused whoever gives it and however it connected: a
  listener behind a tunnel or a reverse proxy on its own computer sees
  every member's request come from loopback. Private ranges stay, since
  members on one LAN, VPN or overlay network find each other by them.
  `addrbook.Book.Rule` is the one answer to "would this be dialled", asked by
  pulls, file transfers, dial-back requests, net check and status; at
  the dial, `DialTargets` looks a name up once and dials only the
  addresses it gives that pass, as literal addresses, so a name cannot be
  checked as one address and dialled as another. Dialled as given: the
  addresses of an invite the person accepted, marked when the join is
  recorded and learned again from the recorded joins at every start
  (names, loopback and LAN addresses; a preview dials them but marks
  nothing). Nothing else: an address that completed a pinned handshake
  with the member is still another machine's word, since the key that
  answered there says nothing about whether this machine's person asked
  for it. Which addresses an invite gave is kept in memory only: any
  other stored address counts as another machine's word, so one an older
  version kept that the rule refuses, verified or not, is held, not
  dialled, shown by status, doctor and net check with why
  (`addrbook.Book.Held`; status and doctor say to join with an invite from
  that machine to have it dialled), and goes as a failing address does. Two machines on one computer work through the
  invite: the joiner dials the inviter's address as given; the inviter
  never dials the joiner's loopback address and gets its messages from
  its requests; a third reaches the others through the machine it
  joined. Each literal address dialled takes a token of the machine's
  budget (2 a second, burst 8) and of the peer's share (one every 2 s,
  burst 4, given back when the machine's budget then refuses) unless
  that very literal completed a pinned handshake with the peer; a name,
  verified or not, is charged for every address it resolves to, the
  first before it is looked up. An address the rule refuses costs no
  token of these or of the requester's budget.
  These cover pulls, file transfers and dial-back requests; a verified
  address, a join and its preview, net check probes and the dial-backs
  answered here have their own limits. `net check` probes a member's
  address as the pulls dial it and reports one they would not as not
  tried, with why; an address a person types for `net check HOST:PORT`
  is dialled as typed.

**No router port mapping (D88).** a2p2 asks no router to forward the
listening port: a router's answers carry no authentication, and the
core case (laptops that connect out, a hub that listens) does not need
it. A machine that must be reached forwards its port by hand and names
the address in `advertise`, or lives behind a hub or an overlay network.

**Remote control finds its way in both directions (D231).** A computer calls
another on a connection it dials. If the controlled one can only connect out, it
keeps a link open to each computer that has a permission from it, and is
called over that ([Protocol 4c](../protocol/04c-control.md)). `remote.Keeper`
decides when a link is opened again; `peer.Control` has the link, the calls and
their limits. These are apart from those of messages, and so are the connections.
What answers a call is given no way to call another computer, so control ends
after one hop.
