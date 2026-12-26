package peer

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

// holder answers every request for a file with 206, header as its range and
// the three bytes "def". It listens as a real machine does, so only the answer
// is its own.
func holder(t *testing.T, id *Identity, header string) string {
	t.Helper()
	cert, err := id.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg := serverTLS(cert)
	protos := new(http.Protocols)
	protos.SetHTTP2(true)
	srv := &http.Server{Protocols: protos, TLSConfig: tlsCfg, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if header != "" {
			w.Header().Set("Content-Range", header)
		}
		w.Header().Set("Content-Length", "3")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "def")
	})}
	go srv.Serve(newLimitListener(ln, tlsCfg, id, func(string) bool { return true }))
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String()
}

func TestAHoldersPartialAnswerIsTakenOnlyWithARangeThatMatchesItsBytes(t *testing.T) {
	t.Parallel()
	const room = "r_000102030405060708090a0b0c0d0e0f"
	msg := core.SHA384Hex([]byte("a message"))
	for name, c := range map[string]struct {
		header string
		good   bool
	}{
		"as asked":            {"bytes 3-5/6", true},
		"no range":            {"", false},
		"not a range":         {"bytes what/6", false},
		"other length":        {"bytes 3-4/6", false},
		"longer than it says": {"bytes 0-5/6", false},
		"beyond the file":     {"bytes 3-5/5", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reader, far := newPM(t, "reader", false), newID(t)
			reader.book.Learn(far.NodeID(), []string{holder(t, far, c.header)}, time.Now())
			rep, err := NewFileClient(reader.cl).GetFile(bg, far.NodeID(), wire.FileGet{Room: room, Msg: msg, SHA384: msg, Offset: 3})
			if !c.good {
				if err == nil || rep == nil || rep.Status != 0 || rep.Body != nil {
					t.Fatalf("taken: %+v %v", rep, err)
				}
				return
			}
			if err != nil || rep.Offset != 3 || rep.Length != 3 || rep.Total != 6 {
				t.Fatalf("%+v %v", rep, err)
			}
			b, err := io.ReadAll(rep.Body)
			rep.Body.Close()
			if string(b) != "def" || err != nil {
				t.Fatalf("body %q %v", b, err)
			}
		})
	}
}
