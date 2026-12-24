package peer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func closedBeforeAnswer(err error) bool {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil && ue.Err.Error() == "http: server closed idle connection" {
		return true
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

type countLog struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *countLog) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelInfo }
func (c *countLog) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	c.n[r.Message]++
	c.mu.Unlock()
	return nil
}
func (c *countLog) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *countLog) WithGroup(string) slog.Handler      { return c }
func (c *countLog) count(msg string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[msg]
}

func TestRefusedPeerRequestsDoNotGrowLog(t *testing.T) {
	logs := &countLog{n: map[string]int{}}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })
	set(t, &rateBurst, 2.0)
	set(t, &ratePerSec, 1e-6)

	set(t, &logRatePerSec, 1e-6)
	set(t, &maxPerSource, 2)

	set(t, &failBurst, 1e9)
	set(t, &failAllBurst, 1e9)
	h := &memberH{}
	addr := serveFrom(t, newID(t), h, "198.51.100.7")[0]
	stranger := keyClient(t, newID(t))

	stranger.Transport.(*http.Transport).DisableKeepAlives = true
	member := keyClient(t, h.add(newID(t)))
	codes := map[string]int{}

	retries := 0
	stranger1 := func() (int, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+addr+"/nowhere", strings.NewReader(""))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := stranger.Do(req)
			if err == nil {
				resp.Body.Close()
				return resp.StatusCode, nil
			}
			if !closedBeforeAnswer(err) {
				t.Fatalf("a stranger's request failed otherwise than by a closed connection: %v", err)
			}
			retries++
			select {
			case <-ctx.Done():
				t.Fatalf("a stranger's request was not answered within 3 s: %v", err)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	for i := 0; i < 200; i++ {
		code, err := stranger1()
		codes[fmt.Sprintf("stranger %d %v", code, err)]++
		code, err = post(member, addr, pathPullV3, "{}")
		if err != nil {
			t.Fatalf("request %d of a member got no answer: %v", i, err)
		}
		if i >= int(rateBurst) {
			codes[fmt.Sprintf("member %d %v", code, err)]++
		}
	}
	if codes["stranger 404 <nil>"] != int(rateBurst) || codes["stranger 429 <nil>"] != 200-int(rateBurst) ||
		codes["member 429 <nil>"] != 200-int(rateBurst) {
		t.Fatalf("the requests were not refused as the test needs: %v", codes)
	}
	t.Logf("dials that needed another try: %d", retries)
	time.Sleep(100 * time.Millisecond)
	var raw []net.Conn
	for i := 0; i < 20; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			t.Cleanup(func() { c.Close() })
			raw = append(raw, c)
		}
	}

	if n := kept(raw); len(raw) != 20 || n > maxPerSource+maxKnownPerGroup {
		t.Fatalf("of %d connections, %d were kept: the test needs the rest refused", len(raw), n)
	}
	if n := logs.count("peer request"); n > int(logBurst)+1 {
		t.Errorf("400 refused requests wrote %d Info lines", n)
	}
	if n := logs.count("peer connection refused"); n > 1 {
		t.Errorf("refused connections wrote %d Info lines", n)
	}
}
