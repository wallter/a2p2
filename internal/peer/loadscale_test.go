package peer

import (
	"context"
	"crypto/tls"
	"net"
	"testing"
	"time"
)

// linkTime is how long one whole link setup takes on this machine now: a
// TCP connection, the TLS handshake and both session proofs, to a fresh
// local server under a fresh key, the longest of three. Under -race and a
// loaded machine (make prerelease runs several gates at once) it is many
// times what it is alone, so a test's own time budgets that must cover
// handshakes are derived from it (atLeast) instead of fixed. It never
// changes a limit the product enforces, only how long a test waits for
// the product to act.
func linkTime(t *testing.T) time.Duration {
	t.Helper()
	addr := serve(t, newID(t), &countH{}, nil)
	id := newID(t)
	cert, err := id.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	var worst time.Duration
	for range 3 {
		cfg := linkTLS()
		cfg.Certificates, cfg.InsecureSkipVerify = []tls.Certificate{cert}, true
		start := time.Now()
		raw, err := net.DialTimeout("tcp", addr, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		c := tls.Client(raw, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err = dialLink(ctx, c, id)
		cancel()
		took := time.Since(start)
		c.Close()
		if err != nil {
			t.Fatalf("measuring a link setup: %v", err)
		}
		worst = max(worst, took)
	}
	t.Logf("one link setup takes %v here now", worst.Round(time.Millisecond))
	return worst
}

// atLeast is d, or n link setups if those take longer.
func atLeast(d time.Duration, n int, link time.Duration) time.Duration {
	return max(d, time.Duration(n)*link)
}
