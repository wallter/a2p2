package localapi

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLocalAPIBoundsSlowRequestBodyAndAllowsLongWait(t *testing.T) {
	old := localReadTimeout
	localReadTimeout = 150 * time.Millisecond
	t.Cleanup(func() { localReadTimeout = old })

	a, _ := newPair(t)
	srv := httptest.NewServer(Handler(a.s, Info{Version: "t"}))
	defer srv.Close()

	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req := "POST " + Prefix + "status HTTP/1.1\r\nHost: local\r\nContent-Type: application/json\r\nContent-Length: 20\r\n\r\n{\"age"
	if _, err := io.WriteString(c, req); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("expected 400 timeout response from stalled body, got err: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "timeout") {
		t.Fatalf("stalled body response: %d %q", resp.StatusCode, string(body))
	}

	reg := call[RegisterResp](t, a.c, "register", RegisterReq{Harness: "cli", Label: "waiter"})
	start := time.Now()
	var in InboxResp
	if err := a.c.Call(context.Background(), "inbox", InboxReq{Agent: reg.ID, WaitMS: 400}, &in); err != nil {
		t.Fatalf("long wait past localReadTimeout failed: %v", err)
	}
	if time.Since(start) < 250*time.Millisecond {
		t.Fatalf("wait returned too early (%v), did not wait past localReadTimeout", time.Since(start))
	}
}
