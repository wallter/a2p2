// status --agent: one agent of this machine, as whoami shows it.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func agentListening(c *cmd, target mailboxTarget) error {
	label := target.label

	var st struct {
		Agents []struct {
			ID        string `json:"id"`
			Label     string `json:"label"`
			Listening bool   `json:"listening"`
		} `json:"agents"`
		Listener *node.Listener `json:"listener"`
	}
	err := c.probeDaemon(func(ctx context.Context, cl *localapi.Client) error {
		return cl.Call(ctx, "status", localapi.StatusReq{LocalAgent: label}, &st)
	})
	if err != nil {
		return err
	}

	for _, a := range st.Agents {
		if a.Label != label {
			continue
		}

		if err := target.checkID(a.ID); err != nil {
			return err
		}
		if *c.json {
			return writeJSON(c.stdout(), struct {
				Agent     string         `json:"agent"`
				Listening bool           `json:"listening"`
				Listener  *node.Listener `json:"listener,omitempty"`
			}{a.ID, a.Listening, st.Listener})
		}
		state := "no open inbox wait"
		if a.Listening {
			state = "inbox wait open"
		}
		if st.Listener != nil {
			state = "listener: " + st.Listener.Text()
		}
		_, err := fmt.Fprintf(c.stdout(), "%s  %s\n", display.EscapeDisplay(a.ID), state)
		return err
	}
	return missingMailbox(label)
}

func missingMailbox(label string) error {
	return &localapi.Error{User: true, Code: node.ErrorNotRegistered,
		Msg: fmt.Sprintf("agent %s is not registered on this machine. Check the label and machine with whoami in the receiving session", label)}
}

func agentStatus(c *cmd, target mailboxTarget, all bool, out io.Writer) error {
	label := target.label
	cl, err := c.runningClient()
	if err != nil {
		return err
	}
	var view localapi.IdentityResp
	raw, err := cl.CallRaw(c.ctx, "identity", localapi.IdentityReq{Label: label}, &view)
	if err != nil {
		return agentStatusError(label, err)
	}
	if err := target.checkID(view.Agent); err != nil {
		return err
	}
	rooms, quiet, level := view.Rooms, 0, ""
	if !all {
		rooms, quiet, level = shownRooms(view.Rooms)
	}
	if *c.json {
		if quiet == 0 {
			_, err := out.Write(raw)
			return err
		}
		view.Rooms = rooms
		return writeJSON(out, struct {
			localapi.IdentityResp
			QuietRooms int `json:"quiet_rooms"`
		}{view, quiet})
	}
	w := bufio.NewWriter(out)
	fmt.Fprintf(w, "agent    %s\n", display.EscapeDisplay(view.Agent))
	if view.LastActive != "" {
		fmt.Fprintf(w, "active   %s\n", clock(view.LastActive))
	}
	if view.Version != "" && view.Version != version {
		fmt.Fprintf(w, "builds   daemon %s, CLI %s\n", display.EscapeDisplay(view.Version), display.EscapeDisplay(version))
	}
	if view.Listener != nil {
		fmt.Fprintf(w, "listener %s\n", view.Listener.Text())
	}
	scoped := view.HasMarkedWait()
	hook := view.Listening && view.Listener != nil && view.Listener.Kind == node.ListenHook
	for _, r := range rooms {
		wait := "no open a2p2 wait"
		switch {
		case r.Wait != "":
			wait = "a2p2 wait " + r.Wait
		case scoped:
			wait = "no a2p2 wait shown"
		case hook && r.SkipsNewMessages():
			wait = "does not wake"
		case hook:
			wait = "addressed mail wakes it"
		case view.Listening:
			wait = "wait scope unknown"
		}
		if r.UnreadWithFilteredWait() {
			wait += " (check --from and --first)"
		} else if scoped && r.Unread > 0 && r.Wait == "" {
			wait += " (check --room)"
		} else if r.SkipsNewMessages() {
			wait += " (new messages go to skipped)"
		}
		line := fmt.Sprintf("  %-20s level %-9s ", display.EscapeDisplay(r.Label), r.Level)
		if n := r.SplitUnread(); n != "" {
			line += n + "  "
		}
		line += wait
		if age := compactAge(r.OldestUnread); r.Unread > 0 && age != "" {
			line += "  oldest " + age
		}
		fmt.Fprintln(w, line)
	}
	if quiet > 0 {
		if level != "" {
			level = " at level " + level
		}
		fmt.Fprintf(w, "  %d quiet %s%s (--all lists them)\n", quiet, plural(quiet, "room"), level)
	}
	if view.Listening && view.Listener == nil {
		fmt.Fprintln(w, "An inbox wait is open. It may belong to another session.")
	}
	return w.Flush()
}

func agentStatusError(label string, err error) error {
	var e *localapi.Error
	if !errors.As(err, &e) {
		return probeError(err)
	}
	if e.Code == node.ErrorNotRegistered {
		return missingMailbox(label)
	}
	return err
}

// shownRooms leaves the quiet rooms out of an agent's list. level is what
// those left out are read at, if they agree.
func shownRooms(rooms []node.IdentityRoom) (shown []node.IdentityRoom, quiet int, level string) {
	shown = []node.IdentityRoom{}
	for _, r := range rooms {
		switch {
		case !r.Quiet:
			shown = append(shown, r)
			continue
		case quiet == 0:
			level = r.Level
		case level != r.Level:
			level = ""
		}
		quiet++
	}
	return shown, quiet, level
}
