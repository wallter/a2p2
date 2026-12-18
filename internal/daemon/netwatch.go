package daemon

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type netWatch struct {
	snap  func() string
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
	out   func(reason string)

	poll, settle, floor, slack time.Duration
}

func newNetWatch(o node.SchedOpts, out func(string)) netWatch {
	o = o.Filled()
	return netWatch{snap: ifaceFingerprint, now: time.Now, after: o.After, out: out,
		poll: o.NetPoll, settle: o.NetSettle, floor: o.NetSignalFloor, slack: o.WakeSlack}
}

func ifaceFingerprint() string {
	var lines []string
	for _, a := range localAddrs() {
		if !a.Temporary {
			lines = append(lines, fmt.Sprintf("%s %s %t", a.Iface, a.IP, a.Unusable))
		}
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func (w netWatch) run(ctx context.Context) {
	stable := w.snap()
	last := w.now().Round(0)
	var lastOut time.Time
	want := ""
	for {
		select {
		case <-w.after(w.poll):
		case <-ctx.Done():
			return
		}
		t := w.now().Round(0)
		if t.Sub(last) > w.poll+w.slack {
			want = "wake"
		}
		if fp := w.snap(); fp != stable {
			fp, ok := w.settled(ctx, fp)
			if !ok {
				return
			}
			if fp != stable {
				stable = fp
				if want == "" {
					want = "network"
				}
			}
			t = w.now().Round(0)
		}
		last = t
		if want != "" && (lastOut.IsZero() || t.Sub(lastOut) >= w.floor) {
			w.out(want)
			lastOut, want = t, ""
		}
	}
}

func (w netWatch) settled(ctx context.Context, fp string) (string, bool) {
	for {
		select {
		case <-w.after(w.settle):
		case <-ctx.Done():
			return "", false
		}
		next := w.snap()
		if next == fp {
			return fp, true
		}
		fp = next
	}
}
