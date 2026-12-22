package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestJoinPendingTextSaysHowToSeeTheOutcome(t *testing.T) {
	t.Parallel()
	got := joinTokenOutcomeText(localapi.AcceptResp{State: "accepted"})
	if !strings.Contains(got, "`a2p2 room list` shows the room once it is approved") ||
		!strings.Contains(got, "run this join again, without --no-wait, to wait here") {
		t.Errorf("the token join's text: %q", got)
	}
	if got := joinTokenOutcomeText(localapi.AcceptResp{State: "refused", Reason: "declined"}); got != "refused: declined" {
		t.Errorf("a refusal: %q", got)
	}
}

func TestJoinTakesAPasteWithoutTheHeadAndRefusesWhatIsNotAnInvite(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)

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

func TestAJoinThatWaitsSaysSoEachMinute(t *testing.T) {
	c := newCmd(context.Background(), "join")

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	joinNow = func() time.Time { return now }
	t.Cleanup(func() { joinNow = time.Now })
	answers := []string{"accepted", "accepted", "accepted", "accepted", "signed"}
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
			now = now.Add(35 * time.Second)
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

	if strings.Count(errOut, "still waiting") != 2 || !strings.Contains(errOut, "(1 min)") || !strings.Contains(errOut, "(2 min)") ||
		!strings.Contains(errOut, "stopping here is safe: the daemon keeps checking") {
		t.Fatalf("stderr %q", errOut)
	}
}
