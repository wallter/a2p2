package daemon

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type watchRun struct {
	elapsed time.Duration
	sigs    []string
	at      []time.Duration
}

func watch(t *testing.T, horizon time.Duration, script func(el time.Duration) (fp string, skew time.Duration)) *watchRun {
	t.Helper()
	r := &watchRun{}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := newNetWatch(node.SchedOpts{}, func(reason string) {
		r.sigs = append(r.sigs, reason)
		r.at = append(r.at, r.elapsed)
	})
	w.snap = func() string { fp, _ := script(r.elapsed); return fp }
	w.now = func() time.Time { _, skew := script(r.elapsed); return base.Add(r.elapsed + skew) }
	w.after = func(d time.Duration) <-chan time.Time {
		r.elapsed += d
		if r.elapsed > horizon {
			cancel()
		}
		c := make(chan time.Time, 1)
		c <- base
		return c
	}
	w.run(ctx)
	return r
}

func TestAFingerprintChangeIsReportedOnlyAfterItSettles(t *testing.T) {
	r := watch(t, time.Minute, func(el time.Duration) (string, time.Duration) {
		if el >= 12*time.Second {
			return "vpn", 0
		}
		return "lan", 0
	})
	if !slices.Equal(r.sigs, []string{"network"}) {
		t.Fatalf("signals %v", r.sigs)
	}
	if r.at[0] < 12*time.Second+node.NetSettle {
		t.Fatalf("reported at %v, before the change had settled", r.at[0])
	}
	if r.at[0] > 12*time.Second+node.NetPoll+node.NetSettle {
		t.Fatalf("reported at %v, later than a poll and a settle after the change", r.at[0])
	}
}

func TestAChangeThatRevertsWhileSettlingIsNotReported(t *testing.T) {
	r := watch(t, time.Minute, func(el time.Duration) (string, time.Duration) {
		if el >= 10*time.Second && el < 11*time.Second+500*time.Millisecond {
			return "blip", 0
		}
		return "lan", 0
	})
	if len(r.sigs) != 0 {
		t.Fatalf("signals %v", r.sigs)
	}
}

func TestSeveralChangesInOneSettleWindowAreOneSignal(t *testing.T) {
	r := watch(t, time.Minute, func(el time.Duration) (string, time.Duration) {
		switch {
		case el < 10*time.Second:
			return "lan", 0
		case el < 11*time.Second:
			return "tun up", 0
		case el < 12*time.Second:
			return "tun routes", 0
		}
		return "tun done", 0
	})
	if len(r.sigs) != 1 {
		t.Fatalf("signals %v", r.sigs)
	}
}

func TestTwoSignalsAreNeverCloserThanTheFloor(t *testing.T) {
	r := watch(t, 10*time.Minute, func(el time.Duration) (string, time.Duration) {
		return string(rune('a' + int(el/(8*time.Second))%2)), 0
	})
	if len(r.sigs) < 3 {
		t.Fatalf("only %d signals from a flapping link", len(r.sigs))
	}
	for i := 1; i < len(r.at); i++ {
		if g := r.at[i] - r.at[i-1]; g < node.NetSignalFloor {
			t.Fatalf("signals %v apart, the floor is %v", g, node.NetSignalFloor)
		}
	}
}

func TestAClockJumpOfHoursIsAWakeAndASmallJitterIsNot(t *testing.T) {
	r := watch(t, 2*time.Minute, func(el time.Duration) (string, time.Duration) {
		switch {
		case el >= 60*time.Second:
			return "lan", 8 * time.Hour
		case el >= 20*time.Second:
			return "lan", 3 * time.Second
		}
		return "lan", 0
	})
	if !slices.Equal(r.sigs, []string{"wake"}) {
		t.Fatalf("signals %v", r.sigs)
	}
	if r.at[0] < 60*time.Second || r.at[0] > 60*time.Second+node.NetPoll {
		t.Fatalf("wake reported at %v", r.at[0])
	}
}
