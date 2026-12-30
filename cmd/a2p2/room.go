package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func invite(c *cmd, args []string) error {
	return roomWith(c, append([]string{"invite"}, args...), true)
}

func room(c *cmd, args []string) error { return roomWith(c, args, false) }

func roomWith(c *cmd, args []string, invite bool) error {
	if verb, _ := verbOf(args); !invite && (verb == "share" || verb == "accept") {
		c.fs.StringVar(c.as, "as", "", "act as this agent label")
	}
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
	if invite && len(rest) != 2 {
		return usagef("a2p2 invite ROOM [--history] [--member|--admin]: name the room; a new name makes it")
	}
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
				fmt.Fprintf(out, "Room %s  %s\n", display.EscapeDisplay(r.Label), r.ID)
				if r.MayBeRemoved {
					fmt.Fprintln(out, "  "+node.MaybeRemovedText)
				}
				for _, m := range r.Members {
					role := "member"
					if m.Admin {
						role = "admin"
					}
					fmt.Fprintf(out, "  %s %-16s %s\n", short(m.Node), display.EscapeDisplay(m.Name), role)
				}
				for _, p := range r.Pending {
					fmt.Fprintf(out, "  waiting for a second admin: %s %s by %s\n", display.EscapeDisplay(p.Kind), short(p.Target), short(p.Author))
				}
				for _, n := range r.NoEffect {
					fmt.Fprintf(out, "  no effect: entry %s: %s\n", short(n.Entry), display.EscapeDisplay(n.Reason))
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

				if req.Room != "" && len(r.Agents) > 0 {
					fmt.Fprintln(out, "  agents")
					var inactive int
					for _, a := range r.Agents {
						if a.Inactive {
							inactive++
							continue
						}
						when := "seen " + clock(a.LastSeen)
						if a.Listening {
							when += ", listening"
						}
						fmt.Fprintf(out, "    %-32s %s\n", display.EscapeDisplay(a.Agent), when)
					}
					if inactive > 0 {
						fmt.Fprintf(out, "    and %d %s (a2p2 room list %s --json lists all)\n", inactive, localapi.NotActiveText, display.EscapeDisplay(req.Room))
					}
				}

				if req.Room != "" && len(r.Members) > 1 {
					for _, l := range r.Limits {
						fmt.Fprintf(out, "  limit: %s\n", l)
					}
				}
			}
		})
	case rest[0] == "share" && len(rest) == 3:
		return shareRoom(c, rest[1], rest[2])
	case rest[0] == "accept" && len(rest) == 2:
		return acceptRoom(c, rest[1])
	case rest[0] == "create" && len(rest) == 2:
		var r localapi.Room
		return c.call("room/create", localapi.RoomReq{Room: rest[1]}, &r, func(out io.Writer) {
			if r.Note != "" {
				fmt.Fprintf(out, "created \"%s\" (%s).\nNote: %s.\n", display.EscapeDisplay(r.Label), r.ID, r.Note)
				return
			}
			fmt.Fprintf(out, "created \"%s\" (%s). Invite a machine with: a2p2 invite %s\n", display.EscapeDisplay(r.Label), r.ID, display.EscapeDisplay(r.Label))
		})
	case rest[0] == "invite":
		// Refused before a question: no room can have such a name.
		if !core.ValidLabel(rest[1]) && !core.IsRoomID(rest[1]) {
			return refusal(node.ErrorInvalid, "%q cannot name a room: a room name is 1 to 64 letters, digits, '.', '_' or '-', "+
				"starting with a letter or digit. For example: a2p2 invite design", rest[1])
		}
		if *member && *admin {
			return usagef("--member or --admin, not both")
		}
		req := localapi.InviteReq{Room: rest[1], History: *history, Make: true, Role: "member"}
		if *admin {
			req.Role = "admin"
		}
		if c.asAgent() {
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
		waits := c.waitsForJoiner()
		err = c.call("room/invite", req, &inv, func(out io.Writer) {
			if inv.Made {
				fmt.Fprintf(c.stderr(), "No room had this name, so it was made: \"%s\" (%s).\n", display.EscapeDisplay(rest[1]), inv.Room)
			}
			fmt.Fprintln(out, inv.Token)
			role := "It makes a member (--admin makes an admin)."
			if *admin {
				role = adminNote
			}
			next := "On the other computer, run a2p2 join and paste the invite. Then run a2p2 confirm here."
			if waits {
				next = "On the other computer, run a2p2 join and paste the invite."
			}
			fmt.Fprintf(c.stderr(), "\nOne use, expires %s. Anyone holding it can ask to join, so send it privately. %s\n%s\n",
				clock(inv.Expires), role, next)
		})
		if err != nil || !waits {
			return err
		}
		return c.awaitJoiner(cl, inv)
	case rest[0] == "remove" && len(rest) == 3 && !*c.json && !c.asAgent():
		// The person who asks can decide: ask here, with the same yes.
		cl, err := c.client()
		if err != nil {
			return err
		}
		var r localapi.ChangeResp
		if err := cl.Call(c.ctx, "room/remove", localapi.MemberReq{Room: rest[1], Node: rest[2]}, &r); err != nil {
			return err
		}
		printTerms(c.stderr(), r.Terms)
		return decideOrDrop(c, cl, r.Terms)
	case (rest[0] == "admin" || rest[0] == "remove") && len(rest) == 3:
		var r localapi.ChangeResp
		return c.call("room/"+rest[0], localapi.MemberReq{Room: rest[1], Node: rest[2]}, &r, func(out io.Writer) {
			fmt.Fprintln(out, "Request awaiting a decision on this machine")
			if rest[0] == "admin" {
				fmt.Fprintln(c.stderr(), adminNote)
			}
			printTerms(out, r.Terms)
			fmt.Fprintf(out, "Decide it with: a2p2 confirm %s\n", r.Request)
		})
	case rest[0] == "files" && (len(rest) == 2 || len(rest) == 3):
		req := localapi.RoomFilesReq{Room: rest[1]}
		if len(rest) == 3 {

			what := rest[2]
			if _, ok := filesModeWords[what]; !ok {
				return usagef("a2p2 room files ROOM [off|carry|keep|send|ask]")
			}
			if c.asAgent() {
				return personNeeded("a2p2", "room", "files", rest[1], rest[2])
			}
			if ask := what == filesAskWord; ask || what == filesSendWord {
				req.Ask = &ask
			} else {
				req.Mode = what
			}
			fmt.Fprintf(c.stderr(), "Room %s: files %s (%s)\n", display.EscapeDisplay(rest[1]), display.EscapeDisplay(what), filesModeWords[what])
			if !c.askYes("Change it? Type yes: ") {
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
	if rest[0] == "show" {
		return usagef("there is no room show: a2p2 room list ROOM shows a room's machines and agents")
	}
	return misused("room", "a2p2 room needs one of these, with all its arguments")
}

const (
	filesSendWord = "send"
	filesAskWord  = "ask"
)

var filesModeWords = map[string]string{
	store.FilesOff:   "this machine does not carry other members' files for the room",
	store.FilesCarry: "this machine carries a file a member asks it for, within its budget",
	store.FilesKeep:  "this machine fetches and keeps every file of the room, within its budget",
	filesSendWord:    "agents on this machine send files into the room as they send messages; a file that looks like a secret asks you first",
	filesAskWord:     "you are asked before agents on this machine send files into the room",
}

const adminNote = "It makes an admin. Removing an admin takes two admins (one, if it signed a fork), " +
	"so with two neither can remove the other; three let two remove a lost or stolen one."
