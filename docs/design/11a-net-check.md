## 11. Reachability

**Can this machine talk to others, and why not (`a2p2 net check`).** A
person learning that a laptop drops every inbound connection should not
have to ask a colleague. `a2p2 net check` reports the networking state,
whether the listener is bound, the addresses advertised, and for every
other member of every room each known address tried now: a TCP connection,
then the pinned TLS handshake, closed without a request, with the outcome
(reached, refused, timed out, wrong key, legacy, intercepted, not an a2p2 machine,
unreachable) and the time taken. It ends with one sentence saying what to do. It
observes and decides nothing; with networking off it dials nothing.
`a2p2 net check HOST:PORT` and `--invite` test addresses before any room
exists, from the CLI process under a throwaway key (PROTOCOL 4.7).
`--invite` reads the invite from stdin; at a terminal it asks for it and takes one line.

**A computer that no longer answers.** A computer that connects out only is cut off
when the one it dials gets another address, since only it could tell the new one.
After two failed dials of each address (`addrbook.Book.Silent`), and if the computer
did not come in by itself since, `status` and `doctor` say who does not answer, where and
since when, a send says it to its sender, and `net check` says it after one try of its
own. Sleeping, switched off and moved look the same from here, so the text claims none
of them. It gives the two commands that repair a new address: `a2p2 invite ROOM` there
and `a2p2 join` here ([07](07-trust-changes.md)), or, for a computer that is no admin of a
shared room, that it tells its new address itself when it next reaches a member. No
alert is raised for the page: a computer that sleeps every night is no event.

**A room nobody takes from.** When no other computer was in contact about a room for
10 minutes, status and a send say "No other computer has taken messages of this room
since TIME" and give no reason, because this computer cannot know it. A computer that was
removed sees this line too.

