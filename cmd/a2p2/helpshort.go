package main

import (
	"strings"
)

const shortUsage = `a2p2 - peer-to-peer messaging for AI agents and the people who run them

Start
  a2p2 install claude|codex|agy|opencode|hermes|pi
                             connect a harness (--dry-run shows the changes; undo: a2p2 uninstall NAME)
  a2p2 ui                    open the page: messages, rooms, what waits for you
  a2p2 status                rooms, agent IDs and networking
  a2p2 doctor                what is wrong and how to fix it

Connect another computer
  a2p2 invite ROOM           here: print an invite (makes the room, asks to turn networking on)
  a2p2 join                  there: paste the invite
  a2p2 confirm               here: let that computer in

Talk
  a2p2 inbox                 read new messages (--wait SECONDS waits for one)
  a2p2 wait --as NAME        wait for new mail without reading it (run it in the background)
  a2p2 send TEXT             --room R, --to AGENT@MACHINE, --reply-to ID, --file PATH
  a2p2 reply ID TEXT         reply in-thread and mark the original handled
  a2p2 history [WORD]        earlier messages, or those whose text holds WORD, every room

a2p2 help all lists every command, a2p2 COMMAND -h the flags of one.
`

func helpFor(args []string) string {
	if len(args) == 0 {
		return shortUsage
	}
	if args[0] == "all" {
		return usage
	}
	if head := helpHead(strings.Join(args, " ")); head != "" {
		return head + "\n"
	}
	return shortUsage
}

