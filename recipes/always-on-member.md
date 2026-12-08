# A hub: one always-on member

Use this when members are laptops that drop inbound connections, or are
never online together. One machine that is usually on, the hub, listens
where everyone can reach it and carries messages. Laptops only connect
out (`a2p2 net on --outbound-only`) and never dial each other.

This has run as a hub with two outbound-only daemons on one computer over
loopback, in in-memory network tests, and in `make chaos TOPOLOGY=hub`
(Docker containers, through kills, splits and restarts). It has not run on
a real second machine.

**The hub's person can read every message, file and member list of every
room the hub is in**, and so can whoever controls its host: use a machine
you control. It must be a member of every room whose laptops cannot reach
each other.

## Set it up (on the hub)

1. Install the release binary, checked as the README does.
2. Run the daemon at boot: `~/.config/systemd/user/a2p2.service` with
   `[Service]` holding `ExecStart=%h/.local/bin/a2p2 daemon` and
   `Restart=on-failure`, and `[Install]` holding `WantedBy=default.target`;
   then `systemctl --user enable --now a2p2` (a person runs `loginctl
   enable-linger "$USER"`). On macOS use a launchd agent. If a daemon
   already runs, run `a2p2 stop` first.
3. A person runs `a2p2 net on` at a terminal and types `yes`. It listens on
   `0.0.0.0:7423`; open it in the firewalls.

## Rooms, invites and approvals happen on the hub

A laptop that connects out only cannot issue an invite, and a room made on
a laptop cannot gain a member. So:

1. Hub: `a2p2 room create team`, then `a2p2 room invite team`. Send the
   invite privately.
2. Laptop: `a2p2 net check --invite TOKEN` (tests the invite's address), then
   `a2p2 net on --outbound-only`, then `a2p2 join`.
3. Hub, over SSH: `a2p2 confirm`, comparing the full fingerprint with the
   laptop's (README, two-machine steps). The hub's person approves every join.
4. Laptop: `a2p2 net check` says whether it reaches the hub.

## When something fails

- **Hub restart.** Laptops back off up to five minutes, then deliver. A hub signs nothing after a start until it has
  caught up from another member, and it dials none of them, so
  `a2p2 confirm` there refuses (not caught up) until a member pulls from
  it and the hub then holds every log head that member named. Then
  approvals work again without an override.
- **Hub down.** No message reaches another laptop. With two hubs, both
  members that listen, laptops use whichever answers; both read everything.
- **Hub restored from a backup.** It knows the room only as of the backup.
  It refuses a laptop admitted since until a pull has brought it the
  missing log, and cannot dial one to ask, so invite that laptop again.
  Signing before it has caught up may reuse a position it signed, so
  approve only after pulls; the override is recorded and a pull can still
  leave it behind.
- **Disk lost.** A new home is a new key, not a member: back the home up.
  Two laptop admins cannot vote a hub out without a path to each other.
