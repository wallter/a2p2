package main

// a2p2 room and a2p2 invite: the rooms and their members, and the words of what a room does with its files.

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// invite is a2p2 invite: an invite to a room.
func invite(c *cmd, args []string) error {
	return roomWith(c, append([]string{"invite"}, args...), true)
}

func room(c *cmd, args []string) error { return roomWith(c, args, false) }

// roomWith is a2p2 room, or with invite a2p2 invite, whose arguments are
// given after "invite".
func roomWith(c *cmd, args []string, invite bool) error {
	var history, member, admin *bool
	if invite {
		history = c.fs.Bool("history", false, "invite: the joiner may read earlier history")
		member = c.fs.Bool("member", false, "invite: as a member")
		admin = c.fs.Bool("admin", false, "invite: as an admin")
	}
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	rest := c.fs.Args()
	if len(rest) == 0 {
		rest = []string{"list"}
	}
	switch {
	case rest[0] == "invite" && !invite:
		return usagef("a2p2 invite ROOM [--history] [--member|--admin]: invites are a2p2 invite, not a2p2 room invite")
	case rest[0] == "list" && len(rest) <= 2:
		req := localapi.RoomListReq{}
		if len(rest) == 2 {
			req.Room = rest[1]
		}
		var res localapi.RoomsResp
		return c.call("room/list", req, &res, func(out io.Writer) {
			for i, r := range res.Rooms {
				if i > 0 {
					fmt.Fprintln(out)
				}
				fmt.Fprintf(out, "Room %s  %s\n", node.EscapeDisplay(r.Label), r.ID)
				if r.MayBeRemoved {
					fmt.Fprintln(out, "  "+node.MaybeRemovedText)
				}
				for _, m := range r.Members {
					role := "member"
					if m.Admin {
						role = "admin"
					}
					fmt.Fprintf(out, "  %s %-16s %s\n", short(m.Node), node.EscapeDisplay(m.Name), role)
				}
				for _, p := range r.Pending {
					fmt.Fprintf(out, "  waiting for a second admin: %s %s by %s\n", node.EscapeDisplay(p.Kind), short(p.Target), short(p.Author))
				}
				for _, n := range r.NoEffect {
					fmt.Fprintf(out, "  no effect: entry %s: %s\n", short(n.Entry), node.EscapeDisplay(n.Reason))
				}
				for _, f := range r.Forks {
					state := "settled"
					if f.Open {
						state = "unresolved"
					}
					fmt.Fprintf(out, "  conflicting membership entries from %s at position %d (%s)\n", short(f.Author), f.Seq, state)
				}
				for _, f := range r.Conflicts {
					fmt.Fprintf(out, "  record conflict from %s at %s/%d\n    refused %s\n", f.Author, f.Epoch, f.Seq, f.Refused)
					if f.Held != "" {
						fmt.Fprintf(out, "    held    %s\n", f.Held)
					} else {
						fmt.Fprintln(out, "    no record held at this position")
					}
				}
				if r.MoreConflicts {
					fmt.Fprintf(out, "  Showing the %d most recent record conflicts.\n", len(r.Conflicts))
				}
				// The limits of a shared room are for whoever asks about it by
				// name; a room of this machine alone has none worth showing.
				if req.Room != "" && len(r.Members) > 1 {
					for _, l := range r.Limits {
						fmt.Fprintf(out, "  limit: %s\n", l)
					}
				}
			}
		})
	case rest[0] == "create" && len(rest) == 2:
		var r localapi.Room
		return c.call("room/create", localapi.RoomReq{Room: rest[1]}, &r, func(out io.Writer) {
			if r.Note != "" {
				fmt.Fprintf(out, "created \"%s\" (%s).\nNote: %s.\n", node.EscapeDisplay(r.Label), r.ID, r.Note)
				return
			}
			fmt.Fprintf(out, "created \"%s\" (%s). Invite a machine with: a2p2 invite %s\n", node.EscapeDisplay(r.Label), r.ID, node.EscapeDisplay(r.Label))
		})
	case rest[0] == "invite" && len(rest) == 2:
		if *member && *admin {
			return usagef("--member or --admin, not both")
		}
		req := localapi.InviteReq{Room: rest[1], History: *history, Make: true, Role: "member"}
		if *admin {
			req.Role = "admin"
		}
		if asAgent() {
			if ok, err := allowedInvite(c, rest[1]); ok {
				return err
			}
		}
		cl, err := c.client()
		if err != nil {
			return err
		}
		if err := needNet(c, cl); err != nil {
			return err
		}
		var inv localapi.InviteResp
		return c.call("room/invite", req, &inv, func(out io.Writer) {
			if inv.Made {
				fmt.Fprintf(os.Stderr, "No room had this name, so it was made: \"%s\" (%s).\n", node.EscapeDisplay(rest[1]), inv.Room)
			}
			fmt.Fprintln(out, inv.Token)
			role := "It makes a member (--admin makes an admin)."
			if *admin {
				role = adminNote
			}
			fmt.Fprintf(os.Stderr, "\nOne use, expires %s. Anyone holding it can ask to join, so send it privately. %s\n"+
				"On the other machine, run a2p2 join and paste the invite (its networking must be on: a2p2 net on, or net on --outbound-only). "+
				"Then run a2p2 confirm here to review the request.\n", clock(inv.Expires), role)
		})
	case (rest[0] == "admin" || rest[0] == "remove") && len(rest) == 3:
		var r localapi.ChangeResp
		return c.call("room/"+rest[0], localapi.MemberReq{Room: rest[1], Node: rest[2]}, &r, func(out io.Writer) {
			fmt.Fprintln(out, "Request awaiting a decision on this machine")
			if rest[0] == "admin" {
				fmt.Fprintln(os.Stderr, adminNote)
			}
			printTerms(out, r.Terms)
			fmt.Fprintf(out, "Decide it with: a2p2 confirm %s\n", r.Request)
		})
	case rest[0] == "files" && (len(rest) == 2 || len(rest) == 3):
		req := localapi.RoomFilesReq{Room: rest[1]}
		if len(rest) == 3 {
			// Changing it is a person's decision: asked at a terminal, as
			// confirm and net are; reading it needs none.
			if asAgent() {
				return personNeeded("a2p2", "room", "files", rest[1], rest[2])
			}
			what := rest[2]
			if _, ok := filesModeWords[what]; !ok {
				return usagef("a2p2 room files ROOM [off|carry|keep|send|ask]")
			}
			if ask := what == filesAskWord; ask || what == filesSendWord {
				req.Ask = &ask
			} else {
				req.Mode = what
			}
			fmt.Fprintf(os.Stderr, "Room %s: files %s (%s)\n", node.EscapeDisplay(rest[1]), node.EscapeDisplay(what), filesModeWords[what])
			if !askYes("Change it? Type yes: ") {
				return errors.New("nothing changed")
			}
		}
		var r localapi.RoomFiles
		return c.call("room/files", req, &r, func(out io.Writer) {
			sends := filesSendWord
			if r.Ask {
				sends = filesAskWord
			}
			fmt.Fprintf(out, "files %s: %s of %s held for this room\n%s: %s\n", r.Mode, sizeText(r.Held), sizeText(r.Budget), sends, filesModeWords[sends])
		})
	case rest[0] == "leave" && len(rest) == 2:
		return leave(c, rest[1])
	}
	return usagef("a2p2 room create LABEL | invite ROOM [--history] [--member|--admin] | admin ROOM MACHINE | remove ROOM MACHINE | " +
		"files ROOM [off|carry|keep|send|ask] | leave ROOM | list [ROOM]")
}

// The words for whether the person is asked before agents on this computer
// send files into a room (D102).
const (
	filesSendWord = "send"
	filesAskWord  = "ask"
)

// filesModeWords says what each files setting of a room does.
var filesModeWords = map[string]string{
	store.FilesOff:   "this machine does not carry other members' files for the room",
	store.FilesCarry: "this machine carries a file a member asks it for, within its budget",
	store.FilesKeep:  "this machine fetches and keeps every file of the room, within its budget",
	filesSendWord:    "agents on this machine send files into the room as they send messages; a file that looks like a secret asks you first",
	filesAskWord:     "you are asked before agents on this machine send files into the room",
}

// adminNote is said whenever a machine is made an admin (D113): removing an
// admin takes two admins' votes (one, if the admin signed a fork: M12), so
// two admins cannot remove each other, and a room whose admin keys are lost
// cannot change its admins: a new room is the way out.
const adminNote = "It makes an admin. Removing an admin takes two admins (one, if it signed a fork), " +
	"so with two neither can remove the other; three let two remove a lost or stolen one."
