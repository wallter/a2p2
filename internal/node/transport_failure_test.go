package node

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestTransportFailureIsFalseForRefusalsAndPullErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nothing", nil, false},
		{"a refused connection", errUnreachable, true},
		{"a timeout marked at the dial", AsTransport(context.DeadlineExceeded), true},
		{"a wrapped refused connection", fmt.Errorf("dial: %w", errUnreachable), true},
		{"a wrong key or failed handshake", AsTransport(errors.New("peer: expected node abc, server is def")), true},
		{"no usable address after refusals", errors.New("peer: no usable address"), false},
		{"a malformed 200 body", errors.New("pull: bad json"), false},
		{"a refused address stays refused when marked", AsTransport(ErrAddrRefused), false},
		{"the dial budget stays the budget when marked", AsTransport(ErrDialBudget), false},
		{"a 403", pullErr(403, CodeNotMember, ""), false},
		{"a 413", pullErr(413, CodeTooLarge, ""), false},
		{"a 429", pullErr(429, CodeRateLimited, ""), false},
		{"a 503", pullErr(503, CodeUnavailable, ""), false},
		{"a 500", pullErr(500, CodeUnavailable, ""), false},
		{"an address this machine refuses to dial", ErrAddrRefused, false},
		{"the budget for unverified addresses", fmt.Errorf("x: %w", ErrDialBudget), false},
		{"a room not held", ErrNoRoom, false},
		{"a peer that is not a member", ErrPeerNotMember, false},
		{"a stale generation", ErrStaleGeneration, false},
		{"a stopped wait", ErrWaitStopped, false},
		{"a refusal joined to a transport error", errors.Join(errUnreachable, pullErr(429, CodeRateLimited, "")), false},
	}
	for _, c := range cases {
		if got := TransportFailure(c.err); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOnlyATransportFailureMarksThePeerStateAsTransport(t *testing.T) {
	t.Parallel()
	s := NewScheduler(&Exchange{}, SchedOpts{})
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"unreachable":       {errUnreachable, true},
		"a 429":             {pullErr(429, CodeRateLimited, ""), false},
		"a 503":             {pullErr(503, CodeUnavailable, ""), false},
		"a 403":             {pullErr(403, CodeNotMember, ""), false},
		"a refused address": {ErrAddrRefused, false},
	} {
		s.failed("r", name, c.err)
		if got := s.peers[[2]string{"r", name}].transport; got != c.want {
			t.Errorf("%s: transport %v, want %v", name, got, c.want)
		}
	}
}
