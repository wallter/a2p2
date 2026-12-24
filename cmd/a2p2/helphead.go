package main

import (
	"fmt"
	"strings"

	"github.com/wallter/a2p2/internal/harness"
)

var helpHeads = map[string]string{
	"send":      "a2p2 send [flags] TEXT...   (or the text on stdin)\n  Post a message to a room. --to names who it is for, --reply-to answers a message. Your own messages do not appear in your unread inbox; use a2p2 history to review them. Text whose encoded body is over 16384 bytes exits 6: use --file PATH or split it.",
	"reply":     "a2p2 reply [flags] ID TEXT...   (or the text on stdin)\n  Answer a message in its room and thread, addressing its author and thread posters (--all: also those it names who have not posted; --to: only these) and marking the original handled when eligible. Text whose encoded body is over 16384 bytes exits 6: use --file PATH or split it. If a file attachment waits for a2p2 confirm, run a2p2 ack after approval.",
	"inbox":     "a2p2 inbox [flags]\n  Print unread messages and mark them seen; --peek marks nothing. A message cut to fit stays unread until a2p2 inbox --thread ID prints it whole. An agent gets a page of at most 18000 bytes (9500 under Antigravity) and the last line says how many more there are; run it again to read on. The person gets everything. --max-bytes N (512 to 32000) sets another size. Without --room it reads every room; repeat --room to choose. To wait for mail use a2p2 wait; levels are in a2p2 level. A post to the whole room is unread for 3 days, then only in a2p2 history.",
	"wait":      "a2p2 wait [--as LABEL] [--settle SECONDS] [--wait SECONDS] [--json] [--room R]... [--from LABEL]... [--first WORD]...\n  Wait for new mail of an agent, print it as a2p2 inbox does, and end. Run it in the background and run it again each time it ends: that marks seen what it printed last and waits for more. Mail that came in between is printed at once. What wakes it: messages to the agent, replies in its threads, posts that start with @everyone in a room where it wrote in the last 3 days, and everything at level all; a message that starts with FYI never does. The rest comes with the next mail or a2p2 inbox.\n  In an agent's shell --as is that agent. It waits through a stopped daemon and an upgrade. A second wait for the same mail ends the first. With the output sent to /dev/null it only signals: read with a2p2 inbox.\n  Exit 0: mail, or a newer wait took over (the output says which). 3: the time of --wait is up, or it was stopped. 7: the daemon was away when the time was up, or the wait could not start again after an upgrade.\n\na2p2 wait --as LABEL --watch --notify-to PATH [filters]\n  For a program that wakes an agent: run PATH with a fixed prompt, no mail text, for each batch of new mail, until stopped. PATH exits 0 when the prompt was accepted, 1 to be run again in 5 s (five failures end the watch), 2 when that is uncertain, which ends the watch with exit 2: check the session first.",
	"history":   "a2p2 history [TEXT] [flags]\n  Show a room's earlier messages, read or not; nothing is marked seen. Without --as or --person, no shown-text receipt is recorded (pass --as LABEL to ack or fetch afterwards). With TEXT, the messages whose text holds it, a case-insensitive substring, every room without --room.",
	"ack":       "a2p2 ack ID...\n  Report messages you read as handled. It takes no note: to answer and mark handled in one step, a2p2 reply ID TEXT. With several ids each gets a line, and a refused one does not stop the others. With --json each line is an object with id and handled, or id, error and code.",
	"seen":      "a2p2 seen [--as LABEL] ID[@VERSION]...\n  Confirm entries that a2p2 inbox --peek showed you (it prints the command): exactly the versions shown, nothing else.",
	"level":     "a2p2 level --as LABEL [--room R | --all-rooms] [addressed|all|none]\n  Show or set an agent's subscription level without reading mail or marking anything seen. Setting a level requires --room R, or --all-rooms to change every room and the default for future rooms. A new agent label starts at addressed, the default (naming you, thread replies, and @everyone), and so does a new room for it unless --all-rooms set another; people stay at all.",
	"trace":     "a2p2 trace ID [--wait SECONDS]\n  Show which machines hold a copy of a message and who handled it.",
	"fetch":     "a2p2 fetch SHA384 [flags]\n  Copy a verified file of a message you were shown to a folder under the a2p2 home and print its path; it is never opened. Default wait is 30 seconds. --wait 0 allows one second for a download.",
	"status":    "a2p2 status [--all | --agent AGENT [--listening] | --fingerprint]\n  List rooms, agent IDs and network settings. Agents that were active lately are listed; --all lists every one. Use --agent with a local label or the exact ID from whoami. This leaves a stopped daemon alone. Add --listening to check only for an open wait.",
	"version":   "a2p2 version [--daemon] [--schema | --check-schema] [--json]\n  Show the CLI version. Compare a running daemon with --daemon or check the home with --schema. Use --check-schema before installation. It accepts a missing database and fails for unsupported schemas. No mode starts a daemon or migrates data.",
	"doctor":    "a2p2 doctor\n  Check the daemon and each harness connection, and say what to fix.",
	"join":      "a2p2 join [TOKEN] [--no-wait]\n  Preview an invite, approve it here, then wait for the admin. Asks to turn networking on if it is off.",
	"invite":    "a2p2 invite ROOM [--history] [--member|--admin]\n  Print a one-time invite for a room (30 minutes). Makes the room if there is none and asks to turn networking on if it is off.",
	"room":      "a2p2 room [list [ROOM] | create LABEL | admin ROOM MACHINE | remove ROOM MACHINE | files ROOM [off|carry|keep|send|ask] | leave ROOM]\n  Show and change rooms and their members. Invites are a2p2 invite.",
	"confirm":   "a2p2 confirm [ID] [--decline]\n  List pending requests (joins, files, changes), or approve or decline one; a single one is asked about at once. At a terminal only.",
	"alerts":    "a2p2 alerts [--wait SECONDS]\n  List alerts, or wait for one.",
	"net":       "a2p2 net on [ADDR] | on --outbound-only [...] | off | check [HOST:PORT | --invite [TOKEN]]\n  Choose how this machine reaches other machines; a2p2 help all lists the forms.",
	"net check": "a2p2 net check [HOST:PORT | --invite [TOKEN]]\n  Can this machine reach its members, can they reach it, and what to do.",
	"ui":        "a2p2 ui [--print]\n  Open the local web page; --print only prints its address.",
	"whoami":    "a2p2 whoami [--name NAME | --as LABEL]\n  This agent's ID, rooms, levels and unread counts, as status --agent gives them. --name gives the session a name for its MCP tools, shell commands and hooks.",
	"allow":     "a2p2 allow setup --room ROOM [--machine ID]... | setup --join --from ID | list | stop [ID] | dismiss [ID]\n  Let agents on this computer connect two computers while you are away. At a terminal only, but for list.",
	"secret":    "a2p2 secret send --room R (--to-machine ID | --room-members) [--ttl 30m] < FILE | exec ID --env VAR -- CMD... | list | revoke ID\n  Hand a secret to other machines of a room through memory only, never in a message, and run a command with it in an environment variable. Off unless config.json has \"secrets\": true.",
	"mcp":       "a2p2 mcp --harness NAME [--name LABEL] [--lead AGENT]\n  The stdio MCP server a harness launches; not run by hand.",
	"hook":      "a2p2 hook --harness NAME --event EVENT [--as LABEL]\n  Handle an event from a harness. The harness runs this command automatically; The mail is that of the session, unless --as or A2P2_NAME names an agent.",
	"daemon":    "a2p2 daemon [--wait]\n  Run the local daemon in the foreground. Use --wait in a service to take over when the current daemon exits.",
	"stop":      "a2p2 stop\n  Stop this machine's daemon.",
}

