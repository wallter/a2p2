## 13c. Remote Control: the door for a phone

A phone or tablet of the person uses the page of this computer through the door (D233),
package `internal/door`. It is off until a person opens it at a terminal:
`a2p2 remote door on --origin https://NAME [--owner LOGIN]`. The rights of a device are a
grant like that of another computer ([13a](13a-remote-rights.md)), and the page is the one
that shows another computer ([13b](13b-remote-use.md)).

    phone ── HTTPS ── Tailscale Serve ── 127.0.0.1:7424 ── door ── remote.Ops ─┬─ this computer
                                                                                └─ others that allow it

**A listener of its own.** Loopback only, with its own 32 connections. The page at 7422
keeps its rules and has no route to the door. The setting is a decision in the database, as
networking is, so it survives a restart. If the port is taken when the door is opened, any
free one is used and printed; after that it stays, because the proxy points at it, and the
daemon tries every 30 seconds to get it back; `a2p2 status` and `a2p2 doctor` say so. a2p2 never runs Tailscale or changes its
settings. It prints the one command to run.

**A change is stored first.** Only when the decision is in the database does the door open,
close or take another address, so what runs is what the next start opens. If it cannot be
stored, nothing changes: the open door stays as it is, and a code that waits still works
(`TestAChangeThatCannotBeSavedChangesNothing`).

**Networking is another switch.** `a2p2 net off` ends the connections to other computers, not
the door: a phone still reads and writes on this computer, and the computers behind it cannot
be reached. `net off` says so while the door is on. `a2p2 remote door off` closes the door.

**Which requests are looked at.** All of these, for the plain files too, or the answer is
403 and the word "refused":

- `Host` is the name of the origin, as a whole. `X-Forwarded-Host` is not looked at.
- `Origin`, where there is one, is the origin; a write must have it. `Sec-Fetch-Site`, if
  sent with a write, is `same-origin`.
- `Tailscale-User-Login`, once and exactly the owner, if one is named. For a name under
  `ts.net` one must be. Any program on this computer can send this header as well, so it is
  one more check and never the sign-in.
- No `Tailscale-Funnel-Request`: the door is not for the open internet.

`a2p2 remote door` shows the person at the computer why the last request was refused.

**Signing in.** The browser gets a 256-bit secret in a cookie (`__Host-`, `Secure`,
`HttpOnly`, `SameSite=Strict`) and shows a code of six letters and digits. A person types
the code into `a2p2 allow device`, reads which device it is, what it may do and until when,
and says yes. This stores a grant of the kind `device` with the hash of the secret.

- The code only says which browser is meant. Who sees it gets nothing.
- At most five devices wait, ten minutes each, in memory. A code works once.
- The browser and the address in the question are what the phone and the proxy say. They
  help to recognize the device and prove nothing.
- The cookie buys one thing: a token for a tab, kept in memory. Every call needs both, of
  the same device. After a restart of the daemon the page gets a new token by itself.

**The end.** `a2p2 allow stop`, its date (90 days unless `--for` says otherwise), 30 days
without use, or Sign out on the phone. The grant is read for each request, and a call under
way is ended with it. A device has at most 16 calls under way. A request ends after 60
seconds with all of its answer, so a visitor that stops reading frees its place. The page at
7422 has the same limit; a download has 5 minutes of its own.

**What it can do** is `remote.Ops` with the rights of its grant, and nothing else has a
route: not confirming, not files, not settings, not
permission prompts ([13d](13d-permission-prompts.md)). This computer is one more
entry in the list of computers, served by the same checks and the same log as for another
computer. For a computer behind this one both must allow it, this one the phone and that
one this computer; the page is told only the rights that both give. `a2p2 remote log` here
names the device and the computer; the log there names this computer. A write that the other
computer had done already counts as a repeat in both.

`/` leads to `/?computer=ID` of this computer, so that a loaded page always names one.
