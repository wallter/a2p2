package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

func TestATextOverTheLimitExitsWithItsOwnCodeAndSaysTheSizes(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	fits := strings.Repeat("x", core.MaxBodyBytes-(core.EncodedBodySize("x", nil)-1))
	if core.EncodedBodySize(fits, nil) != core.MaxBodyBytes {
		t.Fatalf("the largest text that fits is %d bytes encoded", core.EncodedBodySize(fits, nil))
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", fits); err != nil {
		t.Fatalf("the largest text whose encoded body fits: %v", err)
	}
	_, _, err := d.run(t, false, "", "send", "--as", "alice", fits+"x")
	if exitCode(err) != exitTooLong {
		t.Fatalf("one byte more: exit %d for %v", exitCode(err), err)
	}
	for _, want := range []string{"16385 bytes", "16384 byte limit", "--file PATH"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %q", want, err)
		}
	}
	quotes := strings.Repeat(`"`, core.MaxBodyBytes/2)
	if len(quotes) >= core.MaxBodyBytes {
		t.Fatal("the quotes are not short enough to prove escaping")
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", quotes); exitCode(err) != exitTooLong || !strings.Contains(err.Error(), "once encoded") {
		t.Fatalf("escaping pushes %d raw bytes over the limit: exit %d, %v", len(quotes), exitCode(err), err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--choice", strings.Repeat("c", 200), fits[:len(fits)-100]); exitCode(err) != exitTooLong {
		t.Fatalf("choices push the body over: %v", err)
	}
}

func TestExitCodesTellARefusalFromAServerFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		want int
	}{
		{nil, 0},
		{mailwait.ErrRanOut, 3},
		{usagef("x"), 2},
		{&localapi.Error{User: true, Code: node.ErrorInvalid}, 2},
		{&localapi.Error{User: true, Code: node.ErrorTooLarge, Msg: "the recipient list does not fit"}, 2},
		{&tooLongError{size: 1}, exitTooLong},
		{&localapi.Error{Code: node.ErrorUnavailable, Retryable: true}, 2},
		{&localapi.Error{Code: node.ErrorNotFound, Msg: "wait report is no longer current"}, 2},
		{&localapi.Error{Code: node.ErrorInternal, Msg: "internal error: sql: Rows are closed"}, 1},
		{errors.New("no daemon listening"), 1},
	} {
		if got := exitCode(tc.err); got != tc.want {
			t.Errorf("%v: exit %d, want %d", tc.err, got, tc.want)
		}
	}
}

func TestARefusalExitsOneAndWrongUsageTwo(t *testing.T) {
	t.Parallel()
	refused := &localapi.Error{User: true, Code: node.ErrorNotFound, Msg: "no room"}
	for _, tc := range []struct {
		err  error
		want int
	}{
		{refused, 1},
		{&localapi.Error{Code: node.ErrorUnavailable, Retryable: true}, 1},
		{&localapi.Error{User: true, Code: node.ErrorInvalid}, 2},
		{usagef("x"), 2},
		{waitFailed{refused}, 2},
		{mailwait.ErrRanOut, 3},
	} {
		if got := exitStatus(tc.err); got != tc.want {
			t.Errorf("%v: exit %d, want %d", tc.err, got, tc.want)
		}
	}
}