func installHead(name string) string {
	verb := "Connect a harness to a2p2: its MCP server and hooks."
	if name == "uninstall" {
		verb = "Remove what install added to a harness's settings."
	}
	return fmt.Sprintf("a2p2 %s <%s> [--dry-run]\n  %s\n  Harnesses: %s.", name, strings.Join(harness.Names, "|"), verb, strings.Join(harness.Names, ", "))
}

func helpHead(name string) string {
	if name == "install" || name == "uninstall" {
		return installHead(name)
	}
	return helpHeads[name]
}

var mcpToolCommands = map[string]string{
	"peers":     "a2p2 status lists agent IDs and a2p2 room list ROOM the members of a room",
	"ask_human": "to ask the person, run a2p2 send --to human@MACHINE [--choice TEXT]... TEXT (MACHINE from a2p2 status)",
}

var noSuchCommands = map[string]string{
	"start": "any a2p2 command starts the daemon, such as a2p2 status",
}

func unknownCommand(name string) error {
	if hint, ok := mcpToolCommands[name]; ok {
		return usagef("unknown command %q: that is an MCP tool; on the command line, %s", name, hint)
	}
	if hint, ok := noSuchCommands[name]; ok {
		return usagef("unknown command %q: %s", name, hint)
	}
	return usagef("unknown command %q; run a2p2 help", name)
}
