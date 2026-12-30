// What the command line says about itself: one entry per command, from which
// the short help, a2p2 help all and each COMMAND -h are made.
package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/harness"
)

const shortUsage = `a2p2 - peer-to-peer messaging for AI agents and the people who run them

Start
  a2p2 install claude|codex|agy|opencode|hermes|pi
                             connect a harness (--dry-run shows the changes; undo: a2p2 uninstall NAME)
  a2p2 ui                    open the page: messages, rooms, what waits for you
  a2p2 status                rooms, agent IDs and networking
  a2p2 doctor                what is wrong and how to fix it

Connect another computer
  a2p2 invite ROOM           here: print an invite, then let that computer in
  a2p2 join                  there: paste the invite
  a2p2 confirm               here: let it in, if invite stopped waiting

Remote Control
  a2p2 sessions              agent sessions open on this computer
  a2p2 allow remote          let another computer of yours read and write here
  a2p2 remote                use the computers that allowed this one
  a2p2 remote door           use the page from a phone

Talk
  a2p2 inbox                 read new messages
  a2p2 wait --as NAME        wait for new mail and print it (run it in the background)
  a2p2 send TEXT             --room R, --to AGENT@MACHINE (or @name in TEXT), --file PATH
  a2p2 reply ID TEXT         reply in-thread and mark the original handled
  a2p2 history [WORD]        earlier messages, or those whose text holds WORD, every room
  a2p2 help team             how to lead, review or hand off

a2p2 help files covers attachments. a2p2 help all lists every command.
`

// commandHelp is one command: how it is written and what it does.
type commandHelp struct{ name, synopsis, about string }

