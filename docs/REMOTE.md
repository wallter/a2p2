# Remote Control

Remote Control lets you see your agents and write to them from another computer of yours, or
from a phone. You can also answer the permission prompts of your agents from another computer.
It is **off until you allow it**, on each computer, in your own terminal. Read
[what it can do to your computer](../SECURITY.md#another-computer-that-may-see-and-write)
before you allow it.

[What you need](#what-you-need) · [Turn it on](#turn-it-on) · [Use it](#use-it) ·
[Permission prompts](#permission-prompts) · [A server without a screen](#a-server-without-a-screen) ·
[Phone](#phone) · [Turn it off](#turn-it-off) · [When it does not work](#when-it-does-not-work)

## What you need

- Both computers run a2p2 and share a room
  ([connect them](../README.md#two-computers-rooms-and-invites)). One of them accepts
  connections; the other may only connect out.
- To see agent sessions, those of Claude Code, Codex and OpenCode. Other harnesses are
  not listed, but their messages are.

Sharing a room gives no right: the two computers only exchange that room's messages.

## Turn it on

On the computer that you want to **see and write to**, in your own terminal (over SSH is fine):

```sh
a2p2 allow remote
```

It lists the computers that share a room with this one, each with its full id, and asks for the
number of one. A computer picks its own name, so compare the id with what
`a2p2 status --fingerprint` shows there. A script or a note that has the id can give it:
`--machine "FULL ID"`. Then it shows what the other computer can do and until when, and asks
you to type `yes`.

| Flag | Meaning |
|---|---|
| (none) | read all sessions and messages here and write as you, for 90 days |
| `--may see` | only read |
| `--may see,write,approve` | also answer the permission prompts of your agents here |
| `--for 30d` | another time, at most 365 days |

## Use it

On the other computer, open the page (`a2p2 ui`) and then **Sessions**: it shows what your agents
do on all computers that allow you, and those that wait for you come first. "Write" and "Answer"
open the right computer with the box ready. Or use the terminal:

```sh
a2p2 remote                                        # what waits for you at each, and how to answer it
a2p2 remote sessions COMPUTER
a2p2 remote history COMPUTER [TEXT]
a2p2 remote send COMPUTER --to AGENT "go on"
```

COMPUTER is its name, or the first 8 or more characters of its id. These commands act as you, so
they need your own terminal, or `--person` for a script (`a2p2 status` counts each use). What you
send from there is a normal message of yours at the other computer. Reading marks nothing there.

## Permission prompts

When Claude Code, Codex or OpenCode asks whether it may run a command, you can answer from the
page of that computer, or from a computer that you gave the right `approve` by name:

```sh
a2p2 allow remote --may see,write,approve
```

On the other computer, open **Sessions** and then "Look and answer", or run `a2p2 remote` and then
`a2p2 remote answer COMPUTER ID`. You can allow once or deny. The question also stays in the
session, and the first answer counts. No answer decides nothing. A prompt that a2p2 cannot show
whole can only be denied.

Claude Code needs a hook for this: after an update from v0.23 or older, run `a2p2 install claude`
again and open a new session. Answered in the session only: prompts of sub-agents of Claude Code,
and prompts that were asked while nobody could answer from the page or another computer. A phone
cannot answer prompts yet.

## A server without a screen

A server joins a room by a script ([join a server or bot](INSTALL.md#join-a-server-or-a-bot)).
Then you control it like any computer.

- **Keep it running.** No command runs there after a restart, so nothing starts the daemon. Run it
  [as a service](INSTALL.md#run-a2p2-with-systemd) (with `loginctl enable-linger` if nobody is
  logged in).
- **Allow your computer**, over SSH: `a2p2 allow remote`. If a script must set it up and nobody
  types `yes`, write this into `config.json` in the a2p2 home instead:

  ```json
  {"remote": [{"computer": "FULL ID", "may": ["see", "write"], "until": "2027-03-31"}]}
  ```

  The daemon reads the file when it starts, so run `a2p2 stop` and then any command. An entry
  that `a2p2 allow stop` ended stays ended.

## Phone

A phone or tablet can use the page of one of your computers. It needs Tailscale on both, signed
in to the same account. Choose a computer that is always on and that you trust most.

On the computer, in your own terminal, also over SSH:

```sh
tailscale whois $(tailscale ip -4)    # your login, and the computer's full name
a2p2 remote door on --origin "https://FULL-NAME.ts.net" --owner "LOGIN"
```

It says what opens and asks you to type `yes`. Then it prints one `tailscale serve` command: run
that yourself. The first time, Tailscale may print a link at which you switch HTTPS on. The full
name of the computer then stands in a public list of certificates.

On the phone:

1. Switch Tailscale on, and open the address in Safari (iPhone, iPad) or Chrome (Android). Do not
   use a private tab: it forgets the sign-in.
2. For an icon, add the page to the Home Screen now: on an iPhone Share, then Add to Home Screen;
   on Android the menu, then Add to Home screen. On an iPhone open it from the icon before you go
   on, because the icon and Safari sign in separately.
3. The page shows a code. At the computer run `a2p2 allow device`, type the code, check that it
   names your phone, and type `yes`. `--may see` allows only reading, `--for 30d` a shorter time
   than 90 days.

The page opens by itself and shows what is new while it is open. It does not wake the phone. It
shows this computer and every computer that allows this one. `a2p2 net off` does not close the
door: the phone can then use this computer, but not the others behind it.

A phone that is not used for 30 days is out. **If you lose it**, see
[SECURITY](../SECURITY.md#a-phone-that-may-see-and-write).

## Turn it off

| To end | Run on the computer where you turned it on |
|---|---|
| one computer or phone | `a2p2 allow list`, then `a2p2 allow stop ID` |
| **everything**: every computer, phone and setup permission | `a2p2 allow stop` |
| the door for phones | `a2p2 remote door off`, then `tailscale serve --https=443 off` |

A permission also ends by its date, and when the two computers share no room any more. Signing
out on the phone ends that phone. `a2p2 remote log` shows what other computers and phones did
here: when, which, what and the result, never a text.

## When it does not work

| What you see | What to check |
|---|---|
| "does not allow this computer", or "does not let this computer write" | Allow it there, at a terminal: `a2p2 allow remote`. |
| "has not let this computer in. Messages pass" | It is on. Allow this computer there, or update a2p2 there. |
| "cannot be reached" or "does not answer" | Is it on and online? Is its daemon running? Did its address change? `a2p2 doctor` here says more. |
| "needs a2p2 v0.23.0 or newer" | Update a2p2 there. |
| "answers too slowly" | Look before you write again: it may have done what you asked. |
| The phone shows "refused" | Run `a2p2 remote door` at the computer: it says why. |

How it works inside is in the design: [rights](design/13a-remote-rights.md),
[use](design/13b-remote-use.md), [the door](design/13c-remote-door.md) and
[prompts](design/13d-permission-prompts.md).
