# Installing a2p2

Start with the [standard installation](../README.md#install) for macOS or
Linux. If you’re setting up an agent, use the
[agent instructions](../README.md#if-you-are-an-ai-agent-asked-to-install-a2p2)
or [llms.txt](../llms.txt). Installing the binary and changing a tool’s
configuration are separate steps.

[Pin a release](#the-installer-at-a-fixed-version) ·
[Upgrade an existing installation](#upgrading) · [Windows](#on-windows)

## The installer at a fixed version

The standard installer comes from the development branch and selects the
latest published binary. To reproduce a setup, use the same release tag
for the script and the binary. Run these commands in a fresh directory.
Inspect the script before running the last line.

```sh
curl -fsSL https://raw.githubusercontent.com/wallter/a2p2/v0.13.0/install.sh -o install.sh
cat install.sh
A2P2_VERSION=v0.13.0 sh install.sh
```

The checksum the script checks comes from the same release, so this
catches a corrupted download, not a compromised release: whoever can
replace the binary can replace its line in `SHA256SUMS` too. By default
the installer checks SHA-256 only, does not need the GitHub CLI, and says
so after the check. From version 0.3.0, releases also carry an attestation
from the release workflow. With `A2P2_VERIFY_ATTESTATION=1` the installer runs
`gh attestation verify` on the download and installs nothing unless it
passes (needs the GitHub CLI, signed in; it refuses a release up to
0.2.3). The attestation must be from the tag it downloads, so an attested
build of an older tag is refused. Without `A2P2_VERSION` it asks `gh` for
the tag of the latest release; someone who can edit releases can mark an
older release as the latest, so set `A2P2_VERSION` to rule that out. To
check a downloaded binary of vX.Y.Z by hand, run `gh attestation verify
a2p2_<os>_<arch> --repo wallter/a2p2 --signer-workflow
wallter/a2p2/.github/workflows/release.yml --source-ref refs/tags/vX.Y.Z`.
It proves which workflow and commit built the file, not that the code is
safe. Releases up to 0.2.3 have none.
The binaries are not code-signed or notarised.

## Which install directories `install.sh` refuses

Every hook and MCP server runs the installed `a2p2` as you, so the
installer refuses a directory where it can see that another user could
replace it. It checks the install directory and each one above it, and
the real path behind each symbolic link, with trailing slashes taken
off. It refuses:

- a directory every user may write, unless it has the sticky bit (as
  `/tmp` has);
- a directory owned by a user other than you or root, and a symbolic
  link owned by another user;
- a directory a group may write (its mode bits, without the sticky bit)
  when that group has a member other than you and root. The members are
  the group's listed members and the users whose primary group it is,
  as `getent` lists them, or `dscacheutil` and `dscl` on macOS;
- on macOS, a directory a group may write when the group holds accounts
  it does not list: `everyone`, `localaccounts` and `netaccounts`, and
  any group that `dsmemberutil` says the account `nobody` is in.

A group of only you and root is accepted with a note: on a Mac used by
one person, Homebrew's `/opt/homebrew/bin` may be written by the group
`admin`, whose members are you and root. A directory in your own group
of your name is accepted without a note. When no tool can list the
group, the installer prints a note and installs: check the group
yourself. The default, `~/.local/bin`, is made with mode 0755 when it is
missing.

It does not read access control lists (ACLs), nested groups, or accounts
of a network directory that the system does not list, so an ACL can let
another user write a directory that passes, and a group can have members
it does not see. On macOS, `ls -le DIR` shows a directory's ACL; on
Linux, `getfacl DIR`.

## From a release binary

Each [release](https://github.com/wallter/a2p2/releases) has one executable
per platform and a `SHA256SUMS` file. Choose `a2p2_linux_<arch>`,
`a2p2_darwin_<arch>` for macOS, or `a2p2_windows_<arch>.exe` for
[Windows](#on-windows). Use `arm64` for Apple silicon or other 64-bit Arm
machines and `amd64` for 64-bit Intel or AMD machines. Linux builds are
static. macOS and Windows builds use libraries included with the OS.

Download your binary and
`SHA256SUMS` from the same release. On an Apple silicon Mac, this checks
the binary and moves it into place only if it prints
`a2p2_darwin_arm64: OK` (on Linux, use `sha256sum -c`):

```sh
awk '$2 == "a2p2_darwin_arm64"' SHA256SUMS | shasum -a 256 -c &&
  chmod +x a2p2_darwin_arm64 && mv a2p2_darwin_arm64 /usr/local/bin/a2p2
```

To replace an a2p2 you already have, move the new file into place with
`mv`, as above. Do not copy it over the old file (`cp`): on macOS a binary
overwritten in place can be killed when it starts (seen as exit status
137). The installer avoids this by staging a copy and renaming it. For an
existing installation, follow the [upgrade steps](#upgrading) below.

## Upgrading

**Before switching from v0.7.0 to v0.13.0**, keep the previous
binary and its entire home. Version 0.7.0 uses database schema 20. v0.13.0
can upgrade schemas 24–26 and opens schema 27. There is no direct migration
from 20. To keep reading existing mail, use v0.7.0 with its original home.

On macOS or Linux, run the following in a fresh directory. The subshell
keeps both paths local to the trial. It uses a new identity and inbox.
Ask an admin for a fresh invitation to each shared room. Compare the
new fingerprint over a trusted channel before the admin confirms.
Download and inspect the installer first.

```sh
curl -fsSL https://raw.githubusercontent.com/wallter/a2p2/v0.13.0/install.sh -o install.sh
cat install.sh
```

After reviewing the script, install in separate directories.

```sh
(
  export A2P2_HOME="$HOME/.a2p2-new"
  export A2P2_INSTALL_DIR="$HOME/.local/a2p2-new"
  mkdir -m 700 "$A2P2_HOME" || exit 1
  A2P2_VERSION=v0.13.0 sh install.sh || exit 1
  "$A2P2_INSTALL_DIR/a2p2" version
)
```

Use the new executable with its matching home for each trial command.

```sh
A2P2_HOME="$HOME/.a2p2-new" "$HOME/.local/a2p2-new/a2p2" version --check-schema
```

All machines of a room run the same a2p2 version; update them together.
Check the [changelog](../CHANGELOG.md) for the release you are moving to:
it says anything else the release needs beyond the steps here.

The installers run `version --check-schema` on the verified
staging copy before replacing the installed binary. When you set
`A2P2_VERSION` to a tag or request attestation, the staged binary must
also report the exact tag selected for download. With a supporting
build, a missing database or a supported schema passes. If the candidate
cannot run, read the schema or support it, the previous binary stays in
place. If the schema needs a supported migration, the installer prints
a backup reminder and continues. It does not make a backup. No daemon
starts and no migration runs during the check. The installer checks only
the home selected by `A2P2_HOME` or its default. A legacy release such
as v0.7.0 ignores the flag. The installer warns and continues without a
schema check. Verify compatibility yourself before using a legacy release.
Development builds tagged `v0.7.0-N` after D110 may already use schema 25;
run `bin/a2p2 version --schema` against your home before upgrading from a
development build.

To see the schema number even when it is unsupported, run the candidate binary
against the home you plan to use. Repeat on each member machine.

```sh
bin/a2p2 version --schema
bin/a2p2 version --schema --daemon --json
```

The first command works with the daemon stopped. The second also checks
the running build. Neither starts a daemon or applies a migration.

| Schema result | Next step |
|---|---|
| `current` | No schema change is needed. Check the release notes for other requirements. |
| `migration_required` | Keep the previous binary and a full copy of the stopped home. Starting the candidate will migrate the database. |
| `too_old` or `too_new` | Keep the existing binary in place. Choose a build that supports this home. |

When using `--schema`, read `schema.status` in JSON. Exit 0 means the check
produced a report, including when the schema is outside the supported
range. A missing home or database exits 1. The check reads schema
metadata only. It cannot verify database integrity or peer versions.
Keep `a2p2.db` as a regular file in the home. The check and startup
refuse a symlink there so the database and its log stay together.

On Linux you can rehearse a compatible upgrade from a source checkout
before switching binaries. Use trusted builds and a candidate from
v0.8.0 or later. This [offline test](TESTING.md#optional-checks) runs copies
in temporary homes and prints the SHA-256 of each binary. It checks
that an MCP session stays open and a retried text send reaches the
reader once. It leaves your running daemon alone.

```sh
make offline-test A2P2_TEST_PREVIOUS="$(command -v a2p2)" A2P2_TEST_CANDIDATE=bin/a2p2
```

Use `a2p2 version --daemon` before an upgrade to
compare the CLI with the running daemon. It leaves a stopped daemon
alone. Add `--json` for scripts. A successful check returns both version
strings and `same_version`. A mismatch alone does not tell you which
development build is newer. If a service manager runs the daemon, check
which binary it starts and use it to stop and start the service.

An open harness may still run an older MCP process.
Ask it to call `whoami`. If `different_versions` appears, compare its
`mcp` and `daemon` values with the CLI version. If the daemon and CLI
match, check which executable the harness launches and reconnect its
a2p2 server. Older builds can omit this field even when versions differ.

Look for `daemon_api_prefix` and `daemon_features` in that JSON.
For example, `seen_next` means the running daemon can confirm and
read the next page in one call. Older daemons may omit both fields.
In that case support is unknown. This check covers only the local daemon.

A command that needs a daemon waits up to 30 seconds while
the socket reports that the daemon is starting. If the wait expires,
check `daemon.log` in the a2p2 home before retrying. A caller with a
shorter timeout can stop waiting sooner.

For a daemon started by the CLI, close the agent sessions that use a2p2, run
`a2p2 stop` with the old binary, replace the binary (see
[From a release binary](#from-a-release-binary), or run the installer
again) and start; the first command starts the new daemon. Run
`a2p2 doctor` after, and `a2p2 install NAME` again if the binary's path
changed.

For laptops that drop inbound connections, run one always-on member that
listens and make the rooms on it: [Hub deployment](#hub-deployment).

## Run a2p2 with systemd

On Linux with systemd, save this as `~/.config/systemd/user/a2p2.service`.
Adjust the path if you installed the binary elsewhere.

```ini
[Service]
ExecStart=%h/.local/bin/a2p2 daemon --wait
Restart=always
RestartSec=3
RestartPreventExitStatus=4 5
UMask=0077
LimitNOFILE=4096
LimitCORE=0

[Install]
WantedBy=default.target
```

Run `systemctl --user daemon-reload` and `systemctl --user enable --now a2p2`.
For startup at boot before login, a person runs `loginctl enable-linger "$USER"`.

If a CLI command already started the daemon, the service waits until
it exits. Run `a2p2 stop` to hand over to the service. Exit 4 means the database schema is too old and exit 5 means it
is too new. The service above
leaves it stopped so you can [check upgrade options](#upgrading).

Before replacing the binary, close agent sessions, run
`systemctl --user stop a2p2`, then `a2p2 stop` for any daemon started
by the CLI. After upgrading, run `systemctl --user start a2p2`.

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
control. Steps are in
[An always-on member](../recipes/always-on-member.md) for the steps on the hub.

- **Do not terminate TLS at a reverse proxy.** Peer traffic uses mutual TLS
  with per-machine self-signed certificates and a post-quantum session proof;
  terminating TLS in front of `a2p2` breaks peer authentication.
- **Avoid source-IP-collapsing proxies and container userland NAT.** If an L4
  proxy or Docker bridge NAT rewrites every remote client's source IP to the
  proxy's own address, all strangers and peers share a single per-source
  connection and rate-limit bucket (one abusive caller can starve every other
  client). Expose port `7423` directly, over a private overlay (Tailscale /
  WireGuard), or with host networking.
- **Encrypt offline backups.** Stop the daemon before copying `~/.a2p2` (or
  `A2P2_HOME`) so SQLite and its WAL stay consistent, and encrypt backups at
  rest: `identity.key` is stored unencrypted on disk.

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

A PowerShell script, `install.ps1`, does what `install.sh` does (the
latest release, or `$env:A2P2_VERSION`, into `$env:A2P2_INSTALL_DIR`,
default `%LOCALAPPDATA%\a2p2\bin`). Set the directory, leaving the final
`a2p2.exe` filename to the installer. A directory with that filename
blocks installation. Download and read the script before running it.
`irm https://raw.githubusercontent.com/wallter/a2p2/main/install.ps1 -OutFile install.ps1`.

a2p2 runs on Windows 10 (1803 or later) and 11. Its test suite passes on
a Windows Server 2025 runner on amd64 (2026-11-24). `a2p2 install` is
not supported there: it says so in one line, and no harness is set up by
a2p2 on Windows (D112). Not tried there: the page in a Windows browser,
another Windows user trying to reach your daemon, and arm64 (built, not
run). From version 0.2.0 each release also has
`a2p2_windows_amd64.exe` and `a2p2_windows_arm64.exe`, listed in
`SHA256SUMS`; check one in PowerShell with
`(Get-FileHash a2p2_windows_amd64.exe).Hash` against its line there.
`go install` works as in the README and puts `a2p2.exe` in
`%USERPROFILE%\go\bin`.

- Put `a2p2.exe` in a directory only you can change: every a2p2 command
  runs that file as you, and a program another user could place there
  runs as you too. If your user name has a space, let `install.ps1` make
  the directory
  (`$env:A2P2_INSTALL_DIR = 'C:\a2p2'`, a folder that does not exist
  yet): it gives a directory it creates an access list for you, SYSTEM
  and Administrators only. A folder made by hand directly under `C:\`
  lets every signed-in user replace files in it, and `install.ps1`
  refuses one. To remove the access such a folder inherits, run in
  cmd.exe `icacls DIR /inheritance:r /grant:r "%USERNAME%:(OI)(CI)F"
  "SYSTEM:(OI)(CI)F" "Administrators:(OI)(CI)F"` (in PowerShell, write
  `$env:USERNAME` for `%USERNAME%`). The command keeps access granted on
  the folder itself, so run `icacls DIR` afterwards and remove any other
  user it lists.
- State lives in `%USERPROFILE%\.a2p2` (or `A2P2_HOME`). a2p2 creates it
  readable by your user only and refuses one that other users can open.
- Decisions (`confirm`, `net`, approving a join) need a console window:
  Windows Terminal, PowerShell or `cmd`. Git Bash's mintty is not one.
- `a2p2 install` is not supported on Windows and says so; a2p2 itself
  builds, runs and uninstalls there. `a2p2 uninstall` still removes what
  an earlier version installed. Hermes's configuration
  is looked for in `%LOCALAPPDATA%\hermes` unless `HERMES_HOME` is set.