**Everything a2p2 contacts.** Members' addresses (pulls, files, dial-back,
and an invite's addresses at a join), only while networking is on or
outbound only; the address a
person names to `net check HOST:PORT` or `--invite`, from the CLI and
whatever the networking state; and, for `install.sh` and `install.ps1`,
GitHub's release page (and GitHub's API through `gh` when
`A2P2_VERIFY_ATTESTATION=1` asks for the attestation check), run by a
person and not the daemon. No other code opens a
connection: no update check, no telemetry, no lookup of its own (D11, with
its 2026-11-25 note; [SECURITY](../../SECURITY.md#what-a2p2-connects-to)).

**Connection diagnoses.** When the far end presents more than one certificate,
or a leaf that holds another kind of key or is not signed by its own key,
and the leaf's subject is a machine's key, the certificate is not the
other machine's own: the result is `intercepted`. The line shows the
issuer the certificate claims. That name is whatever the other end wrote,
so it is cut to 64 characters, every character other than a letter, a
digit, a space and `.-_,()&'/@:+` is shown as `?`, and the text is shown
as claimed, never as verified. The advice says the address presented a
certificate that does not match the pinned identity of the machine it was
meant to reach, names the claimed issuer, says a2p2 refused the connection
and that a TLS-inspecting proxy is one possible cause, and offers: use a2p2
between machines inside the network, ask whether the destination can be
exempt from inspection, or connect from another network. It does not say
that direct use is impossible. Bare `a2p2 net check` ends with the same sentences, in
a short form without the options, when no member could be reached and a
member's address was intercepted. A join or a pull that meets the same
condition fails with the same substance. A pull also remembers it at once,
in memory only, on the peer's existing bounded address entry in the address
book (`addrbook.Book.Mismatch`; nothing is kept for an address or peer no longer
in the book, and a replaced or evicted address takes its record with it): the
time and the claimed issuer. `a2p2 status` shows it (text and `--json`,
`mismatches` of each peer, from `PeerView.Mismatches`) as "The address A
presented a certificate that does not match the pinned identity of PEER. Its
certificate claims the issuer "I" (a name anyone can write). a2p2 refused the
connection. A TLS-inspecting proxy is one possible cause. Other addresses of
this peer may still work: a2p2 net check tries each." An address that
presents a valid certificate of another a2p2 machine is recorded too, with
other words and no mention of inspection: "The address A answered as a
different a2p2 machine than PEER. It may now belong to someone else, and
a2p2 refused it." The record is forgotten when that address next works
(`addrbook.Book.Worked`: a pull that answers, or a `net check` that completes a
verified handshake and session proof, which is enough) and ignored after
`node.QuietAfter`; other addresses of the peer are not marked. The unpinned
`a2p2 net check HOST:PORT` has no expected key, so its advice says the
certificate "is not an a2p2 machine's own" and does not speak of a pinned
identity; only the member check and `--invite` do. A server whose certificate does
not name a machine's key (a web server on the wrong port) and a plain TCP
answer stay "not an a2p2 machine". When the dial fails with "no route to
host" (`EHOSTUNREACH`; `WSAEHOSTUNREACH` on Windows) within 250 ms, at an
address inside a subnet attached to one of this machine's interfaces (up,
not loopback, not point-to-point, with a plain mask longer than 0 and not
link-local), the system has the route and refuses it at once, so the
advice says a VPN or firewall on this machine is probably blocking
local-network access. On macOS the advice begins with the likelier cause: the
Local Network permission goes with the app that started the daemon, and on
macOS 27.0.1 every dial on the LAN failed this way from the moment that app quit
until the daemon was started from a running one (seen once, 2026-12-23, with VS
Code, where an agent's command had started the daemon; the link
is likely, not proven). So it says to restart a2p2 from a terminal that stays
open, then names the setting, then a VPN or firewall. A neighbour that does not answer fails after
seconds and keeps the ordinary advice; so does a link-local destination,
whose zone is unknown. The same sentence ends the daemon's check when no
member could be reached and a member's address failed that way. Which
interface holds the default route is not read: it is not available
cheaply on every platform, and a tunnel interface name proves nothing.

**The dial-back.** Only another machine can say whether this one is
reachable. A member asks a member to connect back to the addresses it
advertises and hears which of them completed a handshake with its own key
(PROTOCOL 4.7). The responder dials only for a current member of a shared
room, only expecting that member's key, and only the IP address the
request came from, on at most two ports (a port forwarded by hand may
differ from the listening one); any other address it answers as not
tried. So an IPv6
address is checked by asking over IPv6, and the daemon asks about each
address family it advertises only members it reaches over that family;
`net check` says "not checked: no member reachable over IPv6" when there
is none. It sends no request after the handshake, answers no sooner than
its deadline unless every address dialled was reached, and limits
requests per key and for the whole machine, so it adds no way to aim
traffic at a third party; the one limit left is that a member behind a
shared address can cause two connection attempts to that address per
request. The daemon checks 20 seconds after each networking run starts.
It checks again after an hour, or after 10 minutes if the result is
unknown. Within a run, automatic checks ask a member that answered
about the same address family at most once per hour, and one that did not
at most every 10 minutes. A person can run
`a2p2 net check` sooner. Both `status` and the page show the result
and when it was checked. The rules are in `node.DialBackServer`
and `node.Reacher`; the dialling is `peer.Prober`.

**Sharing automatic checks.** For each address family, the daemon
prefers members whose first address for that family has completed a
pinned handshake. Within each group it starts after its own machine ID
in sorted order and wraps around. When 30 machines can all reach each
other with equally ranked addresses, each answers three checks per
family in a round. A machine with fewer reachable peers may still
depend on one hub. Manual `net check` uses the members it reached.

**The address others see is shown, never advertised.** The dial-back
answer carries the IP address the responder saw the request come from
(`saw`). `net check` shows it ("members see this machine as"). It never becomes an address to advertise, even after a
dial-back to it succeeds: the member that reports it is the one that
would test it, so one lying member could make this machine publish
someone else's address to every other member. A person who forwarded a
port by hand says so with the existing `advertise` key, and `net check`
prints the exact line when members see a public address this machine
does not advertise.

**Members that connect in.** In the common setup (one machine listens,
laptops connect out only) no member can be dialled, so no dial-back can
run, yet the listener has direct evidence: a member completed a pinned
connection to it. The daemon keeps in memory, per key TLS proved, the
last such connection and the local address it arrived on (nothing on
disk, no new message). At 1,024 keys, a new key replaces one of the
oldest entries, including when timestamps tie or the clock moves back.
Status looks up each current member once across all rooms and breaks
ties in the displayed connection age by machine ID. While a current member of a shared room connected
in within the last 10 minutes, "reachable by peers" is `yes`, saying so
("bfb81469 connected in 5 s ago"), unlike a dial-back's "reached
ADDRESS". That proves the member reaches the local address it used and
says nothing about the other addresses advertised; a dial-back result,
where one exists, is still shown. A key in no shared room, or one
removed since, counts for nothing. `net check` shows such a member as
"connects in (last 5 s ago)" rather than as a problem, counts it in its
advice ("1 of 1 members connects in to this machine; nothing to do"),
and tells a person to check outgoing connections only when a member has
a known address and none could be reached.

**Listener recovery.** While networking is `on` and the peer listener could
not bind or stopped with an error, the daemon keeps running (serving local
clients and connecting out) and tries to bind again after 5 s, doubling the
wait up to 60 s, and at once on a network change. Once a trial bind works,
the daemon closes the trial socket and restarts its networking run (leaving
at least 5 s between restarts) so the listener comes up without a person
restarting the daemon by hand. Such a restart rebuilds the in-memory
subsystems once, so it drops wait marks once.

**Another version.** Machines of different wire versions use different
paths, and each answers the other's pull with 404. The one that dialled and,
for a member's request, the one that listens note it in memory
(`addrbook.Book.OtherVersion`), and `status`, `doctor` and the tool `peers` say in
plain words that messages wait until the older a2p2 is updated, and that a
text is still deleted 30 days after it was sent. The next pull that is
answered, in either direction, or the end of the membership removes the note;
a refusal, for example by the rate limit, does not
(`TestAPullOfAnotherWireVersionIsNotedOnBothSidesUntilOneWorks`).
