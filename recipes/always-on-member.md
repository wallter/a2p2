# Keep a room available through a hub

If your laptops are rarely online together, give them a shared hub.
Each laptop connects to the hub and picks up messages when it comes
back online. The laptops never need to connect directly to each other.

Choose a machine you trust. The hub joins each room and can read its
messages. See [hub deployment](../docs/INSTALL.md#hub-deployment) for
network requirements.

## Set up the hub

1. Install and verify the release binary.
2. On Linux, [run a2p2 as a user service](../docs/INSTALL.md#run-a2p2-with-systemd).
   On macOS use a launchd agent. If a CLI command already started a daemon,
   run `a2p2 stop` to let the waiting service take over.
3. A person runs `a2p2 net on` at a terminal and types `yes`. It listens on
   `0.0.0.0:7423`; open it in the firewalls directly (do not put a
   TLS-terminating or source-IP-rewriting NAT proxy in front of it, since
   mutual TLS requires end-to-end connections and collapsing client IPs merges
   per-source rate limits).

## Rooms, invites and approvals happen on the hub

A laptop that connects out only cannot issue an invite, and a room made on
a laptop cannot gain a member. So:

1. Hub: `a2p2 invite team` (it makes the room). Send the
   invite privately.
2. Laptop: `a2p2 net check --invite TOKEN` (tests the invite's address), then
   `a2p2 net on --outbound-only`, then `a2p2 join`.
3. Hub, over SSH: `a2p2 confirm`, comparing the full fingerprint with the
   laptop's (README, two-machine steps). The hub's person approves every join.
4. Laptop: `a2p2 net check` says whether it reaches the hub.

## When something fails

- **Hub restart.** Laptops back off up to five minutes, then deliver.
  After a start the hub signs nothing until it has caught up, and it dials
  no laptop, so `a2p2 confirm` refuses (not caught up) until a member
  pulls from it and names only heads the hub holds; then it works again.
- **Hub down.** If the hub is the only path between laptops, messages
  wait for it to return. A second reachable room member can relay them
  even when every admin is offline. Both hubs can read room messages.
- **Hub restored from a backup.** It knows the room only as of the backup.
  It refuses a laptop admitted since until a pull has brought it the
  missing log, and cannot dial one to ask, so invite that laptop again.
  Approve only after pulls: signing before it catches up may reuse a
  position it signed (the override is recorded).
- **Disk lost.** A new home is a new key, not a member: back the home up.
  Two laptop admins cannot vote a hub out without a path to each other.
