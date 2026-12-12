# Installing a2p2

The [README](../README.md#install) has the one-line installer, the
cautious form (download, read, run), `go install` and building from
source. To have an AI agent install it, see
[If you are an AI agent asked to install a2p2](../README.md#if-you-are-an-ai-agent-asked-to-install-a2p2)
and [llms.txt](../llms.txt). This page holds the other routes: upgrading,
the hub, a release binary checked by hand, and Windows.

## The installer at a fixed version

The one-line form in the README fetches `install.sh` from the `main`
branch, which changes over time, and installs the latest release. To fix
both the script and the binary to one release, take the script from that
release's tag and name the version. Release tags cannot be moved or
deleted (a rule of the repository):

```sh
curl -fsSL https://raw.githubusercontent.com/wallter/a2p2/v0.7.0/install.sh -o install.sh
cat install.sh
A2P2_VERSION=v0.7.0 sh install.sh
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

Releases start at v0.1.0. Each
[release](https://github.com/wallter/a2p2/releases) has static binaries
named `a2p2_<os>_<arch>` for `darwin_arm64`, `darwin_amd64`, `linux_arm64`
and `linux_amd64`, and a `SHA256SUMS` file. Download your binary and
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
137). The installer avoids this by staging a copy and renaming it. After
installing, run `a2p2 stop` so the daemon that is still running is
replaced by this version; `a2p2 status` and `a2p2 doctor` say when it is
not.

## Upgrading to 0.7.0

0.7.0 changes the local API and the CLI, not the wire, so it shares rooms
with 0.6.0 and 0.5.0 and you can update machines one at a time.

- Run `a2p2 stop`, then restart every agent session. The MCP server and the
  CLI refuse a daemon of another local API version, and say so; any a2p2
  command or a new session starts the new daemon.
- Your home opens as it is (0.5.0 and 0.6.0 homes are accepted). 0.7.0 adds
  two database steps, so do not go back to 0.6.0 on a home that 0.7.0 has
  opened. Keep a copy of the home first if you may want to.
- Check the [changelog](../CHANGELOG.md) for the breaking changes: `a2p2 room
  invite` is now `a2p2 invite`, port mapping and `install codex
  --approve-tools` are gone, and the `listen` config key is not read.

## Upgrading to 0.5.0

Check the [changelog](../CHANGELOG.md) for the release you are moving to:
it says whether that release needs a fresh home or anything else beyond
the steps here.

A home made before 0.5.0 (schema below 18) is refused and nothing in it is
changed ([D89](DECISIONS.md#d89)). The wire version moved to 3 in 0.5.0
(post-quantum identity, signatures and connections), so a 0.5.0 or later
machine cannot share a room with 0.4.0 or earlier. If you are coming from
0.4.0 or earlier:

- Every machine of a room must move together; a room is split while some
  machines are on the old version.
- Move the old home aside (`mv ~/.a2p2 ~/.a2p2-v2`, or the directory in
  `A2P2_HOME`; the new name must not exist yet, or `mv` puts the home
  inside it) or point `A2P2_HOME` at a new directory. The old home is never
  deleted or converted, so going back is moving it back with the old binary.
- The new home has a new machine identity. Create the rooms again and issue
  invites again; old invites do not work. The old messages stay in the old
  home. Each agent's label registers again the first time it uses a2p2.

The steps for any upgrade: close the agent sessions that use a2p2, run
`a2p2 stop` with the old binary, replace the binary (see
[From a release binary](#from-a-release-binary), or run the installer
again) and start; the first command starts the new daemon. Run
`a2p2 doctor` after, and `a2p2 install NAME` again if the binary's path
changed.

For laptops that drop inbound connections, run one always-on member that
listens and make the rooms on it: [Hub deployment](#hub-deployment).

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

A laptop behind an HTTP proxy or a network that inspects TLS can add
`--proxy http://host:port|env|none`, `--link` or `--link-only` to
`a2p2 net on --outbound-only`; a person decides this at a terminal (README,
[Networks that inspect TLS or need a proxy](../README.md#networks-that-inspect-tls-or-need-a-proxy)).
For people joining a hub's room, `a2p2 invite ROOM --short` on the hub and
`a2p2 join CODE` on the laptop (with `introducer` in `config.json`) replace
the long invite (README, step 2 of the two-machine steps). A short code
needs a pinned connection, so with `--link-only` use a long invite that
carries the hub's HTTPS address.

## Going back to an older version

A release that changes the database schema says so in the
[changelog](../CHANGELOG.md). After a new version has opened your home
once, an older a2p2 refuses it: `database is version N, this binary
understands M: upgrade a2p2`. There is no downgrade. If you may need to go
back, keep a copy of the home made before upgrading: close the agent
sessions that use a2p2 (they start the daemon), run `a2p2 stop` (if a service
runs the daemon, stop the service first: it would start again), and copy the
whole directory (`~/.a2p2`, or `A2P2_HOME`). To go back, stop a2p2
again, put the copy in place of the home and install the older binary.
What this machine wrote or read since the copy is gone from it; messages
other members still hold come back when it pulls from them, if they run a
version that can share the room. A room made on wire version 3 (0.5.0 and
later) never comes back to 0.4.0.

## On Windows

A PowerShell script, `install.ps1`, does what `install.sh` does (the
latest release, or `$env:A2P2_VERSION`, into `$env:A2P2_INSTALL_DIR`,
default `%LOCALAPPDATA%\a2p2\bin`). It is untried: it was written without
a Windows machine to run it on. Download it and read it before running it:
`irm https://raw.githubusercontent.com/wallter/a2p2/main/install.ps1 -OutFile install.ps1`.

a2p2 runs on Windows 10 (1803 or later) and 11. Its test suite passes on
a Windows Server 2025 runner on amd64 (2026-11-24). Not tried there:
`a2p2 install` with a real harness, the page in a Windows browser,
another Windows user trying to reach your daemon, and arm64 (built, not
run). From version 0.2.0 each release also has
`a2p2_windows_amd64.exe` and `a2p2_windows_arm64.exe`, listed in
`SHA256SUMS`; check one in PowerShell with
`(Get-FileHash a2p2_windows_amd64.exe).Hash` against its line there.
`go install` works as in the README and puts `a2p2.exe` in
`%USERPROFILE%\go\bin`.

- Put `a2p2.exe` in a directory whose path has no spaces and that only
  you can change: the hooks name it in a command a shell runs, and
  `a2p2 install` refuses a path that each shell would need quoted
  differently. Every hook and MCP server then runs that file as you. If
  your user name has a space, let `install.ps1` make the directory
  (`$env:A2P2_INSTALL_DIR = 'C:\a2p2'`, a folder that does not exist
  yet): it gives a directory it creates an access list for you, SYSTEM
  and Administrators only. A folder made by hand directly under `C:\`
  lets every signed-in user replace files in it, and `install.ps1`
  refuses one. To remove the access such a folder inherits, run in
  cmd.exe `icacls DIR /inheritance:r /grant:r "%USERNAME%:(OI)(CI)F"
  "SYSTEM:(OI)(CI)F" "Administrators:(OI)(CI)F"` (in PowerShell, write
  `$env:USERNAME` for `%USERNAME%`). The command keeps access granted on
  the folder itself, so run `icacls DIR` afterwards and remove any other
  user it lists. `a2p2 install` does not check this on Windows yet.
- State lives in `%USERPROFILE%\.a2p2` (or `A2P2_HOME`). a2p2 creates it
  readable by your user only and refuses one that other users can open.
- Decisions (`confirm`, `net`, approving a join) need a console window:
  Windows Terminal, PowerShell or `cmd`. Git Bash's mintty is not one.
- `a2p2 install agy` is not supported on Windows. Hermes's configuration
  is looked for in `%LOCALAPPDATA%\hermes` unless `HERMES_HOME` is set.
