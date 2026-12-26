package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestAllowRemoteWithoutComputerLetsThePersonChooseByNumber(t *testing.T) {
	inShell(t, nil)
	d, other := sharedWith(t)
	_, shown, err := d.run(t, true, "1\nyes\n", "allow", "remote")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"  1  ", "     " + other + "\n", "its full id: " + other, "Type yes"} {
		if !strings.Contains(shown, w) {
			t.Errorf("shown without %q:\n%s", w, shown)
		}
	}
	if strings.Contains(shown, "allowed already") {
		t.Errorf("marked before it was allowed:\n%s", shown)
	}
	if gs, err := d.s.Grants().List(context.Background()); err != nil || len(gs) != 1 || gs[0].Who != other {
		t.Fatalf("given: %+v %v", gs, err)
	}
	if _, shown, _ = d.run(t, true, "\n", "allow", "remote"); !strings.Contains(shown, other+"  allowed already\n") {
		t.Errorf("not marked:\n%s", shown)
	}
}

func TestAllowRemoteChoiceTakesOnlyAListedNumber(t *testing.T) {
	inShell(t, nil)
	d, other := sharedWith(t)
	for _, answer := range []string{"", "\n", "0\nyes\n", "2\nyes\n", "here\nyes\n", other + "\nyes\n", "1\nno\n"} {
		if _, _, err := d.run(t, true, answer, "allow", "remote"); err == nil || !strings.Contains(err.Error(), "nothing allowed") {
			t.Errorf("answer %q: %v", answer, err)
		}
	}
	if _, shown, err := d.run(t, true, "1\nyes\n", "allow", "remote", "--json"); !errors.Is(err, errUsage) ||
		!strings.Contains(err.Error(), "--machine ID") || strings.Contains(shown, other) {
		t.Errorf("--json: %q %v", shown, err)
	}
	if gs, err := d.s.Grants().List(context.Background()); err != nil || len(gs) != 0 {
		t.Fatalf("given all the same: %+v %v", gs, err)
	}
}

func TestAllowRemoteWithNoOtherComputerSaysHowToConnectOne(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLI(t)
	_, _, err := d.run(t, true, "1\nyes\n", "allow", "remote")
	if err == nil || !strings.Contains(err.Error(), "a2p2 invite ROOM here, a2p2 join there") {
		t.Errorf("%v", err)
	}
}
