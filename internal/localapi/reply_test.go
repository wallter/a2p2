package localapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestLocalReplyLengthAndChunkedFallback(t *testing.T) {
	// Large enough that net/http would normally use chunked encoding.
	text := strings.Repeat("<&>π", 2000)
	want := strconv.Quote(text) + "\n"
	c := serveLocalAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case Prefix + "sized":
			writeJSON(w, http.StatusOK, text)
		case Prefix + "chunked":
			w.(http.Flusher).Flush()
			io.WriteString(w, want)
		case Prefix + "split":
			reply := &replyWriter{w: w, code: http.StatusOK}
			io.WriteString(reply, want[:4])
			io.WriteString(reply, want[4:])
		case Prefix + "oversized":
			w.Header().Set("Content-Length", strconv.Itoa((64<<20)+1))
		case Prefix + "short":
			w.Header().Set("Content-Length", "10")
			io.WriteString(w, `"ok"`)
		}
	}))
	for name, length := range map[string]int64{"sized": int64(len(want)), "chunked": -1, "split": -1} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://a2p2"+Prefix+name, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.ContentLength != length {
			t.Fatalf("%s: Content-Length %d, want %d", name, res.ContentLength, length)
		}
		var got string
		raw, err := c.CallRaw(t.Context(), name, nil, &got)
		if err != nil || string(raw) != want || got != text {
			t.Fatalf("%s: %d raw bytes, %d decoded: %v", name, len(raw), len(got), err)
		}
	}
	var got string
	raw, err := c.CallRaw(t.Context(), "short", nil, &got)
	if !errors.Is(err, io.ErrUnexpectedEOF) || raw != nil || got != "" {
		t.Fatalf("short response %q decoded as %q: %v", raw, got, err)
	}
	raw, err = c.CallRaw(t.Context(), "oversized", nil, nil)
	if raw != nil || err == nil || RefusalOf(err).Code != node.ErrorTooLarge {
		t.Fatalf("oversized response: %d bytes, %v", len(raw), err)
	}
}

func TestLocalReplyEncodingFailureNeverReportsSuccess(t *testing.T) {
	for code, want := range map[int]int{200: 500, 400: 400, 503: 503} {
		w := httptest.NewRecorder()
		writeJSON(w, code, make(chan int))
		if w.Code != want || w.Body.Len() != 0 {
			t.Fatalf("status %d became %d with body %q", code, w.Code, w.Body)
		}
	}
}

func TestLocalReplyLimitRejectsEvenAValidJSONPrefix(t *testing.T) {
	const limit = 2
	for _, size := range []int64{-1, limit} {
		raw, err := readReply(strings.NewReader("{}"), size, limit)
		if err != nil || string(raw) != "{}" {
			t.Fatalf("at limit (%d): %q, %v", size, raw, err)
		}
	}
	for _, size := range []int64{-1, limit + 1} {
		raw, err := readReply(strings.NewReader("{}x"), size, limit)
		var e *Error
		if raw != nil || !errors.As(err, &e) || e.Code != node.ErrorTooLarge || e.Retryable {
			t.Fatalf("over limit (%d): %q, %v", size, raw, err)
		}
	}
}

// Include the daemon's JSON encoding, socket transfer and client decoding.
// Keep storage and inbox selection out of the measurement.
func BenchmarkInboxReply(b *testing.B) {
	for _, size := range []struct {
		name  string
		count int
	}{{"empty", 0}, {"page", 128}} {
		b.Run(size.name, func(b *testing.B) {
			page := InboxResp{Entries: make([]Entry, size.count)}
			for i := range page.Entries {
				page.Entries[i].Text = strings.Repeat("a", 4096)
			}
			c := serveLocalAPI(b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusOK, &page)
			}))
			b.ReportAllocs()
			for b.Loop() {
				var got InboxResp
				if err := c.Call(b.Context(), "inbox", nil, &got); err != nil || len(got.Entries) != size.count {
					b.Fatalf("got %d entries: %v", len(got.Entries), err)
				}
			}
		})
	}
}
