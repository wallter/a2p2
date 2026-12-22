package localapi

import (
	"math"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func TestTheSecretLifetimeInMillisecondsIsCheckedBeforeItBecomesADuration(t *testing.T) {
	t.Parallel()
	max := node.SecretMaxTTL.Milliseconds()
	for ms, want := range map[int64]time.Duration{0: 0, 1: time.Millisecond, max: node.SecretMaxTTL} {
		if got, err := secretTTL(ms); err != nil || got != want {
			t.Errorf("%d ms: %v %v", ms, got, err)
		}
	}
	for _, ms := range []int64{-1, math.MinInt64, math.MaxInt64, max + 1, math.MaxInt64 / int64(time.Millisecond) * 2} {
		if got, err := secretTTL(ms); err == nil || got != 0 {
			t.Errorf("%d ms was accepted: %v", ms, got)
		}
	}
}
