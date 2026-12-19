package main

import (
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

const levelUsage = "a2p2 level --as LABEL [--room R] [addressed|all|none]: show or set subscription level without reading mail or marking anything seen"

func levelCmd(c *cmd, args []string) error {
	roomName := c.scopeFlag("room", "only this room (default: every room)")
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
	actor, err := c.registerActor("level", level != "")
	if err != nil {
		return err
	}
	if level != "" && *roomName == "" {
		if err := localapi.RequireFeatures(actor.Features, localapi.FeatureDefaultLevel); err != nil {
			return err
		}
	}
	var ls localapi.LevelResp
	return c.call("level", localapi.LevelReq{Agent: actor.ID, Room: *roomName, Level: level}, &ls, func(out io.Writer) {
		for _, l := range ls.Levels {
			fmt.Fprintf(out, "%s\t%s\n", display.EscapeDisplay(l.RoomLabel), l.Level)
		}
	})
}
