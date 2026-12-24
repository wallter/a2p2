package main

import (
	"regexp"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// What send and reply take as their text, and what they refuse as a mistake: a
// text with a lost flag or room name in it would reach its readers.

var looksLikeFlag = regexp.MustCompile(`^(?:-m|--[a-z][a-z-]*(?:=.*)?)$`)

// parseWithText parses the flags of a command whose last arguments are its
// text. A dash within the text is fine, as in "use -x", but not an argument
// that looks like a flag the command does not have.
func (c *cmd) parseWithText(args []string) error {
	ordered, unknown := reorder(c.fs, args, func(a string, first bool) bool { return !first && !looksLikeFlag.MatchString(a) })
	if unknown != "" {
		name, _, _ := strings.Cut(strings.TrimLeft(unknown, "-"), "=")
		line := flagLine(c.helpName(), "flag provided but not defined: -"+name)
		if !strings.Contains(line, textIsAnArgument) {
			line += "; put -- before text that starts with a dash"
		}
		return flagError(line)
	}
	if err := c.fs.Parse(ordered); err != nil {
		return errUsage
	}
	return nil
}

// checkRoomWord refuses a text of several arguments whose first is a room: the
// room was meant to be given with --room.
func (c *cmd) checkRoomWord(words []string) error {
	if len(words) < 2 || words[0] == node.LocalLabel || words[0] == "" {
		return nil
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var found localapi.RoomsResp
	if err := cl.Call(c.ctx, "room/list", localapi.RoomListReq{Room: words[0]}, &found); err != nil || len(found.Rooms) == 0 {
		return nil
	}
	room := display.EscapeDisplay(words[0])
	return flagError(`"` + room + `" is a room. Did you mean --room ` + room + `? Nothing was sent. If it begins your text, put the whole text in quotes`)
}
