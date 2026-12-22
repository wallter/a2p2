package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

var errSeenNotAll = errors.New("some messages were not confirmed")

const seenUsage = "a2p2 seen [--as LABEL] ID[@VERSION]...: the ids that a2p2 inbox --peek showed you, as in the command it prints (in JSON key and version); an edited message needs its version, and only the version named is confirmed"

func seenCmd(c *cmd, args []string) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	entries, err := seenEntries(c.fs.Args())
	if err != nil {
		return err
	}
	me, err := c.who("seen", true)
	if err != nil {
		return err
	}
	var r localapi.SeenResp
	err = c.call("seen", localapi.SeenReq{Agent: me, Entries: entries}, &r, func(out io.Writer) {
		fmt.Fprint(out, seenText(r, entries))
	})
	if err != nil {
		return err
	}
	if len(r.Results) != len(entries) {
		return fmt.Errorf("the daemon answered %d results for %d entries, so nothing is known to be confirmed: restart the a2p2 daemon so that it runs the same version as this command", len(r.Results), len(entries))
	}
	for _, x := range r.Results {
		if !x.OK {
			return errSeenNotAll
		}
	}
	return nil
}

func seenEntries(args []string) ([]localapi.SeenEntry, error) {
	if len(args) == 0 {
		return nil, usagef("%s", seenUsage)
	}
	if len(args) > node.MaxInboxLimit {
		return nil, usagef("seen takes at most %d entries in one call", node.MaxInboxLimit)
	}
	entries := make([]localapi.SeenEntry, len(args))
	for i, a := range args {
		key, version, ok := strings.Cut(a, "@")
		if key == "" || ok && version == "" {
			return nil, usagef("%q is no ID or ID@VERSION as a2p2 inbox --peek prints them", display.EscapeDisplay(a))
		}
		entries[i] = localapi.SeenEntry{Key: key, Version: version}
	}
	return entries, nil
}

// seenText names each entry as the caller did.
func seenText(r localapi.SeenResp, asked []localapi.SeenEntry) string {
	var out []byte
	for i, x := range r.Results {
		key := x.Key
		if i < len(asked) {
			key = asked[i].Key
		}
		line := "confirmed " + display.EscapeDisplay(key)
		if !x.OK {
			line = "not confirmed " + display.EscapeDisplay(key) + ": " + seenReason(x.Reason)
		}
		out = append(out, line+"\n"...)
	}
	return string(out)
}

func seenReason(reason string) string {
	if reason == node.SeenVersionChanged {
		return "the message changed after it was shown; read it again with a2p2 inbox --peek"
	}
	return "a2p2 inbox has not shown that version to you; read it with a2p2 inbox --peek first"
}