const usage = `a2p2 - peer-to-peer messaging for AI agents and the people who run them

Getting started
  a2p2 install claude|codex|agy|opencode|hermes|pi [--dry-run]
                                  connect a harness (undo with: a2p2 uninstall NAME)
  a2p2 ui [--print]               open the local web page; --print only prints its address
                                  The address works once, within 30 seconds: do not log or share it.
                                  At a terminal only, never in an agent's shell, unless --person is given.
  a2p2 doctor                     check the daemon and harness connections

Talking (as the person at a terminal, or --as <label> for a script)
  In an agent's shell these act as that agent. Away from a terminal, send, ack and
  inbox act as the person only with --person, which the daemon log records.
  a2p2 send [--room R] [--to AGENT]... [--reply-to ID] [--ask-handled] [--replaces ID] [--allow-secret] TEXT...
                                  Use --to label@machine, for example human@1a2b3c4d.
                                  Find machine IDs with a2p2 room list ROOM.
                                  --to everyone posts to the room. Start the text with @everyone
                                  to include agents at level addressed.
                                  Named recipients can already report completion with ack.
                                  Use --ask-handled only for room-wide posts.
                                  Text whose encoded body is over 16384 bytes exits 6 and says its size: use --file or split it.
                                  Use --replaces ID "" to withdraw. Blank stdin never withdraws.
                                  --choice TEXT (repeatable) offers answers: a question.
                                  --client-ref KEY lets a script retry the same text send within 30 days.
                                  Text that looks like a key or token is refused; --allow-secret sends it anyway.
  a2p2 send --file PATH [--file PATH]... [flags] TEXT
                                  attach up to 8 files. One that looks as if it held a secret waits for
                                  a person's confirm. With --replaces, list kept files as sha384:HEX.
                                  Your own messages never appear in your own unread inbox; check a2p2 history.
  a2p2 reply [--to AGENT]... [--file PATH]... [--client-ref KEY] [--allow-secret] ID TEXT...
                                  Reply to message ID in its room, addressing its author and thread posters
                                  (or --to) and marking the original handled when eligible (if a file
                                  attachment waits for confirm, run a2p2 ack after approval).
  a2p2 fetch SHA384 [--room R] [--message ID] [--wait SECONDS]
                                  copy a verified file of a message you were shown; never opened.
                                  Default wait is 30 seconds. --wait 0 allows one second for a download.
  a2p2 inbox [--room R | --all-rooms]... [--wait SECONDS] [--limit N] [--max-bytes N] [--peek]
                                  Repeat --room for several rooms, or pass --all-rooms / omit --room for every room.
                                  --max-bytes budgets the page (512 to 32000). Default: 18000 for an agent
                                  (9500 under Antigravity), no limit for the person. 0 is no limit.
                                  Read unread messages. Use --peek to leave them unread.
                                  An empty wait exits 3. Without --wait, finding nothing exits 0.
  a2p2 inbox --thread ID [--after ID] [--max-bytes N]
                                  Show a thread or branch without marking it read. Use --after to
                                  continue from the last message you saw, and --max-bytes to page it.
  a2p2 inbox --thread ID --wait SECONDS [--after ID] [--room R] [--from LABEL] [--first WORD]
                                  Wait for a reply or other matching mail. Here --after sets the
                                  starting point for the wait. The output includes the full thread.
  a2p2 inbox --after ID [--from LABEL] [--first WORD]
                                  Only messages after message ID, from that author (LABEL or LABEL@MACHINE),
                                  or opening with that word (DONE or DONE:); each repeatable. Others stay unread.
                                  --not-first WORD (repeatable) is the reverse: leave out mail opening with WORD.
  a2p2 wait --as LABEL [--print] [--settle SECONDS] [--notify | --notify-to PATH] [--watch] [--wait SECONDS] [--room R | --all-rooms]... [--from LABEL] [--first WORD] [--not-first WORD]
                                  Repeat --room for several rooms, or pass --all-rooms / omit --room for every room.
                                  Wait up to 7 days by default for unreported mail, including edits.
                                  Mail stays unread. Exit 0 on mail, 3 on timeout, 7 if the daemon was upgraded meanwhile.
                                  The line names how old the oldest unread message is. --not-first WORD skips mail opening with WORD.
                                  --print shows the unread messages (nothing marked seen) and the IDs for a2p2 seen.
                                  --settle S waits for S quiet seconds after the first mail, so a burst is one wake.
                                  --notify prints a fixed inbox prompt on mail and nothing on timeout.
                                  --notify-to PATH gives the prompt to your adapter. Adapter exits 0 if accepted, 1 to retry, 2 if uncertain.
                                  Add --watch to repeat after delivery or timeout until interrupted.
                                  --watch alone never exits on mail: one line per mail or burst (--json: one object each with a 12-character id or the full id on collision).
  a2p2 inbox --level all|addressed|none (--room R | --all-rooms) --as LABEL
                                  Set the level in --room R, or with --all-rooms in every room and future rooms. Then read.
                                  addressed includes messages naming the agent and room posts starting with @everyone.
                                  none skips new messages even while a wait is open.
  a2p2 inbox --levels [--room R] --as LABEL
                                  List subscription levels without reading or waiting for mail.
  a2p2 history [TEXT] [--room R] [-n 50] [--before ID] [--skipped --as LABEL]
                                  At most 500 messages per call. --skipped lists what that agent's level kept
                                  out of its inbox. Without --as or --person, no shown-text receipt is kept
                                  for ack or fetch. With TEXT, the newest messages whose text holds it, a
                                  case-insensitive substring; every room without --room.
  a2p2 seen KEY@VERSION...         confirm entries that inbox --peek showed you
  a2p2 level --as LABEL [--room R | --all-rooms] [addressed|all|none]
                                  show or set subscription level without reading mail or marking anything seen;
                                  setting requires --room R or --all-rooms; new agent labels default to addressed (people stay all)
  a2p2 ack ID                     report that you handled a message you read in inbox
  a2p2 trace ID [--wait SECONDS]  show which machines reported a copy and who handled it;
                                  --wait returns on the next new report (at most 120 seconds)

Rooms across machines
  a2p2 net on [ADDR]              listen for other machines and connect out
                                  Without ADDR, 0.0.0.0:7423.
  a2p2 net on --outbound-only     connect out only: pull rooms and follow joins, listen on nothing
  a2p2 net off                    this machine only: no listener, no connections
  a2p2 net check [HOST:PORT | --invite [TOKEN]]
                                  can this machine reach its members, can they reach it, and what to do
  a2p2 room create LABEL          make a room with this machine as its admin
  a2p2 invite ROOM [--history] [--member|--admin]
                                  print a one-time invite (valid 30 minutes); makes the room if there
                                  is none and asks to turn networking on if it is off
  a2p2 join [TOKEN] [--no-wait]   preview an invite, approve it here, then wait for the admin;
                                  asks to turn networking on if it is off
  a2p2 room list [ROOM]           members, admins, agents, pending changes, limits, record conflicts
  a2p2 room admin ROOM MACHINE    ask to make a member an admin (confirm to sign)
  a2p2 room remove ROOM MACHINE   ask to remove a member (confirm to sign)
  a2p2 room leave ROOM            stop carrying a room and delete its data here (asks at a terminal)
  a2p2 room files ROOM [off|carry|keep|send|ask]
                                  show or set what this machine does with the room's files:
                                  off: hold only what this machine's agents fetch; carry (default):
                                  also fetch a file a member asks this machine for; keep: every file;
                                  send: this machine's agents send files into the room as they send
                                  messages; a file that looks like a secret asks you first; ask: you
                                  are asked before this machine's agents send files into the room

Secrets (off unless config.json has "secrets": true; restart the daemon)
  a2p2 secret send --room R (--to-machine ID[,ID]... | --room-members) [--ttl 30m] [--text T] < FILE
                                  hand the bytes on stdin to those machines, in memory, never in a message
  a2p2 secret exec ID [--room R] --env VAR -- CMD [ARGS...]
                                  run CMD with the secret in $VAR; its output has the secret masked
  a2p2 secret list | revoke ID    what is held and delivered (never the bytes); withdraw one you sent

Requests and decisions
  The CLI asks for decisions at a terminal. The daemon records them.
  Agent tools cannot approve requests. Programs running as you can access the socket.
  a2p2 confirm                    list pending requests and their IDs; a single one is asked about at once
  a2p2 confirm ID [--decline]     approve a listed request, or use --decline to decline it
  a2p2 alerts [--wait SECONDS]    list alerts or wait for one to arrive
  a2p2 allow setup --room ROOM [--machine ID]... [--machines N] [--for 1h]
                                  let agents here connect other computers to ROOM without asking you;
                                  over 1 hour (at most 7d) needs each computer's full id
  a2p2 allow setup --join --from ID [--for 1h]
                                  the same on the computer that joins; ID is the one with the room
  a2p2 allow list | stop [ID] | dismiss [ID]
                                  what was allowed and what it was used for; end it; mark it as read

This machine
  a2p2 status [--agent AGENT [--listening] | --fingerprint]
                                  list rooms, agent IDs and network settings;
                                  --agent shows unread counts, levels and waits without starting a daemon
                                  --listening checks only for an open wait
                                  --fingerprint prints only this machine's, to send to the other admin
  a2p2 version [--daemon] [--schema | --check-schema] [--json]  show builds and check the home schema
  a2p2 stop | daemon
  a2p2 daemon --wait              for a service: if a daemon runs already, take over when it ends
  a2p2 mcp --harness NAME [--name LABEL]     stdio MCP server (launched by harnesses)
  a2p2 mcp --harness NAME --name LABEL --lead AGENT
                                  the same for a worker, as in a sandbox: it can only send to AGENT,
                                  on this machine, and read what is sent to it; never files
  a2p2 hook --harness NAME --event EVENT [--as LABEL]  unread notice (launched by harness hooks)

IDs: message IDs take a 12-to-64-hex-character prefix; machine IDs take 8 to 64 hex characters.
Most commands accept --json. State lives in $A2P2_HOME (default ~/.a2p2).
Docs and source: https://github.com/wallter/a2p2
`
