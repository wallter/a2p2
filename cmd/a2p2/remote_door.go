// The door for a phone, from the command line: a2p2 remote door and a2p2 allow device.
package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func doorCmd(c *cmd, set, origin, owner string) error {
	req := localapi.DoorReq{Set: set, Origin: origin, Owner: owner}
	switch {
	case set == "" && origin == "" && owner == "", set == node.NetworkOff && origin == "" && owner == "":
	case set == node.NetworkOn && origin != "":
	case set == node.NetworkOn:
		return misused("remote door", "a2p2 remote door on needs --origin https://NAME")
	case set == "" || set == node.NetworkOff:
		return misused("remote door", "--origin and --owner go with a2p2 remote door on")
	default:
		return misused("remote door", "there is no a2p2 remote door %s", set)
	}
	if set != "" {
		if err := c.personAtTerminal("remote door " + set); err != nil {
			return err
		}
	}
	if set == node.NetworkOn {
		d, err := grants.CheckDoor(origin, owner)
		if err != nil {
			return err
		}
		fmt.Fprintln(c.stderr(), doorTerms(d))
		if !c.askYes("Open it? Type yes: ") {
			return errors.New("nothing changed")
		}
	}
	var st localapi.DoorResp
	return c.call("remote/door", req, &st, func(out io.Writer) {
		printDoor(out, st)
		if set == node.NetworkOn {
			fmt.Fprint(out, doorSteps(st))
		}
	})
}

// doorTerms says what opens, before the yes.
func doorTerms(d grants.Door) string {
	who := "Whoever can reach " + d.Origin
	if d.Owner != "" {
		who = "Whoever reaches " + d.Origin + " with the login " + d.Owner
	}
	return "The door lets a phone or tablet use the page of this computer at " + d.Origin + ".\n" +
		"It listens on this computer only: what brings HTTPS there, such as Tailscale Serve, you set up yourself.\n" +
		who + " sees a page that shows a code, and nothing else. A device gets in when you type its code\n" +
		"here: a2p2 allow device. It can then read and write here and on each computer that allows this one, so open the door\n" +
		"on the computer you trust most, not on one that runs bots."
}

func printDoor(out io.Writer, st localapi.DoorResp) {
	switch {
	case !st.On:
		fmt.Fprintln(out, "The door is off: no phone can use the page of this computer.")
		if st.Devices > 0 {
			fmt.Fprintf(out, "%d device(s) can use it again when it is on; a2p2 allow list shows them, a2p2 allow stop ends them.\n", st.Devices)
		}
		return
	case st.Fault != "":
		fmt.Fprintf(out, "The door is on and not open: %s. It is tried again twice a minute.\n", doorFault(st.Listen, st.Fault))
	default:
		fmt.Fprintf(out, "The door is open: %s, by way of http://%s here.\n", st.Origin, st.Listen)
	}
	if st.Owner != "" {
		fmt.Fprintf(out, "Only the login %s gets as far as the code.\n", st.Owner)
	}
	fmt.Fprintf(out, "Devices signed in: %d (a2p2 allow list).\n", st.Devices)
	if st.Refused != "" {
		fmt.Fprintf(out, "Last refused, %s: %s.\n", clock(st.RefusedAt), display.EscapeDisplay(st.Refused))
	}
}

func doorFault(listen, fault string) string {
	return "it cannot listen on " + listen + " (" + display.EscapeDisplay(fault) + ")"
}

// doorLine is the line of status for a door that is on.
func doorLine(d localapi.StatusDoor) string {
	line := fmt.Sprintf("for phones: %s, %d %s signed in", d.Origin, d.Devices, plural(d.Devices, "device"))
	if d.Fault != "" {
		line += "; not open: " + doorFault(d.Listen, d.Fault)
	}
	return line
}

func doorCheck(d localapi.StatusDoor) harness.Check {
	return harness.Check{Name: "door for phones", OK: true, Info: "warning: on, but not open: " + doorFault(d.Listen, d.Fault),
		Fix: "stop the program that has the port; a2p2 tries again twice a minute. Or run a2p2 remote door on again, " +
			"with the same --origin and --owner: it takes a free port and prints what to run then"}
}

// doorSteps says what is left to do. a2p2 runs none of it.
func doorSteps(st localapi.DoorResp) string {
	host := strings.TrimPrefix(st.Origin, "https://")
	name, port, _ := strings.Cut(host, ":")
	if port == "" {
		port = "443"
	}
	way := "1. Have the proxy for " + name + " on this computer pass HTTPS on to http://" + st.Listen + ", with the Host unchanged.\n"
	if strings.HasSuffix(name, ".ts.net") {
		way = "1. Run this once, in your own terminal; a2p2 changes nothing in Tailscale:\n" +
			"     tailscale serve --bg --https=" + port + " http://" + st.Listen + "\n" +
			"   (to undo it: tailscale serve --https=" + port + " off). The name of the computer then stands in the public list of certificates.\n"
	}
	return "\nWhat is left:\n" + way +
		"2. Open " + st.Origin + " on the phone. It shows a code.\n" +
		"3. Type the code here: a2p2 allow device\n"
}

func allowDevice(c *cmd, req localapi.AllowRemoteReq) error {
	req.Code = c.ask("The code that the device shows: ")
	if strings.TrimSpace(req.Code) == "" {
		return errors.New("no code: nothing allowed")
	}
	return allowRemote(c, req)
}
