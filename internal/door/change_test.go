package door

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/remote"
)

// visit asks the open door for its page as a visitor of origin.
func (e *env) visit(origin string) int {
	e.t.Helper()
	st, err := e.d.Status(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	r, _ := http.NewRequest("GET", "http://"+st.Listen+"/", nil)
	r.Host = strings.TrimPrefix(origin, "https://")
	r.Header.Set(loginHeader, owner)
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return 0
	}
	res.Body.Close()
	return res.StatusCode
}

func TestAChangeThatCannotBeSavedChangesNothing(t *testing.T) {
	t.Parallel()
	const second = "https://other.example.ts.net"
	first, _ := grants.CheckDoor(origin, owner)
	first.Port = 0
	other, _ := grants.CheckDoor(second, owner)
	for name, c := range map[string]struct{ before, change grants.Door }{
		"off":            {first, grants.Door{}},
		"another origin": {first, other},
		"on":             {grants.Door{}, first},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			var opened []net.Listener
			e.d.o.Listen = func(addr string) (net.Listener, error) {
				ln, err := net.Listen("tcp", addr)
				opened = append(opened, ln)
				return ln, err
			}
			if err := e.d.Set(t.Context(), c.before); err != nil {
				t.Fatal(err)
			}
			opened = nil
			db, err := sql.Open("sqlite", e.path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			full := func(on string) {
				t.Helper()
				if _, err := db.Exec(on); err != nil {
					t.Fatal(err)
				}
			}
			full(`CREATE TRIGGER full BEFORE INSERT ON requests BEGIN SELECT RAISE(ABORT, 'the disk is full'); END`)
			was, _ := e.d.Status(t.Context())
			code := e.phone().ask(true).Code
			if err := e.d.Set(t.Context(), c.change); err == nil || !strings.Contains(err.Error(), "full") {
				t.Fatalf("a failed save: %v", err)
			}
			if st, _ := e.d.Status(t.Context()); st.On != was.On || st.Listen != was.Listen || st.Origin != was.Origin || st.Fault != "" {
				t.Errorf("now %+v, before %+v", st, was)
			}
			if c.before.On && (e.visit(origin) != 200 || e.visit(second) != http.StatusForbidden) {
				t.Errorf("the door that was open answers %d, and %d for the other name", e.visit(origin), e.visit(second))
			}
			for _, ln := range opened {
				if err := ln.Close(); err == nil {
					t.Error("a listener was left open")
				}
			}
			if _, _, err := e.allow(code, "see"); err != nil {
				t.Errorf("the code that waited: %v", err)
			}

			full(`DROP TRIGGER full`)
			if err := e.d.Set(t.Context(), c.change); err != nil {
				t.Fatalf("once it can be saved: %v", err)
			}
			want := 0
			if c.change.On {
				want = 200
			}
			if got := e.visit(c.change.Origin); got != want {
				t.Errorf("after the change: %d, want %d", got, want)
			}
		})
	}
}

// smallBuffers makes the kernel hold little of an answer that nobody reads.
type smallBuffers struct{ net.Listener }

func (l smallBuffers) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		err = c.(*net.TCPConn).SetWriteBuffer(4096)
	}
	return c, err
}

func TestAVisitorThatStopsReadingHoldsNoCallForLong(t *testing.T) {
	t.Parallel()
	// On a busy computer the time can be up before the answer begins.
	for limit := 300 * time.Millisecond; !stopsReading(t, limit); limit *= 4 {
		if limit > time.Minute {
			t.Fatal("no answer began")
		}
	}
}

// stopsReading makes a visitor read the first line of a long answer, and no
// more. It returns false if the answer did not begin within the limit.
func stopsReading(t *testing.T, limit time.Duration) bool {
	t.Helper()
	e := newEnv(t)
	p, _ := e.signedIn("see")
	ended := make(chan struct{})
	e.d.writeTimeout = limit
	e.d.o.Wrap = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(ended)
			next.ServeHTTP(w, r)
		})
	}
	e.d.o.Listen = func(string) (net.Listener, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		return smallBuffers{ln}, err
	}
	e.far.result = json.RawMessage(`"` + strings.Repeat("x", remote.MaxResult-100) + `"`)
	set, _ := grants.CheckDoor(origin, owner)
	if err := e.d.Set(t.Context(), set); err != nil {
		t.Fatal(err)
	}
	st, _ := e.d.Status(t.Context())
	c, err := net.Dial("tcp", st.Listen)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.(*net.TCPConn).SetReadBuffer(4096)
	_, _ = io.WriteString(c, "GET "+e.there("history")+" HTTP/1.1\r\nHost: box.example.ts.net\r\n"+loginHeader+": "+owner+
		"\r\nAuthorization: Bearer "+p.token+"\r\nCookie: "+cookieName+"="+p.cookie+"\r\n\r\n")
	in := bufio.NewReader(c)
	line, err := in.ReadString('\n')
	if line == "" && err == io.EOF {
		return false
	}
	if err != nil || !strings.Contains(line, "200") {
		t.Fatalf("%q %v", line, err)
	}
	select {
	case <-ended:
	case <-time.After(limit + 30*time.Second):
		t.Fatal("the answer is still being written")
	}
	e.d.live.mu.Lock()
	defer e.d.live.mu.Unlock()
	if n := len(e.d.live.calls); n != 0 {
		t.Errorf("%d devices with calls under way", n)
	}
	return true
}
