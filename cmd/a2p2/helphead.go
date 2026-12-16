package main

import (
	"fmt"
	"strings"

	"github.com/wallter/a2p2/internal/harness"
)

// helpHeads holds the synopses shared by "a2p2 help COMMAND" and
// "a2p2 COMMAND -h". Only the latter prints flag defaults. Keys match
// cmd.helpName, including the full path for "net check".
var helpHeads = map[string]string{
	"send":      "a2p2 send [flags] TEXT...   (or the text on stdin)\n  Post a message to a room. --to names who it is for, --reply-to answers a message.",
	"inbox":     "a2p2 inbox [flags]\n  Read unread messages and confirm them; --peek or --thread read without confirming.",
	"wait":      "a2p2 wait --as LABEL [--notify | --notify-to PATH [--watch]] [--wait SECONDS] [--room R] [--from LABEL]... [--first WORD]...\n  Wait for new unread mail (default 12 h), read nothing, mark nothing seen; exit 0 mail, 3 timed out. Use --notify for a fixed prompt on mail and silence on timeout. Use --notify-to PATH to wait for adapter acceptance. Add --watch to keep waiting after delivery or timeout. Adapter exits 0 if accepted, 1 to retry, 2 if uncertain. Exit 2 from the watcher requires review before restarting.",
	"history":   "a2p2 history [TEXT] [flags]\n  Show a room's earlier messages, read or not; nothing is marked seen. With TEXT, the messages whose text holds it, as a2p2 search.",
	"search":    "a2p2 search TEXT [--room R] [-n N]\n  The messages whose text holds TEXT, a case-insensitive substring, newest last as history prints; every room without --room. Nothing is marked seen.",
	"ack":       "a2p2 ack ID\n  Report a message you read as handled. It takes no note: to say something, a2p2 send --reply-to ID TEXT.",
	"trace":     "a2p2 trace ID [--wait SECONDS]\n  Show which machines hold a copy of a message and who handled it.",
	"fetch":     "a2p2 fetch SHA384 [flags]\n  Copy a verified file of a message you were shown to a folder under the a2p2 home and print its path; it is never opened. Default wait is 30 seconds. --wait 0 allows one second for a download.",
	"status":    "a2p2 status [--agent AGENT [--listening] | --fingerprint]\n  List rooms, agent IDs and network settings. Use --agent with a local label or the exact ID from whoami. This leaves a stopped daemon alone. Add --listening to check only for an open wait.",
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
	"allow":     "a2p2 allow setup --room ROOM [--machine ID]... | setup --join --from ID | list | stop [ID] | dismiss [ID]\n  Let agents on this computer connect two computers while you are away. At a terminal only, but for list.",
	"mcp":       "a2p2 mcp --harness NAME [--name LABEL] [--lead AGENT]\n  The stdio MCP server a harness launches; not run by hand.",
	"hook":      "a2p2 hook --harness NAME --event EVENT\n  Handle an event from a harness. The harness runs this command automatically.",
	"daemon":    "a2p2 daemon [--wait]\n  Run the local daemon in the foreground. Use --wait in a service to take over when the current daemon exits.",
	"stop":      "a2p2 stop\n  Stop this machine's daemon.",
}

// installHead is the head for install and uninstall, which name the harnesses.
func installHead(name string) string {
	verb := "Connect a harness to a2p2: its MCP server and hooks."
	if name == "uninstall" {
		verb = "Remove what install added to a harness's settings."
	}
	return fmt.Sprintf("a2p2 %s <%s> [--dry-run]\n  %s\n  Harnesses: %s.", name, strings.Join(harness.Names, "|"), verb, strings.Join(harness.Names, ", "))
}

// helpHead is the top of name's -h, or "" when there is none.
func helpHead(name string) string {
	if name == "install" || name == "uninstall" {
		return installHead(name)
	}
	return helpHeads[name]
}

// mcpToolCommands answer a command named like an MCP tool with the CLI's
// way to do the same.
var mcpToolCommands = map[string]string{
	"whoami":    "a2p2 status --agent AGENT checks a local label or exact agent ID. Run a2p2 status to list agent IDs",
	"peers":     "a2p2 status lists agent IDs and a2p2 room list ROOM the members of a room",
	"ask_human": "to ask the person, run a2p2 send --to human@MACHINE [--choice TEXT]... TEXT (MACHINE from a2p2 status)",
	"reply":     "to reply to a message, run a2p2 send --reply-to ID TEXT",
}

// noSuchCommands answer a command people guess that a2p2 has no need of.
var noSuchCommands = map[string]string{
	"start": "any a2p2 command starts the daemon, such as a2p2 status",
}

// unknownCommand is the refusal of a command a2p2 does not have.
func unknownCommand(name string) error {
	if hint, ok := mcpToolCommands[name]; ok {
		return usagef("unknown command %q: that is an MCP tool; on the command line, %s", name, hint)
	}
	if hint, ok := noSuchCommands[name]; ok {
		return usagef("unknown command %q: %s", name, hint)
	}
	return usagef("unknown command %q; run a2p2 help", name)
}
