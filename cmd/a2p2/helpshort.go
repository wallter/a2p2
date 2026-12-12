package main

import "strings"

// shortUsage is a2p2 help: what most people and agents need. Everything
// else is in usage, a2p2 help all.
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
  a2p2 send TEXT             --room R, --to AGENT@MACHINE, --reply-to ID, --file PATH
  a2p2 history               earlier messages

a2p2 help all lists every command, a2p2 COMMAND -h the flags of one.
`

// helpFor answers a2p2 help, help all and help COMMAND.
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
