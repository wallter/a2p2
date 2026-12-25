package main

import (
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func leave(c *cmd, room string) error {
	if c.asAgent() {
		return personNeeded("a2p2", "room", "leave", room)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var st localapi.Status
	if err := cl.Call(c.ctx, "status", localapi.StatusReq{}, &st); err != nil {
		return err
	}
	var target string
	if q, ok, err := setAside(st, room); err != nil {
		return err
	} else if ok {

		target = q.ID
		fmt.Fprintln(c.stderr(), approvalText(fmt.Sprintf("Leave room %s (%s), set aside because its log does not load here? "+
			"Its messages and files on this machine are deleted. Joining again needs a new invite.",
			display.Isolate(display.EscapeDisplay(q.Label)), display.EscapeDisplay(q.ID)), "  "))
	} else {
		var rs localapi.RoomsResp
		if err := cl.Call(c.ctx, "room/list", localapi.RoomListReq{Room: room}, &rs); err != nil && localapi.RefusalOf(err).Code == node.ErrorNotFound {
			// Ask only about a join that waits.
			if !slices.ContainsFunc(st.Joining, func(j localapi.Joining) bool { return j.Failed == "" && (j.Room == room || j.RoomLabel == room) }) {
				return err
			}
			return cancelJoin(c, room)
		} else if err != nil {
			return err
		}
		if len(rs.Rooms) != 1 {
			return fmt.Errorf("room %s: the daemon listed %d rooms; name one by its id", display.EscapeDisplay(room), len(rs.Rooms))
		}
		r := rs.Rooms[0]
		if r.ID == st.Local {
			return errors.New("the local room cannot be left")
		}
		target = r.ID
		leaveWarning(c.stderr(), r, st.Node)
	}
	if !c.askYes("Leave it? Type yes: ") {
		return errors.New("nothing changed")
	}
	return c.call("room/leave", localapi.LeaveReq{Room: target}, &localapi.Empty{}, func(out io.Writer) {
		fmt.Fprintln(out, "left; its data is deleted here. Other members list this machine until an admin removes it.")
	})
}

func cancelJoin(c *cmd, room string) error {
	fmt.Fprintln(c.stderr(), approvalText(fmt.Sprintf("This machine does not hold a room %s. Cancel its join request, if one still waits for the admin? "+
		"Joining again needs a new invite.", display.Isolate(display.EscapeDisplay(room))), "  "))
	if !c.askYes("Cancel the join request? Type yes: ") {
		return errors.New("nothing changed")
	}
	return c.call("room/leave", localapi.LeaveReq{Room: room, Pending: true}, &localapi.Empty{}, func(out io.Writer) {
		fmt.Fprintln(out, "cancelled. The admin's machine is not told: if a person approves the request later, the room lists this machine until an admin removes it.")
	})
}

func setAside(st localapi.Status, name string) (localapi.Quarantined, bool, error) {
	qs := st.Quarantined
	for _, q := range qs {
		if q.ID == name {
			return q, true, nil
		}
	}
	var hit []localapi.Quarantined
	for _, q := range qs {
		if q.Label == name {
			hit = append(hit, q)
		}
	}
	live := slices.ContainsFunc(st.Rooms, func(r localapi.Room) bool { return r.Label == name })
	if len(hit) == 1 && !live {
		return hit[0], true, nil
	}
	if len(hit) > 0 {
		return localapi.Quarantined{}, false, fmt.Errorf("several rooms are labelled %s, one of them set aside: name one by its id", display.EscapeDisplay(name))
	}
	return localapi.Quarantined{}, false, nil
}

func leaveWarning(w io.Writer, r localapi.Room, self string) {
	fmt.Fprintln(w, approvalText(fmt.Sprintf("Leave room %s (%s)? Its messages and files on this machine are deleted. Joining again needs a new invite.",
		display.Isolate(display.EscapeDisplay(r.Label)), display.EscapeDisplay(r.ID)), "  "))
	switch {
	case len(r.Members) <= 1:
		fmt.Fprintln(w, "This machine is the room's only member: its messages are lost for good.")
	case len(r.Admins) == 1 && slices.Contains(r.Admins, self):
		fmt.Fprintln(w, "This machine is the room's only admin. After it leaves, nobody can add or remove members, "+
			"and nobody can invite this machine back. Make another member an admin first with a2p2 room admin.")
	}
}
