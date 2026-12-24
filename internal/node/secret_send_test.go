package node_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func secretRefused(err error) bool {
	var ue *node.UserError
	return errors.As(err, &ue) && ue.CodeOf() == node.ErrorSecretInPlaintext && strings.Contains(ue.Msg, "allow-secret")
}

func TestASendWhoseTextHoldsAKeyIsRefusedUnlessAllowed(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	me, err := p.Far.S.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	leak := "here you go ghp_" + strings.Repeat("a1B2", 9)
	_, err = p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: leak, ClientRef: "k"})
	if !secretRefused(err) || strings.Contains(err.Error(), "ghp_") {
		t.Fatalf("send of a key: %v", err)
	}
	_, err = p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: "pick", Choices: []string{leak, "no"}})
	if !secretRefused(err) || strings.Contains(err.Error(), "ghp_") {
		t.Fatalf("send of a key in a choice: %v", err)
	}
	_, err = p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: leak, Files: []string{"/nonexistent/x"}})
	if !secretRefused(err) {
		t.Fatalf("send with files and a key: %v", err)
	}
	if _, err := p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: "different", ClientRef: "k"}); err != nil {
		t.Fatalf("the refused send left a client ref behind: %v", err)
	}
	if _, err := p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: leak, AllowSecret: true}); err != nil {
		t.Fatalf("send with AllowSecret: %v", err)
	}
}

func TestAReplaceWhoseTextHoldsAKeyIsRefusedAndTheOriginalStays(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	me, err := p.Far.S.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	first, err := p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: "the first text"})
	if err != nil {
		t.Fatal(err)
	}
	leak := "AKIA" + strings.Repeat("Q7", 8)
	_, err = p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Replaces: first.ID, Text: leak})
	if !secretRefused(err) {
		t.Fatalf("replace with a key: %v", err)
	}
	thread, err := p.Far.S.Thread(ctx, me.ID, first.ID, "")
	if err != nil || len(thread) == 0 || thread[0].Text != "the first text" {
		t.Fatalf("original after refused replace: %+v, %v", thread, err)
	}
	if _, err := p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Replaces: first.ID, Text: leak, AllowSecret: true}); err != nil {
		t.Fatalf("replace with AllowSecret: %v", err)
	}
}
