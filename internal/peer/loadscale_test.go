package peer

import (
	"context"
	"crypto/tls"
	"net"
	"testing"
	"time"
)

func linkTime(t *testing.T) time.Duration {
	t.Helper()
	var worst time.Duration
	// A subtest, so its server is gone before the caller changes any limit.
	if !t.Run("link", func(t *testing.T) { worst = measureLink(t) }) {
		t.FailNow()
	}
	t.Logf("one link setup takes %v here now", worst.Round(time.Millisecond))
	return worst
}

func measureLink(t *testing.T) time.Duration {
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
	return worst
}

func atLeast(d time.Duration, n int, link time.Duration) time.Duration {
	return max(d, time.Duration(n)*link)
}

func set[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}