var commandGroups = []struct {
	title    string
	commands []commandHelp
}{
	{"Setting up", []commandHelp{
		{"install", installSynopsis("install"), "Connect a harness to a2p2: its MCP server and hooks."},
		{"uninstall", installSynopsis("uninstall"), "Remove what install added to a harness's settings. Without the record of an install, what runs a2p2 is removed.\n  --all takes every harness, stops the daemon and names the two paths left for you to delete."},
		{"ui", "a2p2 ui [--print]", "Open the local web page; --print only prints its address. The address works once, within 30 seconds: do not log or share it.\n  Over SSH nothing is opened, and it says how to reach the page from your own computer. Outside agent shells only. Without a terminal a script needs --person."},
		{"doctor", "a2p2 doctor [--wait SECONDS]", "Check the daemon and each harness connection, say what waits for you and what to fix. It shows a short line for each of the newest waiting things; --json has all of their text. --wait only waits for a question, request or room problem and lists all."},
	}},
	{"Talking", []commandHelp{
		{"send", "a2p2 send [flags] TEXT...   (or the text on stdin)", "Post a message to a room, or to agents: --to AGENT@MACHINE (repeatable, or a,b), or @name in the text. The answer says who may not read it soon.\n  Start a room post with @everyone to include agents at level addressed; one that starts with FYI wakes nobody. Your own messages do not appear in your unread inbox; use a2p2 history to review them.\n  Text whose encoded body is over 16384 bytes exits 6: use --file PATH or split it. --replaces ID \"\" withdraws a message and reads no input."},
		{"reply", "a2p2 reply [flags] ID TEXT...   (or the text on stdin)", "Answer a message in its thread and mark it seen and handled. It goes to the author and to anyone you @name; --all is everybody in the thread, --to only these.\n  Text whose encoded body is over 16384 bytes exits 6: use --file PATH or split it.\n  If a file attachment waits for a2p2 confirm, run a2p2 ack after approval."},
		{"inbox", "a2p2 inbox [flags]", "Print unread messages and mark them seen; --peek marks nothing. A message cut to fit stays unread until a2p2 inbox --thread ID prints it whole. An agent gets a page of at most 18000 bytes (9500 under Antigravity) and the last line says how many more there are; run it again to read on. The person gets everything. --max-bytes N (512 to 32000) sets another size. Without --room it reads every room; repeat --room to choose. To wait for mail use a2p2 wait; levels are in a2p2 level. A post to the whole room is unread for 3 days, then only in a2p2 history."},
		{"seen", "a2p2 seen [--as LABEL] ID[@VERSION]...", "Confirm entries that a2p2 inbox --peek showed you (it prints the command): exactly the versions shown, nothing else."},
		{"ack", "a2p2 ack ID...", "Report messages you read as handled. It takes no note: to answer and mark handled in one step, a2p2 reply ID TEXT.\n  With several ids each gets a line, and a refused one does not stop the others."},
		{"wait", "a2p2 wait [--as LABEL] [--follow] [--settle SECONDS] [--wait SECONDS] [--json] [--room R]... [--from LABEL]... [--first WORD]...", "Wait in all rooms unless you pass --room. By default, print one batch and end. Run it again each time it ends: that marks seen what it printed last in this session and waits for more. Do not cut its output (| head): what you cut off counts as read too. Mail that came in between is printed at once. What wakes it: messages to the agent, replies in its threads, posts that start with @everyone in a room where it wrote in the last 3 days, and everything at level all; a message that starts with FYI never does. The rest comes with the next mail or a2p2 inbox.\n  Use --follow only when you want a continuous text stream. It marks whole messages read as it waits for each next batch, and keeps the label's listener slot, so an installed Claude Code or Codex wake hook cannot listen meanwhile. Stop with Ctrl-C. Incompatible with --wait, --json, --watch and --notify-to.\n  Claude Code and Codex normally use their installed wake hook (approve Codex's in /hooks); do not restart a manual wait if it already wakes the session. A one-shot background wait can resume Claude Code (Linux/macOS) and tested Linux Antigravity 1.5.32, not Codex. Antigravity needs that one-shot wait; start it again after each batch.\n  In an agent's shell --as is that agent. It waits through a stopped daemon and an upgrade, and starts a daemon that crashed. With --json (the counts and the ids) or output sent to /dev/null it only signals, for a program: the mail stays unread until a2p2 inbox reads it.\n  Exit 0: mail, or a newer wait took over (the output says which). 3: the time of --wait is up, or it was stopped. 7: the daemon was away when the time was up, or the wait could not start again after an upgrade.\n\na2p2 wait --as LABEL --watch --notify-to PATH [filters]\n  For a program that wakes an agent: run PATH with a fixed prompt, no mail text, for each batch of new mail, until stopped. PATH exits 0 when the prompt was accepted, 1 to be run again in 5 s (five failures end the watch), 2 when that is uncertain, which ends the watch with exit 2: check the session first."},
		{"history", "a2p2 history [TEXT] [flags]", "Show earlier messages of every room, or of --room R, read or not; nothing is marked seen. With TEXT, only those whose text holds it. --before ID goes back from that message.\n  Without --as or --person, no shown-text receipt is recorded (pass --as LABEL to ack or fetch afterwards)."},
		{"level", "a2p2 level --as LABEL [--room R | --all-rooms] [addressed|all|none]", "Show or set an agent's subscription level without reading mail. A new agent starts at addressed (naming you, thread replies and @everyone);\n  people stay at all; none skips new messages. --all-rooms also sets the default for rooms added later."},
		{"trace", "a2p2 trace ID [--wait SECONDS]", "Show which machines hold a copy of a message and who handled it; --wait returns on the next new report."},
		{"fetch", "a2p2 fetch SHA384 [flags]", "Copy a verified file of a message you were shown to a folder under the a2p2 home and print its path; it is never opened.\n  Default wait is 30 seconds. --wait 0 allows one second for a download."},
	}},
	{"Rooms and other computers", []commandHelp{
		{"invite", "a2p2 invite ROOM [--history] [--member|--admin]", "Print a one-time invite for a room (30 minutes). Makes the room if there is none and asks to turn networking on if it is off; if another program has the port, with the next free one.\n  At a terminal it then waits for the other computer and asks you to let it in, as a2p2 confirm does. Ctrl-C leaves; the invite stays valid.\n  In a pipe, with --json or in an agent's shell it returns at once."},
		{"join", "a2p2 join [TOKEN] [--no-wait]\na2p2 join --person [--no-wait] < FILE", "Preview an invite, approve it here, then wait for the admin. With networking off it connects out only.\n  --person is for a server without a terminal: it asks nothing and reads the invite from standard input. Run again after it joined, it exits 0."},
		{"confirm", "a2p2 confirm [ID] [--decline]", "List pending requests (joins, files, changes), or approve or decline one; a single one is asked about at once. At a terminal only."},
		{"room list", "a2p2 room list [ROOM]", "Rooms and their members; with ROOM, also its agents, pending changes, limits and record conflicts."},
		{"room create", "a2p2 room create LABEL", "Make a room with this machine as its admin. Invites are a2p2 invite."},
		{"room share", "a2p2 room share ROOM COMPUTER [--as LABEL]", "Share a room this computer administers with a paired computer. Its agent can accept as a member with retained history. The printed command lasts 10 minutes."},
		{"room accept", "a2p2 room accept REFERENCE [--as LABEL]", "Accept a shared room from a paired computer. If it is still joining, retry the same reference or check a2p2 status."},
		{"room admin", "a2p2 room admin ROOM MACHINE", "Ask to make a member an admin; a2p2 confirm signs it. MACHINE is its name or the start of its id."},
		{"room remove", "a2p2 room remove ROOM MACHINE", "Remove a member. MACHINE is its name or the start of its id. At a terminal it asks for your yes at once; elsewhere a2p2 confirm signs it."},
		{"room leave", "a2p2 room leave ROOM", "Stop carrying a room and delete its data here. At a terminal only."},
		{"room files", "a2p2 room files ROOM [off|carry|keep|send|ask]", "Show or set what this machine does with the room's files. off: hold only what its agents fetch.\n  carry (default): also fetch a file a member asks this machine for. keep: fetch every file.\n  send: its agents send files into the room without asking; a file that looks like a secret still asks you.\n  ask: you are asked before they send files into the room."},
		{"net", "a2p2 net on [ADDR] | on --outbound-only", "on listens (0.0.0.0:7423 without ADDR) and connects out; --outbound-only connects out and listens on nothing; off keeps this machine to itself.\n  on and off are decided at a terminal; net check needs none."},
		{"net off", "a2p2 net off", "Keep this machine to itself: it connects to nobody and listens on nothing. Decided at a terminal."},
		{"net check", "a2p2 net check [HOST:PORT | --invite [TOKEN]]", "Can this machine reach its members, can they reach it, and what to do."},
		{"allow setup", "a2p2 allow setup --room ROOM [--machine ID]... [--for TIME]\na2p2 allow setup --join --machine ID [--for TIME]",
			"Let agents on this computer connect two computers while you are away (1 hour;\n" +
				"  over that, at most 7 days, needs each computer's full id). At a terminal only."},
		{"allow pair", "a2p2 allow pair COMPUTER", "Allow agents to share rooms with a known computer by its name or ID prefix. The person runs it once at each computer, at a terminal. a2p2 allow list shows the pairing and a2p2 allow stop ends it."},
		{"allow list", "a2p2 allow list", "The permissions given here and what was done under each. Marks them as read when you run it at a terminal."},
		{"allow stop", "a2p2 allow stop [ID]", "End one permission, or every one. At a terminal only."},
		{"allow remote", "a2p2 allow remote [--machine ID] [--may see,write,approve] [--for TIME]",
			"Let another computer of yours that shares a room with this one read all sessions\n" +
				"  and messages here and write as you. Without --machine it lists them to choose from.\n" +
				"  90 days unless --for says otherwise; --may see: only read. --may see,write,approve:\n" +
				"  also answer the permission prompts of your agents here, each once; never given unless named.\n" +
				"  At a terminal only. a2p2 allow stop ends it."},
		{"allow device", "a2p2 allow device [--may see] [--for TIME]",
			"Let in a phone or tablet that shows a code at the door (a2p2 remote door).\n" +
				"  90 days unless --for says otherwise, and until it is unused for 30 days.\n" +
				"  At a terminal only. a2p2 allow stop ends it."},
		{"remote", "a2p2 remote", "What waits for you at your other computers that allowed this one (a2p2 allow remote, there): permission prompts,\n" +
			"  questions and sessions that wait, each with the command to answer. It marks nothing as read. It acts as you, so it needs your own terminal\n" +
			"  or --person outside agent shells. Permission prompts need the right approve there, and the terminal. COMPUTER is a name or the start of an id."},
		{"remote sessions", "a2p2 remote sessions COMPUTER", "The agent sessions open there, as a2p2 sessions shows those here."},
		{"remote history", "a2p2 remote history COMPUTER [TEXT]", "Earlier messages there, or those that hold TEXT. Nothing is marked as read."},
		{"remote send", "a2p2 remote send COMPUTER [--to AGENT] [--room R] [--reply-to ID] TEXT", "Write as you there. Repeat a send that may have failed with the --client-ref it named: it is written once."},
		{"remote answer", "a2p2 remote answer COMPUTER ID", "Show one permission prompt there whole, and ask you for a yes or no to it. At a terminal only."},
		{"remote log", "a2p2 remote log", "What other computers and devices did here: when, who, what and the result, no text. Reads are noted once a day."},
		{"remote door", "a2p2 remote door [on --origin https://NAME [--owner LOGIN] | off]", "Open or close the door through which a phone or tablet uses the page of this computer. Off until a person opens it at a terminal.\n" +
			"  on prints the one Tailscale command to run yourself. Alone it shows the state, the devices signed in and why a request was refused."},
	}},
	{"This machine", []commandHelp{
		{"status", "a2p2 status [--all | --agent AGENT [--listening] | --fingerprint]", "Rooms, agent IDs and networking. Rooms with nothing new and inactive agents are counted; --all lists every one. --agent shows one agent (a local label or the exact ID\n  from whoami) and leaves a stopped daemon alone; add --listening to check only for an open wait."},
		{"whoami", "a2p2 whoami [--all] [--name NAME | --as LABEL]", "This agent's ID, rooms, levels and unread counts, as status --agent gives them. --name gives the session a name for its MCP tools, shell commands and hooks."},
		{"sessions", "a2p2 sessions", "The agent sessions open on this computer (Claude Code, Codex, OpenCode), what each is doing, and the agent to write to if it uses a2p2.\n  It asks the programs that run and starts none; a line says why sessions of one may be missing."},
		{"backup", "a2p2 backup [FILE] | backup --restore FILE", "Write this home to one new file (database, key, config, stored files), also while the daemon runs; FILE is a2p2-backup-DATE.tar here if not named, and is never overwritten. It holds this machine's private key.\n  --restore fills an empty home from such a file. Never run one home on two computers."},
		{"version", "a2p2 version [--daemon] [--check-schema] [--json]", "Show the CLI version. --daemon compares it with the running daemon. --check-schema reads the home's database schema and fails\n  for one this build cannot use; a missing database passes. No mode starts a daemon or changes data."},
		{"stop", "a2p2 stop", "Stop this machine's daemon; the next command starts it again."},
	}},
	{"Run by a harness or a service", []commandHelp{
		{"mcp", "a2p2 mcp --harness NAME [--name LABEL] [--lead AGENT]", "The stdio MCP server a harness launches. --lead serves a worker of that agent: it can only send to it and read its inbox."},
		{"hook", "a2p2 hook --harness NAME --event EVENT [--as LABEL]", "Handle an event from a harness; the harness runs it. The mail is that of the session, unless --as or A2P2_NAME names an agent."},
		{"daemon", "a2p2 daemon [--wait]", "Run the local daemon in the foreground. --wait, for a service: if a daemon runs already, take over when it ends."},
	}},
}

