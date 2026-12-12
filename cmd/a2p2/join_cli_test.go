package main

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// A join left waiting says how to see the outcome: room list, and
// running the join again; a refusal says what was refused.
func TestJoinPendingTextSaysHowToSeeTheOutcome(t *testing.T) {
	got := joinTokenOutcomeText(localapi.AcceptResp{State: "accepted"})
	if !strings.Contains(got, "`a2p2 room list` shows the room once it is approved") ||
		!strings.Contains(got, "run this join again, without --no-wait, to wait here") {
		t.Errorf("the token join's text: %q", got)
	}
	if got := joinTokenOutcomeText(localapi.AcceptResp{State: "refused", Reason: "declined"}); got != "refused: declined" {
		t.Errorf("a refusal: %q", got)
	}
}
