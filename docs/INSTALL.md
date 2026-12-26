# Installing a2p2

Start with the [standard installation](../README.md#install) for macOS or
Linux. If you’re setting up an agent, use the
[agent instructions](../README.md#if-you-are-an-ai-agent-asked-to-install-a2p2)
or [llms.txt](../llms.txt). Installing the binary and changing a tool’s
configuration are separate steps.

[Pin a release](#the-installer-at-a-fixed-version) ·
[Upgrade](#upgrading) · [Remove](#removing-a2p2) · [Server](#a-server-without-a-screen) ·
[Hub](#hub-deployment) ·
[Reachability](#reaching-a-machine) · [Alerts](#alerts-with-the-console-closed) ·
[Windows](#on-windows)

## The installer at a fixed version

The standard installer comes from the development branch and takes the latest
release. To reproduce a setup, use one tag for the script and the binary, in a
fresh directory, and read the script before the last line.

```sh
curl -fsSL https://raw.githubusercontent.com/wallter/a2p2/v0.24.0/install.sh -o install.sh
cat install.sh
A2P2_VERSION=v0.24.0 sh install.sh
```

The script checks the binary against `SHA256SUMS` of the same release. That
finds a damaged download, not a compromised release. With
`A2P2_VERIFY_ATTESTATION=1` it also runs `gh attestation verify` (GitHub CLI,
signed in) and installs nothing unless the build is from that tag's release
workflow (releases from 0.3.0). The attestation proves which workflow and
commit built the file, not that the code is safe. The binaries are not
code-signed or notarised.

## Which install directories `install.sh` refuses

Every hook and MCP server runs the installed `a2p2` as you, so the installer
refuses a directory that another user could write: one that everybody may
write (unless sticky), one owned by another user, or one that a group with
other members may write. It checks each directory above and each symbolic
link. The default is `~/.local/bin`. It does not read access control lists or
network accounts: check those with `getfacl DIR` (macOS: `ls -le DIR`).

## From a release binary

Each [release](https://github.com/wallter/a2p2/releases) has one executable per
platform (`a2p2_linux_<arch>`, `a2p2_darwin_<arch>`,
`a2p2_windows_<arch>.exe`; `arm64` or `amd64`) and a `SHA256SUMS` file. Get
both from one release. This moves the file into place only if the sum is right
(on Linux, `sha256sum -c`):

```sh
awk '$2 == "a2p2_darwin_arm64"' SHA256SUMS | shasum -a 256 -c &&
  chmod +x a2p2_darwin_arm64 && mv a2p2_darwin_arm64 /usr/local/bin/a2p2
```

Replace an old binary with `mv`, not `cp`: macOS can kill a binary that was
overwritten in place. [Build from source](#build-from-source) is the other way.

## Build from source

With Make and Go 1.27.5 or later. This builds `main`, including [unreleased
changes](../CHANGELOG.md).

```sh
git clone https://github.com/wallter/a2p2 && cd a2p2 && make build
mkdir -p ~/.local/bin && cp bin/a2p2 ~/.local/bin/a2p2
```

`go install github.com/wallter/a2p2/cmd/a2p2@latest` builds the latest tag.
Connect harnesses with the installed copy: the configuration records its path.

## Upgrading

Agent sessions can stay open. The MCP server of an open session goes over to
the installed version at its first tool call after the new daemon has started,
in the same process, and keeps the session's name. The session loses no call.
Three cases still need the session (or its a2p2 server) started again:

- The server is of a release before this ability: its `a2p2 version --json`
  has no `mcp_handover`, or another number than the new one.
- Windows, which cannot replace a running program.
- `whoami` shows `different_versions`, or a tool answers `version_mismatch`.

An upgrade that changes the database [copies it first](#going-back-after-an-upgrade).

1. Run the installer again, or move the new binary into place (see [From a
   release binary](#from-a-release-binary)). Do not write into the old file.
2. Run `a2p2 stop`, or restart the service.
3. Run any a2p2 command, which starts the new daemon if no service has, then
   `a2p2 doctor`. If it reports a changed binary path or an outdated
   harness setup, run `a2p2 install NAME` again.

Update the machines of a room soon after each other. The
[changelog](../CHANGELOG.md) of the release says whether an older one can stay
in the room meanwhile, and what else the release needs. Read it first.

### Check that the new build can use your home

The installers run `version --check-schema` on the downloaded binary before
they replace the old one. If the new build cannot read your database, the old
binary stays. No daemon starts and nothing is migrated by the check.

To look yourself, run the new binary against the home you use:

```sh
bin/a2p2 version --check-schema
bin/a2p2 version --check-schema --daemon --json
```

The first works with the daemon stopped. The second also asks the running
build. Neither starts a daemon or changes the database.

| `schema.status` | Next step |
|---|---|
| `current` | Nothing to do for the schema. |
| `migration_required` | Starting the new one copies the database, then migrates it. |
| an error, `outside this build's range` | An older home: install a release that can still read it (the [changelog](../CHANGELOG.md) names them), run one command, then upgrade again. A newer home: keep the newer a2p2. |

`a2p2 version --daemon` compares the command with the running daemon and does
not start one. If `whoami` shows `different_versions` in an open harness,
reconnect its a2p2 server or restart the session.

From a source checkout you can check that the new build and the installed one
still exchange messages, in temporary homes
([two versions on loopback](TESTING.md#test-two-versions-on-loopback)):

```sh
make demo-test A2P2_TEST_PREVIOUS="$(command -v a2p2)"
```

## Going back after an upgrade

Before a version changes the database, its first start copies it to
`before-upgrade-N.db` in the home, where `N` is the old schema. If it cannot,
for lack of disk space or otherwise, it does not upgrade and says so; free the
space, or keep the version you had. The copy is removed after 14 days. `a2p2 doctor` and the daemon log say where it
is. To go back:

1. Close the agent sessions, stop the service if there is one, and install the
   older version.
2. Run `a2p2 stop`. Then, in the home:

   ```sh
   cd ~/.a2p2 && rm -f a2p2.db-wal a2p2.db-shm && cp before-upgrade-27.db a2p2.db
   ```

3. Start a2p2 again.

The copy knows nothing of what came after the upgrade. What other machines
hold comes back from them.

## Back up, or move to another computer

`a2p2 backup [FILE]` writes one tar file, also while the daemon runs: the
database, the machine's key, `config.json` and the stored file bytes. It does
not take what can be fetched again or belongs to one computer (copies given to
agents, partial downloads, harness install records, the log). The file holds
the private key of this machine, unencrypted: keep it as you keep a password.
Only you can read it on Linux and macOS; on Windows it takes the permissions of
the folder it is in.

To restore it, on the same computer after a loss or on a new one:

1. **Never run one home on two computers.** Stop a2p2 on the old computer for
   good and remove its home there.
2. Install a2p2. The home must be empty; if one is there, `a2p2 stop` and move
   it aside (`mv ~/.a2p2 ~/.a2p2-old`).
3. `a2p2 backup --restore FILE`, then `a2p2 status`, then `a2p2 install NAME`
   for each harness.

A restored machine keeps its identity, rooms and messages as of the backup. It
starts a new stream for what it writes, so no message forks. It signs no room
change until it has [caught up](REQUIREMENTS.md#6-limits-in-plain-words) with
another member, unless a person overrides that when confirming; do not, since a
change signed after the backup may hold the same place in the room's log. Agents may be shown a message again. If the new computer has
another address, check it with `a2p2 net check`. A backup from an older
version is upgraded as usual.

## Removing a2p2

1. For each shared room, ask an admin to run `a2p2 room remove ROOM MACHINE`
   for this machine.
2. Close the agent sessions that use a2p2 (their a2p2 server starts the daemon
   again). If you made a service, run
   `systemctl --user disable --now a2p2` and delete its unit file.
3. In your own terminal, run `a2p2 uninstall --all` (`--dry-run` shows what it
   would do). It takes a2p2 out of every harness, stops the daemon and prints
   the two paths that are left. It deletes neither. `a2p2 uninstall NAME` takes
   one harness and leaves the daemon alone.
4. Delete the binary (`~/.local/bin/a2p2`; on Windows
   `%LOCALAPPDATA%\a2p2\bin\a2p2.exe`).
5. Delete the home, `~/.a2p2` (or `A2P2_HOME`). This removes the machine's
   identity key, its memberships and all messages and files. It cannot be
   undone. Other members keep their copies.

If `uninstall --all` says that something stays, do what it says and run it
again before you delete anything. If the home is already gone, `uninstall`
still finds a2p2's hooks and entries by the program they run.

## Run a2p2 with systemd

On Linux with systemd, save this as `~/.config/systemd/user/a2p2.service`.
Adjust the path if you installed the binary elsewhere.

```ini
[Service]
ExecStart=%h/.local/bin/a2p2 daemon --wait
Restart=always
RestartSec=3
RestartPreventExitStatus=4 5 6
UMask=0077
LimitNOFILE=4096
LimitCORE=0

[Install]
WantedBy=default.target
```

Run `systemctl --user daemon-reload` and `systemctl --user enable --now a2p2`.
For startup at boot before login, a person runs `loginctl enable-linger "$USER"`.

If a CLI command already started the daemon, the service waits until
it exits. Run `a2p2 stop` to hand over to the service. Exit 4 means the database
schema is too old, exit 5 that it is too new, and exit 6 that the copy before an
upgrade could not be made. The service above leaves it stopped so you can
[check upgrade options](#upgrading).

After replacing the binary, run `systemctl --user stop a2p2`, then `a2p2 stop`
for any daemon started by the CLI, then `systemctl --user start a2p2`.

## Let your agent connect two computers

Connecting two computers asks a person several times. To let your agents do
it while you are away, allow it once on each computer, in your own terminal.

1. On each computer, read its full id: `a2p2 status --fingerprint`.
2. On the computer with the room (make it first with
   `a2p2 room create gpu`):

   ```sh
   a2p2 allow setup --room gpu --machine "ID OF THE OTHER" --for 3d
   ```

3. On the computer that joins:

   ```sh
   a2p2 allow setup --join --from "ID OF THE FIRST" --for 3d
   ```

Each shows what it allows, with the address it may listen on and the time
it ends, and asks you to type yes. Then tell your agent to connect them. It
runs, with no terminal:

- on the first: `a2p2 net on`, then `a2p2 invite gpu`;
- on the second: `a2p2 net on`, then `a2p2 join` with the invite on
  standard input, within 10 minutes.

How the invite gets from one to the other is up to you and your agent, for
example over SSH. If the second computer cannot reach the first, nothing
here changes that: see [Hub deployment](#hub-deployment).

When you are back, `a2p2 status` or the page shows what happened: which
computer was let in, the port opened, and what was refused.
`a2p2 allow dismiss` marks it as read. `a2p2 allow stop` ends a permission
early; `a2p2 net off` and `a2p2 room remove` undo what was set up. Without
`--for` a permission lasts an hour, and only then may you leave out
`--machine`; anyone who gets the invite could then use it. What this means
for security is in [SECURITY.md](../SECURITY.md). It works only for a room
whose one admin is the first computer.

## A server without a screen

A server or a container joins a room by a script, with no terminal and no
question:

```sh
a2p2 join --person --no-wait < /run/secrets/a2p2-invite
```

- The invite is a secret: give it on standard input, not as an argument. It
  works once, for one computer, within 30 minutes.
- The room's admin decides as always: with `a2p2 confirm`, or before, with
  `a2p2 allow setup --room ROOM --machine ID`, where `ID` is what
  `a2p2 status --fingerprint` shows on the server. An invite that is then made
  without a terminal, as an agent does, needs no more yes.
- Networking that was off connects out only. An invite for an admin is refused.
- Keep the a2p2 home (`~/.a2p2`, or `A2P2_HOME`) on a volume. It holds the
  computer's key; without it a new container is a stranger and needs a new
  invite. With it, the same command at each start does no harm: exit 0 when it
  joined or still waits for the admin.
- Exit 1 says why it did not join. If the admin cannot be reached, the invite
  still works: try again after a minute. If it was used elsewhere, expired or
  declined, ask for a new one. When the admin declines later, `a2p2 status` and
  `a2p2 doctor` say so for a week after the join.

Joining gives the server no right to see sessions or answer prompts on any
computer. The recipe [incident room](../recipes/incident-room.md) has a bot ask your agents.

## Let another computer of yours read and write here

Two computers that share a room only exchange that room's messages. To let one of them
also read everything on the other and write there as you, allow it on the computer that is
to be seen, in your own terminal:

```sh
a2p2 allow remote
```

It lists the computers that share a room with this one, each with its full id, and asks for the
number of one. A computer picks its own name, so compare the id with `a2p2 status --fingerprint`
there. A script or a note that has the id can give it: `--computer "FULL ID"`. Then it shows what the other computer can do and until when (90 days; `--for 30d` changes that),
and asks you to type yes. `--may see` allows only reading. `a2p2 allow list` shows it,
`a2p2 remote log` what the other computer did, and `a2p2 allow stop` ends it at once.

On the other computer, Sessions on the page shows what the agents do on all of them and
opens each, or use the terminal:

```sh
a2p2 remote                           # which computers, and whether they can be used
a2p2 remote mail COMPUTER             # what waits for you there
a2p2 remote send COMPUTER --to AGENT "go on"
```

### Answer permission prompts from there

When Claude Code, Codex or OpenCode asks whether it may run a command, you can also answer from
the page: open Sessions, then "Look and answer". On the page of the same computer this needs
nothing more than an open page. To answer from another computer, name that right:

```sh
a2p2 allow remote --may see,write,approve
```

There, use Sessions on the page, or `a2p2 remote prompts COMPUTER` and
`a2p2 remote answer COMPUTER ID`. You can allow once or deny. The question also stays in the
session, and the first answer counts. For Claude Code run `a2p2 install claude` again after an update
from v0.23, then open a new session. Prompts of its sub-agents, and those that were asked while no
page was open and no computer had the right, are answered in the session. A phone cannot answer
prompts yet.

### A computer without a screen

For a computer without a screen, put it into `config.json` in the home before the daemon
starts:

```json
{"remote": [{"computer": "FULL ID", "may": ["see", "write"], "until": "2027-03-31"}]}
```

`a2p2 allow stop` wins over the file. What this means for security is in
[SECURITY.md](../SECURITY.md#another-computer-that-may-see-and-write).

## Use the page from a phone

The page of this computer also works on a phone or tablet, with every computer that allows
this one. It needs Tailscale on both, signed in to the same account. Choose a computer that
is always on and that you trust most.

At the computer, in your own terminal, also over SSH:

```sh
tailscale whois $(tailscale ip -4)    # your login, and the computer's full name
a2p2 remote door on --origin "https://FULL-NAME.ts.net" --owner "LOGIN"
```

It says what opens and asks you to type yes. Then it prints one `tailscale serve` command:
run that yourself. The first time, Tailscale may print a link at which you switch HTTPS on.
The full name of the computer then stands in a public list of certificates.

On the phone:

1. Switch Tailscale on, and open the address in Safari (iPhone, iPad) or Chrome (Android).
   Do not use a private tab: it forgets the sign-in.
2. For an icon, add it to the Home Screen now: on an iPhone Share, then Add to Home Screen; on
   Android the menu, then Add to Home screen. On an iPhone open it from the icon before you
   go on, since the icon and Safari sign in separately.
3. The page shows a code. At the computer run `a2p2 allow device`, type the code, check that
   it names your phone, and type yes. `--may see` allows only reading, `--for 30d` a shorter
   time than 90 days.

The page opens by itself. While it is open it shows what is new; it does not wake the phone.

`a2p2 allow list` shows each device, `a2p2 allow stop` ends one or all, and Sign out on the
phone ends that one. A phone that is not used for 30 days is out. `a2p2 remote door off`
closes the door, and `tailscale serve --https=443 off` takes the address away.

`a2p2 net off` does not close the door. The phone can still use this computer, but not the
others behind it.

If the phone shows "refused", `a2p2 remote door` says why. If you lose the phone, see
[SECURITY.md](../SECURITY.md#a-phone-that-may-see-and-write).

## Hub deployment

One always-on member listens at an address everyone can reach. Laptops run
`a2p2 net on --outbound-only`: they pull from the hub and from nobody
else. Create each room on the hub, issue the invites there, join from
each laptop and approve each join on the hub, because a laptop that only
dials out cannot issue an invite. Every feature works through the hub
alone (the test `TestInAHubRoomEveryFeatureWorksThroughTheHubAlone`), as
long as the hub carries files (the `carry` setting) and its storage limits
are not hit. The
hub stores and can read every message of its rooms, so does the person who
runs it, and it can leave messages out without any sign. Use a machine you
control.

- **Do not terminate TLS at a reverse proxy.** Peer traffic uses mutual TLS
  with per-machine self-signed certificates and a post-quantum session proof;
  terminating TLS in front of `a2p2` breaks peer authentication.
- **Avoid source-IP-collapsing proxies and container userland NAT.** If an L4
  proxy or Docker bridge NAT rewrites every remote client's source IP to the
  proxy's own address, all strangers and peers share a single per-source
  connection and rate-limit bucket (one abusive caller can starve every other
  client). Expose port `7423` directly, over a private overlay (Tailscale /
  WireGuard), or with host networking.
- **Encrypt backups.** [`a2p2 backup`](#back-up-or-move-to-another-computer)
  works while the hub runs; the file holds `identity.key` unencrypted.

### Set up the hub

1. Install the release binary.
2. On Linux, [run a2p2 as a user service](#run-a2p2-with-systemd); on macOS use
   a launchd agent. If a command already started a daemon, run `a2p2 stop` so
   that the service takes over.
3. A person runs `a2p2 net on` at a terminal and types `yes`. It listens on
   `0.0.0.0:7423`; open that port in the firewalls.

Rooms, invites and approvals happen on the hub. A laptop that only connects
out cannot issue an invite.

1. Hub: `a2p2 invite team` (it makes the room and waits). Send the invite privately.
2. Laptop: `a2p2 join`, then paste the invite. With networking off it turns it
   on to connect out only.
3. Hub: `invite` asks; compare the full fingerprint with the laptop's. The
   hub's person approves every join. After Ctrl-C or a closed SSH session, run
   `a2p2 confirm`.
4. Laptop: `a2p2 net check` says whether it reaches the hub.

### When the hub fails

- **Restart.** Laptops back off for up to five minutes, then deliver. A
  restarted hub signs nothing until it has caught up, and it dials no laptop,
  so `a2p2 confirm` refuses (`not_caught_up`) until a member has pulled from it.
- **Down.** If the hub is the only path between laptops, messages wait for it.
  A second reachable member can carry them, also while every admin is offline.
- **Restored from a backup.** It knows the room only as of the backup. It
  refuses a laptop admitted since, until a pull brings it the missing log, and
  cannot dial one to ask: invite that laptop again, and approve only after
  pulls.
- **Disk lost.** A new home is a new key, not a member: keep an `a2p2 backup`. Two
  laptop admins cannot vote a hub out without a path to each other.

## Reaching a machine

a2p2 does not ask a router to open a port. When a machine cannot be reached
from outside, use one of these:

1. **A [hub](#hub-deployment)**: one always-on member that everyone can reach.
2. **A forwarded port.** Forward TCP 7423 on the router to the machine, run
   `a2p2 net on`, and give out the address with `"advertise"` in `config.json`.
3. **A private overlay network**, such as WireGuard or Tailscale. a2p2 runs
   over it unchanged and includes none. Overlays are not tried (TRACE, N3).
4. **A third computer with SSH** that both reach: forward one of its ports
   back ([recipe](../recipes/over-ssh.md)).

Listen on one address with `a2p2 net on 100.64.0.5:7423` (a person runs it
and types `yes`), which advertises only that address. Or listen everywhere
with `a2p2 net on` and say which address to give out in `config.json` in the
a2p2 home:

```text
{"advertise": ["100.64.0.5:7423"]}
```

The entry replaces the detected addresses and is read when the daemon starts,
so run `a2p2 stop` and then any command. Write each entry as `IP:PORT`, or as
`NAME:PORT` with a DNS name if the machine's address changes: the others look the
name up again when they connect. The
listener is open on every interface, so close port 7423 on the ones you do
not mean to serve. A full-tunnel VPN can block the local network while it is
up: advertise a second address that works through the VPN, and each pull tries
the addresses in turn.

**When the address of a machine changes**, those that it can reach learn the new one
from it. A machine that only connects out to it cannot: `a2p2 status`, `a2p2 doctor` and
a send there say that it does not answer, and since when. Then run `a2p2 invite ROOM` on
the machine that moved and `a2p2 join` on the other. Nobody has to confirm it, and
membership, role and messages stay as they are.

Check with `a2p2 net check` (every member: reached, refused or timed out), or
before a room exists with `a2p2 net check HOST:PORT` or
`a2p2 net check --invite`. See [reachability](design/11a-net-check.md). An
overlay operator can see which machines talk and when, but cannot read the
messages or stand in for a member.

## Alerts with the console closed

For the person. `a2p2 doctor --wait 120` returns at once if a question, a file
request or a room problem waits, and otherwise waits up to two minutes. Open
`a2p2 ui` to see it. To keep message text out of the notification, print a
bell and a fixed line (needs jq):

```sh
set -o pipefail
a2p2 doctor --wait 120 --json | jq -r 'if any(.[]; .name | startswith("waiting: ")) then "\u0007Check a2p2" else "Nothing waits." end'
```

The command lists what is open and leaves it there, so do not repeat it in a
tight loop. Without `--wait`, `a2p2 doctor` shows the newest five among its checks,
one short line each. `--json` has all of each text.

## Going back to an older version

A release that changes the database schema says so in the
[changelog](../CHANGELOG.md). After a new version has opened your home
once and migrated it, a build that cannot read the new schema refuses
to start. Use a build that supports that schema. There is no downgrade. If you may need to go
back, keep a copy of the home made before upgrading: close the agent
sessions that use a2p2 (they start the daemon), run `a2p2 stop` (if a service
runs the daemon, stop the service first: it would start again), and copy the
whole directory (`~/.a2p2`, or `A2P2_HOME`). To go back, stop a2p2
again, put the copy in place of the home and install the older binary.
What this machine wrote or read since the copy is gone from it; messages
other members still hold come back when it pulls from them, if they run a
version that can share the room.

## On Windows

`install.ps1` does what `install.sh` does, into `$env:A2P2_INSTALL_DIR`
(default `%LOCALAPPDATA%\a2p2\bin`). Download it, read it, then run it:
`irm https://raw.githubusercontent.com/wallter/a2p2/main/install.ps1 -OutFile install.ps1`.

a2p2 runs on Windows 10 (1803 or later) and 11; its tests pass on Windows
Server 2025 amd64 (2026-11-24). arm64 is built, not run; the page in a Windows
browser and another Windows user's access to your daemon are not tried.
`a2p2 install` and `a2p2 uninstall NAME` are not supported there: they say so
and change no harness. `a2p2 uninstall --all` stops the daemon and names the
paths to delete.

- Keep `a2p2.exe` in a directory only you can change. If your user name has a
  space, let `install.ps1` make it (`$env:A2P2_INSTALL_DIR = 'C:\a2p2'`, a
  folder that does not exist yet): a folder made by hand under `C:\` lets every
  signed-in user replace files, and the installer refuses one.
- State lives in `%USERPROFILE%\.a2p2` (or `A2P2_HOME`), readable by your user
  only.
- `confirm`, `net` and joining need a console window (Windows Terminal,
  PowerShell or `cmd`), not Git Bash's mintty.
