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
	registration, err := c.registerActor("seen", true)
	if err != nil {
		return err
	}
	me := registration.ID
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
		if !x.OK && x.Reason != node.SeenAlready {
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
		switch {
		case x.Reason == node.SeenAlready:
			line = "already seen " + display.EscapeDisplay(key)
		case !x.OK:
			line = "not confirmed " + display.EscapeDisplay(key) + ": " + seenReason(x)
		}
		out = append(out, line+"\n"...)
	}
	return string(out)
}

func seenReason(x localapi.SeenResult) string {
	switch x.Reason {
	case node.SeenVersionChanged:
		return "the message changed after it was shown; read it again with a2p2 inbox --peek"
	case node.SeenCut:
		return "you have only the start of its text, or its list of files was not here; read it again with a2p2 inbox --thread " + node.ShortID(x.Key)
	case node.SeenWaits:
		return "it is a question, and stays open until you answer it with a2p2 reply " + node.ShortID(x.Key) + " TEXT or put it away with a2p2 ack " + node.ShortID(x.Key)
	case node.SeenAmbiguous:
		return "several start like this; give the full one: " + escapeAll(x.Full, ", ")
	}
	return "a2p2 inbox has not shown that version to you; read it with a2p2 inbox --peek first"
}

// peekHint is the command that confirms what a peek showed: short ids, each
// with a short version only when the text is not the message's first.
func peekHint(es []localapi.Entry, me string) string {
	var args []string
	for _, e := range es {
		if strings.HasPrefix(e.Key, "q_") || e.TextCut > 0 {
			continue
		}
		short := node.ShortKey
		if e.IDsFull {
			short = func(id string) string { return id }
		}
		arg := short(e.Key)
		if e.Version != "" && e.Version != e.Key {
			arg += "@" + short(e.Version)
		}
		args = append(args, arg)
	}
	if len(args) == 0 {
		return ""
	}
	return "peeked, nothing marked seen. After you have shown them, confirm with: a2p2 seen " + actorFlag(me) + " " + strings.Join(args, " ")
}
