package wire

import (
	"testing"
	"time"
)

func FuzzDecodePullWire(f *testing.F) {
	f.Add([]byte(`{"v":3,"room":"r_0123456789abcdef0123456789abcdef"}`))
	f.Add([]byte(`{"v":3,"same":true}`))
	f.Add([]byte(`{"error":"rate_limited","detail":"slow down"}`))
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = DecodePullRequest(data)
		_, _ = DecodePullResponse(data)
		_ = DecodePullError(429, data, time.Second)
	})
}
