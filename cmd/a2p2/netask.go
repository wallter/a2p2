package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const (
	netApplyWait = 20 * time.Second
	netApplyLook = 200 * time.Millisecond
)

func netTerms(c *cmd, listen string) error {

	cfg, err := daemon.LoadConfig(c.home)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.stderr(), "This machine will listen on "+addressText(listen)+
		". Anyone who can reach this address can connect. Only room members can fetch room messages.")
	if len(cfg.Advertise) > 0 {

		fmt.Fprintln(c.stderr(), "It advertises the addresses set in config.json instead of the ones it detects: "+escapeAll(cfg.Advertise, ", ")+".")
	} else {
		fmt.Fprintln(c.stderr(), daemon.FamiliesText(listen))
	}
	fmt.Fprintln(c.stderr(), advertisedWarning)
	return nil
}

func needNet(c *cmd, cl *localapi.Client) error {
	var st localapi.Status
	if err := cl.Call(c.ctx, "status", localapi.StatusReq{}, &st); err != nil {
		return err
	}
	if st.Network.State != node.NetworkOff || c.asAgent() {
		return nil
	}
	if err := daemon.CheckHome(c.home); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Fprintln(c.stderr(), "Networking is off, and this needs it.")
	if err := netTerms(c, daemon.DefaultListen); err != nil {
		return err
	}
	fmt.Fprintln(c.stderr(), "Other choice: stop here and run a2p2 net on HOST:PORT to choose the address. To undo: a2p2 net off.")
	if !c.askYes("Turn networking on? Type yes: ") {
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
	printNetwork(c.stderr(), st)
	return nil
}

func netWait(c *cmd, cl *localapi.Client, res localapi.NetResp) (localapi.Status, error) {
	deadline := time.Now().Add(netApplyWait)
	for time.Now().Before(deadline) {
		if c.ctx.Err() != nil {
			return localapi.Status{}, c.ctx.Err()
		}
		callUntil := time.Now().Add(stopCallTimeout)
		if deadline.Before(callUntil) {
			callUntil = deadline
		}
		callCtx, cancel := context.WithDeadline(c.ctx, callUntil)
		var st localapi.Status
		err := cl.Call(callCtx, "status", localapi.StatusReq{}, &st)
		cancel()
		if err == nil && st.Network.Request == res.Request && st.Network.Reason != "being applied" {
			return st, nil
		}
		if !sleepCtx(c.ctx, netApplyLook) {
			return localapi.Status{}, c.ctx.Err()
		}
	}
	return localapi.Status{}, errors.New("the decision is recorded; the daemon has not applied it yet. Run a2p2 status to check")
}
