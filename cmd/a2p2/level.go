package main

import (
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

const levelUsage = "a2p2 level --as LABEL [--room R | --all-rooms] [addressed|all|none]: show or set subscription level without reading mail or marking anything seen"

func levelCmd(c *cmd, args []string) error {
	roomName := c.scopeFlag("room", "only this room (required when setting a level unless --all-rooms)")
	allRooms := c.fs.Bool("all-rooms", false, "change every room and the default for future rooms")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 1 {
		return usagef("%s", levelUsage)
	}
	var level string
	if c.fs.NArg() == 1 {
		level = c.fs.Arg(0)
		if !store.ValidLevel(level) {
			return flagError("level is all, addressed or none")
		}
	}
	if *allRooms && *roomName != "" {
		return flagError("use --room or --all-rooms, not both")
	}
	if *allRooms && level == "" {
		return flagError("--all-rooms requires a level (addressed, all or none); omit it to list every room")
	}
	if level != "" && *roomName == "" && !*allRooms {
		return flagError("setting level requires --room ROOM, or pass --all-rooms to change every room and the default for future rooms")
	}
	actor, err := c.registerActor("level", level != "")
	if err != nil {
		return err
	}
	if level != "" && *allRooms {
		if err := localapi.RequireFeatures(actor.Features, localapi.FeatureDefaultLevel); err != nil {
			return err
		}
	}
	var ls localapi.LevelResp
	return c.call("level", localapi.LevelReq{Agent: actor.ID, Room: *roomName, Level: level}, &ls, func(out io.Writer) {
		if level != "" {
			for _, l := range ls.Levels {
				fmt.Fprintf(out, "level %s in %s\n", l.Level, display.EscapeDisplay(l.RoomLabel))
			}
			if *allRooms {
				fmt.Fprintf(out, "default level for new rooms: %s\n", level)
			}
			return
		}
		for _, l := range ls.Levels {
			fmt.Fprintf(out, "%s\t%s\n", display.EscapeDisplay(l.RoomLabel), l.Level)
		}
		if ls.NewRooms != "" {
			fmt.Fprintf(out, "a new room starts at %s; a new label starts at addressed\n", ls.NewRooms)
		}
	})
}