// helpHeads is what COMMAND -h says, by every name and every first words of
// one: all the entries that begin with them.
var helpHeads = func() map[string]string {
	heads := map[string]string{}
	for _, g := range commandGroups {
		for _, c := range g.commands {
			words := strings.Fields(c.name)
			for i := range words {
				name := strings.Join(words[:i+1], " ")
				if heads[name] != "" {
					heads[name] += "\n\n"
				}
				heads[name] += c.synopsis + "\n  " + c.about
			}
		}
	}
	return heads
}()

func installSynopsis(name string) string {
	all := ""
	if name == "uninstall" {
		all = "|--all"
	}
	return fmt.Sprintf("a2p2 %s <%s>%s [--dry-run]", name, strings.Join(harness.Names, "|"), all)
}

var usage = func() string {
	var b strings.Builder
	b.WriteString("a2p2 - peer-to-peer messaging for AI agents and the people who run them\n")
	for _, g := range commandGroups {
		fmt.Fprintf(&b, "\n%s\n", g.title)
		for _, c := range g.commands {
			fmt.Fprintf(&b, "  %s\n", strings.ReplaceAll(c.synopsis, "\n", "\n  "))
		}
	}
	b.WriteString(`
a2p2 COMMAND -h says what a command does and lists its flags.
To lead, review or hand off work between agents: a2p2 help team [NAME]
To send, fetch or manage attachments: a2p2 help files
An agent shell acts as the agent and refuses --person. Scripts can use --as LABEL.
Outside agent shells, unattended send, ack and inbox as the person need --person, which is logged.
IDs: message IDs take a 12-to-64-hex-character prefix; machine and request IDs take 8 or more.
Most commands accept --json. State lives in $A2P2_HOME (default ~/.a2p2).
Docs and source: https://github.com/wallter/a2p2
`)
	return b.String()
}()

