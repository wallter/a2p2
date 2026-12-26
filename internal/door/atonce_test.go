package door

import (
	"context"
	"net/http"
	"testing"
)

func TestADeviceHasSixteenCallsUnderWayAndTheSeventeenthWaitsItsTurn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hold = make(chan struct{})
	p, _ := e.signedIn("see")
	other, _ := e.signedIn("see")

	first, hangUp := context.WithCancel(t.Context())
	defer hangUp()
	rest, hangUpRest := context.WithCancel(t.Context())
	defer hangUpRest()
	h := e.h
	e.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		switch r.Header.Get("X-Held") {
		case "first":
			ctx = first
		case "rest":
			ctx = rest
		}
		h.ServeHTTP(w, r.WithContext(ctx))
	})
	ended := make(chan string, 16)
	hold := func(which string) {
		q := *p
		q.header = map[string]string{"X-Held": which}
		go func() {
			q.do("GET", e.here("sessions"), nil)
			ended <- which
		}()
		<-e.hold
	}
	hold("first")
	for range 15 {
		hold("rest")
	}

	if c, b := p.do("GET", e.here("status"), nil); c != http.StatusTooManyRequests {
		t.Fatalf("a seventeenth call of the device: %d %s", c, b)
	}
	if c, b := other.do("GET", e.here("status"), nil); c != http.StatusOK {
		t.Errorf("another device meanwhile: %d %s", c, b)
	}

	hangUp()
	<-ended
	if c, b := p.do("GET", e.here("status"), nil); c != http.StatusOK {
		t.Errorf("after one call ended: %d %s", c, b)
	}
	hangUpRest()
	for range 15 {
		<-ended
	}
}
