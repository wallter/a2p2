package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/store"
)

// joinShortH serves the join exchange and short codes of a join server
// on the pinned listener (peer.Handler, peer.ShortHandler).
type joinShortH struct{ *node.JoinServer }

func (joinShortH) Serve(context.Context, string, *node.PullRequest) (*node.PullResponse, error) {
	return nil, &node.PullError{Status: http.StatusForbidden, Code: node.CodeNotMember}
}

// netDaemonForCLI is daemonForCLI with networking on: a pinned listener
// on loopback, and a joiner. intro, if set, is the introducer.
func netDaemonForCLI(t *testing.T, seed byte, name string, intro func(*node.Joiner)) (*daemonForCLI, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	key := derive(append([]byte{seed}, make([]byte, 31)...))
	m := node.NewMachine(st, key, node.MachineOpts{})
	rooms, err := node.OpenRooms(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	id := &peer.Identity{Key: key}
	js := node.NewJoinServer(rooms)
	js.SetName(name)
	sctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { _ = peer.Serve(sctx, ln, id, joinShortH{js}); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	j := node.NewJoiner(rooms, peer.NewJoinClient(id), node.JoinerOpts{Name: name, Addrs: []string{addr}})
	if intro != nil {
		intro(j)
	}
	s, err := node.OpenSurface(ctx, m, rooms, node.SurfaceOpts{Name: name, Joiner: j, Book: node.NewAddrBook(),
		Addrs: func() []string { return []string{addr} }, Network: node.Network{State: node.NetworkOn, Listen: addr}})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: localapi.Handler(s, localapi.Info{Version: "t"})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return &daemonForCLI{s: s, rooms: rooms, cl: localapi.NewClient(filepath.Join(dir, "s"))}, addr
}

// What the inviter sees is exactly the text of DESIGN 7 with its code,
// and --cancel kills the code at once.
//
// Requirements: T3; D83
func TestInviteShortPrintsTheCodeTextAndCancelKillsIt(t *testing.T) {
	a, _ := netDaemonForCLI(t, 7, "hub", nil)
	if _, err := a.s.CreateRoom(context.Background(), "field"); err != nil {
		t.Fatal(err)
	}
	out, _, err := a.run(t, false, "", "invite", "field", "--short")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`^Code for one person, valid 10 minutes:   ([0-9A-Z]{3}-[0-9A-Z]{3})\n`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("inviter text: %q", out)
	}
	code := m[1]
	want := "Code for one person, valid 10 minutes:   " + code + "\n" +
		"They run:   a2p2 join " + code + "\n" +
		"Their machine must already know this one (installed with it, or already in a room with it).\n" +
		"To stop it: a2p2 invite --cancel " + code + "\n"
	if out != want {
		t.Fatalf("inviter text:\n%s\nwant:\n%s", out, want)
	}
	if strings.Contains(out, "a2p2:") {
		t.Fatal("the long invite was printed")
	}
	out, _, err = a.run(t, false, "", "invite", "--cancel", code)
	if err != nil || out != "Cancelled "+code+": the code and its invite no longer work.\n" {
		t.Fatalf("cancel: %q %v", out, err)
	}
	if _, _, err := a.run(t, false, "", "invite", "--cancel", "AAA-AAA"); err == nil {
		t.Fatal("cancelling a code never issued went through")
	}
	if _, _, err := a.run(t, false, "", "invite", "field", "--cancel", code); err == nil {
		t.Fatal("--cancel with a room was accepted")
	}
	// room invite is gone (S8): the refusal names a2p2 invite.
	if _, _, err := a.run(t, false, "", "room", "invite", "field"); !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "a2p2 invite ROOM") {
		t.Fatalf("room invite: %v", err)
	}
}

