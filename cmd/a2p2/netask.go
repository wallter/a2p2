package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// netApplyWait bounds the wait for the daemon to apply a networking
// decision; netApplyLook is the time between two looks at it.
const (
	netApplyWait = 20 * time.Second
	netApplyLook = 200 * time.Millisecond
)

// netTerms prints what turning networking on at listen means, as a2p2 net
// on, invite and join say it before they ask.
func netTerms(c *cmd, listen string) error {
	// config.json's advertise replaces the detected addresses
	cfg, err := daemon.LoadConfig(c.home)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "This machine will listen on "+addressText(listen)+
		". Anyone who can reach this address can connect. Only room members can fetch room messages.")
	if len(cfg.Advertise) > 0 {
		// The daemon gives these instead of the addresses it detects
		// (less any the listener cannot serve, which status names), so
		// the detected ones FamiliesText lists would be wrong here.
		fmt.Fprintln(os.Stderr, "It advertises the addresses set in config.json instead of the ones it detects: "+escapeAll(cfg.Advertise, ", ")+".")
	} else {
		fmt.Fprintln(os.Stderr, daemon.FamiliesText(listen))
	}
	fmt.Fprintln(os.Stderr, advertisedWarning)
	return nil
}

// needNet makes sure a person has turned networking on before an invite or
// a join: while it is off it shows the terms of a2p2 net on and asks for the
// same yes, at a terminal only. Away from one it changes nothing, and the
// daemon refuses what follows with the reason. Outbound-only is a person's
// choice and is left alone.
func needNet(c *cmd, cl *localapi.Client) error {
	var st localapi.Status
	if err := cl.Call(c.ctx, "status", localapi.StatusReq{}, &st); err != nil {
		return err
	}
	if st.Network.State != node.NetworkOff || !terminal() {
		return nil
	}
	if err := daemon.CheckHome(c.home); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Fprintln(os.Stderr, "Networking is off, and this needs it.")
	if err := netTerms(c, daemon.DefaultListen); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Other choices: a2p2 help net. To undo: a2p2 net off.")
	if ask("Turn networking on? Type yes: ") != "yes" {
		return errors.New("nothing changed")
	}
	var res localapi.NetResp
	if err := cl.Call(c.ctx, "net", localapi.NetReq{State: node.NetworkOn, Listen: daemon.DefaultListen}, &res); err != nil {
		return err
	}
	st, err := netWait(c, cl, res)
	if err != nil {
		return err
	}
	printNetwork(os.Stderr, st)
	return nil
}

// netWait waits until the daemon has applied the decision res.
func netWait(c *cmd, cl *localapi.Client, res localapi.NetResp) (localapi.Status, error) {
	for deadline := time.Now().Add(netApplyWait); time.Now().Before(deadline); time.Sleep(netApplyLook) {
		var st localapi.Status
		if cl.Call(c.ctx, "status", localapi.StatusReq{}, &st) == nil && st.Network.Request == res.Request &&
			st.Network.Reason != "being applied" {
			return st, nil
		}
	}
	return localapi.Status{}, errors.New("the decision is recorded; the daemon has not applied it yet. Run a2p2 status to check")
}
