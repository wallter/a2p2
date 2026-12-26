package web

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/remote"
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

func TestTheStatusOfAnotherComputerEndsBeforeThePageGivesUpAndTheRestHasLonger(t *testing.T) {
	t.Parallel()
	if AskLimit("status") >= 15*time.Second || AskLimit("history") != remote.AskTimeout || WriteTimeout < readTimeout+remote.AskTimeout {
		t.Fatal(AskLimit("status"), AskLimit("history"), WriteTimeout)
	}
	e := setup(t)
	there, link := withOther(t, e, remote.See)
	for _, op := range []string{"status", "rooms"} {
		e.do(t, "GET", "/api/remote/"+there.id+"/"+op, nil, origin)
		if left, limit := link.left, AskLimit(op); left > limit || left < limit*3/4 {
			t.Errorf("%s: the call had %v, want about %v", op, left, limit)
		}
	}
}

func TestPlainFilesAreKeptAndPackedAndThePageItselfIsNotKept(t *testing.T) {
	t.Parallel()
	e := setup(t)
	get := func(path, accept, have string) (*http.Response, int) {
		t.Helper()
		r, _ := http.NewRequest("GET", e.srv.URL+path, nil)
		r.Header.Set("Accept-Encoding", accept)
		if have != "" {
			r.Header.Set("If-None-Match", have)
		}
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, len(b)
	}
	for _, path := range []string{"/app.js", "/style.css", "/mark.svg"} {
		plain, whole := get(path, "identity", "")
		packed, small := get(path, "gzip, br", "")
		tag := plain.Header.Get("ETag")
		if plain.Header.Get("Content-Encoding") != "" || packed.Header.Get("Content-Encoding") != "gzip" || small >= whole ||
			packed.Header.Get("Vary") != "Accept-Encoding" || packed.Header.Get("Content-Type") != plain.Header.Get("Content-Type") {
			t.Errorf("%s: %d bytes %v, packed %d bytes %v", path, whole, plain.Header, small, packed.Header)
		}
		if tag == "" || packed.Header.Get("ETag") != tag || packed.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %v", path, packed.Header)
		}
		for _, have := range []string{tag, `"other", ` + tag, strings.TrimPrefix(tag, "W/")} {
			again, n := get(path, "gzip", have)
			if again.StatusCode != http.StatusNotModified || n != 0 || again.Header.Get("Content-Security-Policy") == "" {
				t.Errorf("%s with %s: %d, %d bytes, %v", path, have, again.StatusCode, n, again.Header)
			}
		}
		if again, _ := get(path, "gzip", `"other"`); again.StatusCode != 200 {
			t.Errorf("%s changed: %d", path, again.StatusCode)
		}
	}
	index, _ := get("/", "gzip", "")
	if index.Header.Get("Cache-Control") != "no-store" || index.Header.Get("ETag") != "" || index.Header.Get("Content-Encoding") != "gzip" {
		t.Errorf("the page: %v", index.Header)
	}
}

func TestAnswersOfTheAPIAreNeitherKeptNorPacked(t *testing.T) {
	t.Parallel()
	e := setup(t)
	r, _ := http.NewRequest("GET", e.srv.URL+"/api/state", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
}
