# Reaching a machine without router mapping

a2p2 does not ask a router to open a port. When a machine cannot be reached
from outside by itself, there are three ways:

1. **A hub.** One always-on member listens at an address everyone can
   reach; the others connect out only. See [a hub](always-on-member.md).
   Use it when members are laptops that drop inbound connections.
2. **A forwarded port.** Forward TCP port 7423 on the router to the machine
   by hand, run `a2p2 net on`, and give out the address people reach it at
   with `"advertise"` in `config.json` (below).
3. **A private overlay network**, such as WireGuard or Tailscale: a2p2 runs
   over it unchanged, needs none and includes none. The steps follow the
   design and the tests with real daemons in containers; overlays used
   unchanged are not tried (TRACE, N3).

## Choose how each listener is addressed

Find the machine's address (the overlay's own tool shows it). Then pick one:

- Listen on that address only: `a2p2 net on 100.64.0.5:7423`. A person
  runs it at a terminal and types `yes`. It advertises that address only.
- Listen on all addresses and say which to give out. Run `a2p2 net on`, and
  add this to `config.json` in the a2p2 home:

  ```text
  {"advertise": ["100.64.0.5:7423"]}
  ```

  The "advertise" entry replaces the addresses the daemon would detect. It
  is read when the daemon starts, so run `a2p2 stop` and then any a2p2
  command. Write each entry as IP:PORT. The listener is open on every
  interface, so close port 7423 on the ones you do not mean to serve.

A machine that cannot accept connections uses `a2p2 net on --outbound-only`
and needs one member the others can reach: see [a hub](always-on-member.md).

**A full-tunnel VPN.** A VPN that routes everything through itself can
block the local network while it is up. a2p2 does not work around that: it
dials again, at most once in 30 s per peer, when the network changes. To keep
a path open meanwhile, advertise a second address that works through the VPN
(an overlay address) next to the LAN one; each pull tries the addresses in
turn and uses the first that answers.

## Check it

1. `a2p2 net check` lists the addresses advertised and, for each member,
   whether it was reached, refused or timed out.
2. Before a room exists, `a2p2 net check HOST:PORT` or
   `a2p2 net check --invite` tests an address.
3. Then invite and join as the README's two-machine steps say.

An overlay that gives out `fc00::/7` addresses has them advertised after
the others; a machine tries one only if it holds an address in the same /48
now (DESIGN section 11). The overlay's operator can see which machines talk
to each other, and when, but cannot read the messages (pinned TLS) or stand
in for a member: a2p2 checks each machine's key, not its address.
