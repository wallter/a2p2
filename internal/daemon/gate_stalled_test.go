package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestStopWithStalledLocalReaderEndsWithinThreeSeconds(t *testing.T) {
	t.Parallel()
	m := newMachineWith(t, "solo", nil)
	ann := m.agent("ann")
	body := strings.Repeat("x", 15<<10)
	for range 120 {
		call[localapi.SendResp](m, "send", localapi.SendReq{Agent: ann, Text: body})
	}
	entered := make(chan struct{})
	m.mu.Lock()
	m.onHandler = func(path string, enter bool) {
		if path == localapi.Prefix+"history" && enter {
			select {
			case <-entered:
			default:
				close(entered)
			}
		}
	}
	m.mu.Unlock()

	conn, err := net.Dial("unix", sockPath(m.home))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	payload, err := json.Marshal(localapi.HistoryReq{Agent: ann, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var req bytes.Buffer
	fmt.Fprintf(&req, "POST %shistory HTTP/1.1\r\nHost: local\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", localapi.Prefix, len(payload))
	req.Write(payload)
	if _, err := conn.Write(req.Bytes()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("history request did not reach its handler")
	}
	time.Sleep(150 * time.Millisecond)

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		m.stop()
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		conn.Close()
		<-stopped
		t.Fatal("daemon stop did not finish within 3s with a stalled local reader")
	}
}
