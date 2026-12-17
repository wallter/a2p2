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

const (
	netApplyWait = 20 * time.Second
	netApplyLook = 200 * time.Millisecond
)

func netTerms(c *cmd, listen string) error {

	cfg, err := daemon.LoadConfig(c.home)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "This machine will listen on "+addressText(listen)+
		". Anyone who can reach this address can connect. Only room members can fetch room messages.")
	if len(cfg.Advertise) > 0 {

		fmt.Fprintln(os.Stderr, "It advertises the addresses set in config.json instead of the ones it detects: "+escapeAll(cfg.Advertise, ", ")+".")
	} else {
		fmt.Fprintln(os.Stderr, daemon.FamiliesText(listen))
	}
	fmt.Fprintln(os.Stderr, advertisedWarning)
	return nil
}

func needNet(c *cmd, cl *localapi.Client) error {
	var st localapi.Status
	if err := cl.Call(c.ctx, "status", localapi.StatusReq{}, &st); err != nil {
		return err
	}
	if st.Network.State != node.NetworkOff || asAgent() {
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
	if !askYes("Turn networking on? Type yes: ") {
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
