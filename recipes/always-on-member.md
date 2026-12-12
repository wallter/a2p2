# A hub: one always-on member

Use this when members are laptops that drop inbound connections, or are
never online together. One machine that is usually on, the hub, listens
where everyone can reach it and carries messages. Laptops only connect
out (`a2p2 net on --outbound-only`) and never dial each other.

What the hub's person can read, proxies and short codes for people are in
[Hub deployment](../docs/INSTALL.md#hub-deployment). Use a machine you
control: the hub must be a member of every room whose laptops cannot reach
each other.

## Set it up (on the hub)

1. Install the release binary, checked as the README does.
2. Run the daemon at boot: `~/.config/systemd/user/a2p2.service` with
   `[Service]` holding `ExecStart=%h/.local/bin/a2p2 daemon --wait`,
   `Restart=always` and `RestartSec=3`, and `[Install]` holding `WantedBy=default.target`;
   then `systemctl --user enable --now a2p2` (a person runs `loginctl
   enable-linger "$USER"`). On macOS use a launchd agent. Commands that
   need a daemon start one if none runs, so one may be there before the
   service's: with `--wait` the service's daemon takes over when that one ends.
   Run `a2p2 stop` once to hand over now. To upgrade, or to keep the daemon
   off, run `systemctl --user stop a2p2` and then `a2p2 stop`, as a daemon
   started by a command may still run. Replace the program, then
   `systemctl --user start a2p2`.
3. A person runs `a2p2 net on` at a terminal and types `yes`. It listens on
   `0.0.0.0:7423`; open it in the firewalls.

## Rooms, invites and approvals happen on the hub

A laptop that connects out only cannot issue an invite, and a room made on
a laptop cannot gain a member. So:

1. Hub: `a2p2 room create team`, then `a2p2 invite team`. Send the
   invite privately.
2. Laptop: `a2p2 net check --invite TOKEN` (tests the invite's address), then
   `a2p2 net on --outbound-only`, then `a2p2 join`.
3. Hub, over SSH: `a2p2 confirm`, comparing the full fingerprint with the
   laptop's (README, two-machine steps). The hub's person approves every join.
4. Laptop: `a2p2 net check` says whether it reaches the hub.
5. For people: with `"introducer": "<hub node id>@HOST:7423"` in a laptop's
   `config.json`, `a2p2 invite team --short` on the hub prints a code such as
   `K7Q-4MX` (10 minutes, once); the person types `a2p2 join K7Q-4MX`.

## When something fails

- **Hub restart.** Laptops back off up to five minutes, then deliver.
  After a start the hub signs nothing until it has caught up, and it dials
  no laptop, so `a2p2 confirm` refuses (not caught up) until a member
  pulls from it and names only heads the hub holds; then it works again.
- **Hub down.** No message reaches another laptop. With two hubs, both
  members that listen, laptops use whichever answers; both read everything.
- **Hub restored from a backup.** It knows the room only as of the backup.
  It refuses a laptop admitted since until a pull has brought it the
  missing log, and cannot dial one to ask, so invite that laptop again.
  Approve only after pulls: signing before it catches up may reuse a
  position it signed (the override is recorded).
- **Disk lost.** A new home is a new key, not a member: back the home up.
  Two laptop admins cannot vote a hub out without a path to each other.