// The joiner types the code at a terminal; the CLI resolves it at the
// introducer, shows the room in the words of DESIGN 7, asks, accepts and
// waits; it never prints the long invite. The admin's request says which
// code it came through. Without a terminal nothing is sent.
//
// Requirements: T3, P3; D83
func TestJoinWithAShortCodeShowsTheRoomAsksAndNeverPrintsTheInvite(t *testing.T) {
	a, aAddr := netDaemonForCLI(t, 7, "hub", nil)
	aNode := derive(append([]byte{7}, make([]byte, 31)...)).NodeID()
	b, _ := netDaemonForCLI(t, 8, "laptop", func(j *node.Joiner) { j.SetIntroducer(aNode, []string{aAddr}) })
	ctx := context.Background()
	if _, err := a.s.CreateRoom(ctx, "field"); err != nil {
		t.Fatal(err)
	}
	inv, err := a.s.InviteShort(ctx, "field", node.RoleMember, false)
	if err != nil {
		t.Fatal(err)
	}
	code := core.FormatShortCode(inv.Code)

	if _, _, err := b.run(t, false, "yes\n", "join", code); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("without a terminal: %v", err)
	}
	// The admin's person, meanwhile: the request names its code; approve.
	approved := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			var qs localapi.RequestsResp
			if err := a.cl.Call(ctx, "requests", localapi.Empty{}, &qs); err == nil && len(qs.Requests) == 1 {
				var listed bytes.Buffer
				printTerms(&listed, qs.Requests[0])
				if !strings.Contains(listed.String(), "  via short code "+code+"\n") {
					approved <- fmt.Errorf("the request does not name its code:\n%s", listed.String())
					return
				}
				var cf localapi.ConfirmResp
				approved <- a.cl.Call(ctx, "confirm", localapi.ConfirmReq{ID: qs.Requests[0].ID, Text: qs.Requests[0].Text, Approve: true}, &cf)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		approved <- errors.New("no request reached the admin")
	}()
	out, serr, err := b.run(t, true, "yes\n", "join", strings.ToLower(code))
	if err != nil {
		t.Fatalf("join: %v\n%s", err, serr)
	}
	if err := <-approved; err != nil {
		t.Fatal(err)
	}
	until := inv.Expires.Local().Format("15:04")
	wantErr := "Room \"field\" from hub (" + short(aNode) + "): join as a member, " +
		"without earlier history; until " + until + ".\nJoin? Type yes: Waiting for approval... "
	if serr != wantErr {
		t.Fatalf("joiner text:\n%q\nwant:\n%q", serr, wantErr)
	}
	if out != "joined field.\n" {
		t.Fatalf("outcome: %q", out)
	}
	if strings.Contains(out+serr, inv.Token) || strings.Contains(out+serr, "a2p2:") {
		t.Fatal("the long invite was printed")
	}
}

// joinOutcomeText ends the joiner's "Waiting for approval... " line.
func TestJoinShortOutcomeTexts(t *testing.T) {
	for o, want := range map[localapi.AcceptResp]string{
		{State: "signed", Room: "r_1"}: "joined field.",
		{State: "signed", Room: "r_1", Role: "admin", Note: "the log made this machine an admin"}: "joined field as admin. the log made this machine an admin",
		{State: "refused", Reason: "declined"}:                                                    "refused: declined",
		{State: "accepted"}:                                                                       "Accepted here. Waiting for the admin's approval; the daemon keeps checking. `a2p2 room list` shows the room once it is approved. The code cannot be used again: ask for a new one if this is refused.",
	} {
		if got := joinOutcomeText(o, "field"); got != want {
			t.Errorf("%+v: %q, want %q", o, got, want)
		}
	}
}

// A join left waiting says how to see the outcome: room list, and for an
// invite token, running the join again; a short code cannot be run again,
// so its text does not say so.
func TestJoinPendingTextsSayHowToSeeTheOutcome(t *testing.T) {
	got := joinTokenOutcomeText(localapi.AcceptResp{State: "accepted"})
	if !strings.Contains(got, "`a2p2 room list` shows the room once it is approved") ||
		!strings.Contains(got, "run this join again, without --no-wait, to wait here") {
		t.Errorf("the token join's text: %q", got)
	}
	if got := joinTokenOutcomeText(localapi.AcceptResp{State: "refused", Reason: "declined"}); got != "refused: declined" {
		t.Errorf("a refusal: %q", got)
	}
	if !strings.Contains(joinShortPendingText, "`a2p2 room list`") || strings.Contains(joinShortPendingText, "run this join again") {
		t.Errorf("the short join's text: %q", joinShortPendingText)
	}
}