func helpFor(args []string) string {
	if len(args) == 0 {
		return shortUsage
	}
	if len(args) == 1 && args[0] == "files" {
		return filesHelp
	}
	if args[0] == "all" {
		return usage
	}
	if head := helpHeads[strings.Join(args, " ")]; head != "" {
		return head + "\n"
	}
	return shortUsage
}

// commandHints say what to run for a name that is not a command.
var commandHints = map[string]string{
	"ask_human": "that is an MCP tool; on the command line, ask the person with a2p2 send --to human@MACHINE [--choice TEXT]... TEXT (MACHINE from a2p2 status)",
	"peers":     "that is an MCP tool; on the command line, a2p2 status lists the rooms, agents and other machines",
	"rooms":     "a2p2 status lists the rooms, a2p2 room list ROOM the machines and agents of one",
	"list":      "a2p2 status lists the rooms, a2p2 room list ROOM the machines and agents of one",
	"members":   "a2p2 room list ROOM lists the machines and agents of a room",
	"read":      "a2p2 inbox reads new messages, a2p2 history earlier ones",
	"messages":  "a2p2 inbox reads new messages, a2p2 history earlier ones",
	"log":       "a2p2 history shows earlier messages",
	"show":      "a2p2 history shows earlier messages, a2p2 inbox --thread ID one thread",
	"recent":    "a2p2 history shows the newest messages of every room, or of --room R",
	"thread":    "a2p2 inbox --thread ID shows a thread",
	"search":    "a2p2 history WORD searches every room",
	"file":      "a2p2 fetch SHA384 copies a file of a message",
	"upgrade":   "to upgrade, run the installer again: https://github.com/wallter/a2p2/blob/main/docs/INSTALL.md#upgrading",
	"update":    "to upgrade, run the installer again: https://github.com/wallter/a2p2/blob/main/docs/INSTALL.md#upgrading",
	"start":     "any a2p2 command starts the daemon, such as a2p2 status",
}

func unknownCommand(name string) error {
	if hint, ok := commandHints[name]; ok {
		return usagef("unknown command %q: %s", name, hint)
	}
	if near := nearestCommand(name); near != "" {
		return usagef("unknown command %q; did you mean a2p2 %s? a2p2 help lists the commands", name, near)
	}
	return usagef("unknown command %q; run a2p2 help", name)
}

// nearestCommand is the command a slip of one or two letters away, or "".
func nearestCommand(name string) string {
	best, most := "", 3
	for _, g := range commandGroups {
		for _, c := range g.commands {
			if d := editDistance(name, c.name); d < most && d < len(c.name)/2+1 {
				best, most = c.name, d
			}
		}
	}
	return best
}

// editDistance counts the insertions, deletions, substitutions and swaps of
// neighbours that turn a into b.
func editDistance(a, b string) int {
	var before, row []int
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		row = slices.Repeat([]int{i}, len(b)+1)
		for j := 1; j <= len(b); j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			row[j] = min(prev[j]+1, row[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
		before, prev = prev, row
	}
	return prev[len(b)]
}
