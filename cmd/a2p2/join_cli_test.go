package main

import (
	"context"
	"io"
	"os"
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

// [D109] a2p2 join takes a paste that lost the a2p2: head when the rest
// parses as an invite — the head is put back, and the token that follows
// is the full one's. What is not an invite is refused: an invite starts
// with a2p2: and is one line; paste all of it.
func TestJoinTakesAPasteWithoutTheHeadAndRefusesWhatIsNotAnInvite(t *testing.T) {
	d := newDaemonForCLI(t)
	// This daemon has no joiner, so both joins are refused the same way
	// once the token parses: the headless paste is taken for the full one.
	_, _, full := d.run(t, false, "", "join", someInvite(t))
	_, _, headless := d.run(t, false, "", "join", strings.TrimPrefix(someInvite(t), "a2p2:"))
	if full == nil || headless == nil || full.Error() != headless.Error() || strings.Contains(headless.Error(), "an invite starts with") {
		t.Fatalf("full %v, headless %v", full, headless)
	}
	if _, _, err := d.run(t, false, "", "join", "not an invite at all"); err == nil ||
		!strings.Contains(err.Error(), "an invite starts with a2p2: and is one line; paste all of it") {
		t.Fatalf("not an invite: %v", err)
	}
}

// While the join waits for the admin machine's person, each minute's round
// after the first says on stderr that it is still waiting and that
// stopping is safe (the daemon finishes the join); stdout is the outcome
// alone (trials, round 4: a mute wait cost ten commands).
func TestAJoinThatWaitsSaysSoEachMinute(t *testing.T) {
	c := newCmd(context.Background(), "join")
	answers := []string{"accepted", "accepted", "signed"}
	round := 0
	var errOut string
	out := stdoutOf(t, func() {
		old := os.Stderr
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stderr = w
		done := make(chan string)
		go func() { b, _ := io.ReadAll(r); done <- string(b) }()
		err = waitJoin(c, false, func(_ int64, o *localapi.AcceptResp) ([]byte, error) {
			o.State = answers[round]
			round++
			return nil, nil
		}, func(o localapi.AcceptResp) string { return "outcome " + o.State })
		w.Close()
		os.Stderr = old
		errOut = <-done
		if err != nil {
			t.Error(err)
		}
	})
	if strings.TrimSpace(out) != "outcome signed" {
		t.Fatalf("stdout %q", out)
	}
	if n := strings.Count(errOut, "still waiting for the admin machine's person"); n != 2 ||
		!strings.Contains(errOut, "stopping here is safe: the daemon finishes the join") {
		t.Fatalf("stderr %q", errOut)
	}
}
