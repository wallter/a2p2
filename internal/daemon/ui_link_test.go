package daemon

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func pageState(t *testing.T, host, session string) int {
	t.Helper()
	req, _ := http.NewRequest("GET", "http://"+host+"/api/state", nil)
	req.Header.Set("Authorization", "Bearer "+session)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestThePagesAddressCarriesOnlyAOneTimeCode(t *testing.T) {
	t.Parallel()
	m := newMachineWith(t, "a", nil)
	links := map[string]bool{}
	for i := 0; i < 3; i++ {
		ui := call[localapi.UIResp](m, "ui", localapi.Empty{})
		u, err := url.Parse(ui.URL)
		if err != nil || !strings.HasPrefix(u.Fragment, "c=") || u.Scheme != "http" {
			t.Fatalf("ui %q", ui.URL)
		}
		if pageState(t, u.Host, strings.TrimPrefix(u.Fragment, "c=")) != 401 || pageState(t, u.Host, u.Fragment) != 401 {
			t.Fatal("the address's code works as a session")
		}
		links[ui.URL] = true
	}
	if len(links) != 3 {
		t.Fatalf("ui gave one address twice: %v", links)
	}
	host, session := m.uiSession()
	if pageState(t, host, session) != 200 {
		t.Fatal("the session is refused")
	}
	m.setNet(node.NetworkOn)
	if pageState(t, host, session) != 200 {
		t.Fatal("a networking decision signed the page out")
	}
	m.stop()
	m.start()
	host2, _ := m.uiSession()
	if pageState(t, host2, session) != 401 {
		t.Fatal("a session outlived its daemon process")
	}
}

func TestATakenPageAddressIsSaidInTheLog(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	logs := captureLog(t)
	m := newMachineWith(t, "a", func(home string) {
		if err := SaveConfig(home, Config{Name: "a", UI: taken.Addr().String()}); err != nil {
			t.Fatal(err)
		}
	})
	host, session := m.uiSession()
	if host == taken.Addr().String() || pageState(t, host, session) != 200 {
		t.Fatalf("the page is on %s, the taken address is %s", host, taken.Addr())
	}
	if !strings.Contains(logs.String(), "address is taken") || !strings.Contains(logs.String(), taken.Addr().String()) {
		t.Fatalf("the log does not say the address was taken:\n%s", logs)
	}
}

func TestARunningDaemonRotatesItsLog(t *testing.T) {
	t.Parallel()
	m := newMachineWith(t, "a", func(home string) {
		if err := os.WriteFile(logPath(home), []byte(strings.Repeat("x", logMax+1)), 0o600); err != nil {
			t.Fatal(err)
		}
	})

	eventually(t, "the log to be rotated", func() bool {
		fi, err := os.Stat(logPath(m.home) + ".1")
		cur, cerr := os.Stat(logPath(m.home))
		return err == nil && fi.Size() == logMax && cerr == nil && cur.Size() < 1<<20
	})
}

func TestThePageClosesARequestWhoseBodyIsSentSlowly(t *testing.T) {
	prev := uiReadTimeout
	uiReadTimeout = 300 * time.Millisecond
	t.Cleanup(func() { uiReadTimeout = prev })
	m := newMachineWith(t, "a", nil)
	host, _ := m.uiSession()
	c, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := fmt.Fprintf(c, "POST /api/session HTTP/1.1\r\nHost: %s\r\nOrigin: http://%s\r\n"+
		"Content-Type: application/json\r\nContent-Length: 1000\r\n\r\n{", host, host); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	start := time.Now()
	_, err = io.Copy(io.Discard, c)
	if err != nil || time.Since(start) > 5*time.Second {
		t.Fatalf("the connection was held open: %v after %v", err, time.Since(start))
	}
}

func TestThePageStopsAnAnswerThatNobodyReads(t *testing.T) {
	prev := uiWriteTimeout
	uiWriteTimeout = 300 * time.Millisecond
	t.Cleanup(func() { uiWriteTimeout = prev })
	ended := make(chan struct{})
	srv := pageServer(func(w http.ResponseWriter, _ *http.Request) {
		defer close(ended)
		for b := make([]byte, 64<<10); ; {
			if _, err := w.Write(b); err != nil {
				return
			}
		}
	}, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	defer srv.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the answer is still being written")
	}
}
