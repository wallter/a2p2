package main

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func shortTurns(turn, retry, gone time.Duration) waitPace {
	return waitPace{turn: turn, retry: retry, gone: gone}
}

func TestInboxWaitsOverManyCallsAndEndsWhenAMessageArrives(t *testing.T) {
	t.Parallel()
	d := inboxSteps(t, func(x inboxStep) bool {
		if x.n == 4 {
			x.wakeBob(t)
		}
		return false
	})
	d.pace = shortTurns(100*time.Millisecond, 10*time.Millisecond, time.Second)
	start := time.Now()
	for range 2 {
		out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "3600")
		if err != nil || !strings.Contains(out, "wake up") {
			t.Fatalf("%q %v", out, err)
		}
	}
	if time.Since(start) > 30*time.Second {
		t.Fatalf("wait took %s", time.Since(start))
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "carol", "--wait", "0"); err != nil || !strings.Contains(out, "no unread") {
		t.Fatalf("without a wait: %q %v", out, err)
	}
}

func TestALongWaitOutlivesARestartOfTheDaemonButNotItsEnd(t *testing.T) {
	t.Parallel()
	d := inboxSteps(t, func(x inboxStep) bool {
		if x.n != 4 {
			panic(http.ErrAbortHandler)
		}
		x.wakeBob(t)
		return false
	})
	d.pace = shortTurns(100*time.Millisecond, 20*time.Millisecond, 500*time.Millisecond)
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "3600"); err != nil || !strings.Contains(out, "wake up") {
		t.Fatalf("after a restart: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "3600"); exitStatus(err) != exitDaemonUpgraded || !strings.Contains(err.Error(), "run the same command again") {
		t.Fatalf("a daemon that stays away: %v", err)
	}
}

func TestInboxWaitEndingWithoutAMessageSaysHowLongItWaited(t *testing.T) {
	t.Parallel()
	d := inboxSteps(t, func(inboxStep) bool { return false })
	d.pace = shortTurns(10*time.Millisecond, 5*time.Millisecond, time.Second)
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "1")
	if !errors.Is(err, errWaitRanOut) || !strings.Contains(out, "no unread messages (waited 1 s)") {
		t.Fatalf("waited inbox: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || !strings.Contains(out, "no unread messages\n") || strings.Contains(out, "waited") {
		t.Fatalf("inbox without wait: %q %v", out, err)
	}
}
