package web

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// served starts srv and sends it text; the connection is closed with the test.
func served(t *testing.T, srv *http.Server, text string) net.Conn {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if _, err := io.WriteString(c, text); err != nil {
		t.Fatal(err)
	}
	return c
}

func ended(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal(what)
	}
}

func TestThePageClosesARequestWhoseBodyIsSentSlowly(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		if _, err := io.ReadAll(r.Body); err == nil {
			t.Error("the body was taken as whole")
		}
	}), WriteTimeout, nil)
	if srv.ReadTimeout <= 0 {
		t.Fatal("no limit")
	}
	srv.ReadTimeout = 300 * time.Millisecond
	served(t, srv, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n{")
	ended(t, "the connection was held open", done)
}

func TestThePageStopsAnAnswerThatNobodyReads(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		defer close(done)
		for b := make([]byte, 64<<10); ; {
			if _, err := w.Write(b); err != nil {
				return
			}
		}
	}), 300*time.Millisecond, nil)
	served(t, srv, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	ended(t, "the answer is still being written", done)
}
