//go:build unix

package sessions

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// codexServer listens where Codex does, behind a link as Codex makes it.
func codexServer(t *testing.T, serve func(net.Conn, *bufio.Reader)) codex {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				if _, err := http.ReadRequest(r); err == nil {
					serve(conn, r)
				}
			}()
		}
	}()
	p := testPlaces(t, nil)
	control := filepath.Join(p.home, ".codex/app-server-control")
	if err := os.MkdirAll(control, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "s"), filepath.Join(control, "app-server-control.sock")); err != nil {
		t.Fatal(err)
	}
	return codex{p}
}

const switching = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"

func frame(first byte, text string) []byte {
	b := []byte{first}
	switch n := len(text); {
	case n < 126:
		b = append(b, byte(n))
	case n < 1<<16:
		b = binary.BigEndian.AppendUint16(append(b, 126), uint16(n))
	default:
		b = binary.BigEndian.AppendUint64(append(b, 127), uint64(n))
	}
	return append(b, text...)
}

// readFrame reads what a client sends, which must be masked.
func readFrame(r *bufio.Reader) (first byte, text []byte, err error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	if head[1]&0x80 == 0 {
		return 0, nil, errors.New("not masked")
	}
	n := int(head[1] & 0x7f)
	if n == 126 {
		var long [2]byte
		if _, err := io.ReadFull(r, long[:]); err != nil {
			return 0, nil, err
		}
		n = int(binary.BigEndian.Uint16(long[:]))
	}
	b := make([]byte, 4+n)
	_, err = io.ReadFull(r, b)
	return head[0], b[4:], err // the mask of a2p2 is zero
}

// answerCalls serves results by method and, for thread/read, by thread.
func answerCalls(t *testing.T, results map[string]string) func(net.Conn, *bufio.Reader) {
	return func(conn net.Conn, r *bufio.Reader) {
		io.WriteString(conn, switching)
		for {
			head, b, err := readFrame(r)
			if err != nil {
				return
			}
			if head == 0x8a && string(b) == "ping" {
				continue
			}
			var call struct {
				ID     int
				Method string
				Params struct {
					ThreadID     string
					Capabilities any
				}
			}
			if err := json.Unmarshal(b, &call); err != nil || head != 0x81 || call.Params.Capabilities != nil {
				t.Errorf("frame %x %q %v", head, b, err)
				return
			}
			if call.ID == 0 {
				continue
			}
			answer, ok := results[strings.TrimSuffix(call.Method+" "+call.Params.ThreadID, " ")]
			answer = `{"id":` + string(mustJSON(call.ID)) + `,"result":` + answer + `}`
			if !ok {
				answer = `{"id":` + string(mustJSON(call.ID)) + `,"error":{"code":-32600,"message":"no"}}`
			}
			conn.Write(frame(0x89, "ping"))
			conn.Write(frame(0x81, `{"method":"remoteControl/status/changed","params":{"id":1}}`))
			conn.Write(frame(0x01, answer[:5])) // in two parts
			conn.Write(frame(0x80, answer[5:]))
		}
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

const codexHello = `{"userAgent":"codex-tui/0.178.0 (Linux) xterm (a2p2; 1)"}`

// As codex 0.178.0 answered, without the fields a2p2 does not read.
func codexThreadJSON(id, more string) string {
	return `{"thread":{"id":"` + id + `","parentThreadId":null,"preview":"first words","ephemeral":false,"model":"m1","createdAt":1798153815,` +
		`"cwd":"/w","name":null,` + more + `,"turns":[]}}`
}

func TestCodexSessionsAndTheirStates(t *testing.T) {
	t.Parallel()
	c := codexServer(t, answerCalls(t, map[string]string{
		"initialize":         codexHello,
		"thread/loaded/list": `{"data":["t1","t2","t3","t4","t5","title","child","gone"],"nextCursor":null}`,
		"thread/read t1":     codexThreadJSON("t1", `"status":{"type":"idle"}`),
		"thread/read t2":     codexThreadJSON("t2", `"status":{"type":"active","activeFlags":["waitingOnApproval"]}`),
		"thread/read t3":     codexThreadJSON("t3", `"status":{"type":"active","activeFlags":["waitingOnUserInput"]}`),
		"thread/read t4":     codexThreadJSON("t4", `"status":{"type":"active","activeFlags":[]},"x":"`+strings.Repeat("y", 70000)+`"`),
		"thread/read t5":     codexThreadJSON("t5", `"status":{"type":"systemError"}`),
		"thread/read title":  codexThreadJSON("title", `"status":{"type":"idle"},"ephemeral":true`),
		"thread/read child":  codexThreadJSON("child", `"status":{"type":"idle"},"parentThreadId":"t1"`),
	}))
	open, err := c.list(t.Context())
	want := []node.SessionState{node.SessionIdle, node.SessionPermission, node.SessionQuestion, node.SessionWorking, node.SessionUnknown}
	if err != nil || len(open) != len(want) {
		t.Fatalf("%+v %v", open, err)
	}
	for i, s := range open {
		if s.State != want[i] || s.Name != "first words" || s.Model != "m1" || s.Folder != "/w" || s.Started.Unix() != 1798153815 {
			t.Errorf("%+v, want %s", s, want[i])
		}
	}
}

func TestCodexThatDoesNotAnswerWellIsANote(t *testing.T) {
	t.Parallel()
	say := func(b ...string) func(net.Conn, *bufio.Reader) {
		return func(conn net.Conn, r *bufio.Reader) {
			io.WriteString(conn, strings.Join(b, ""))
			io.Copy(io.Discard, r)
		}
	}
	for name, c := range map[string]struct {
		serve func(net.Conn, *bufio.Reader)
		want  string
	}{
		"garbage":     {say("hello\r\n\r\n"), errUnreadable.Error()},
		"a web page":  {say("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"), errUnreadable.Error()},
		"no JSON":     {say(switching, string(frame(0x81, "hello"))), errUnreadable.Error()},
		"huge header": {say("HTTP/1.1 101 ", strings.Repeat("x", 2*maxBytes)), errUnreadable.Error()},
		"huge frame":  {say(switching, "\x81\x7f\xff\xff\xff\xff\xff\xff\xff\xff"), errUnreadable.Error()},
		"endless":     {say(switching, strings.Repeat(string(frame(0x01, strings.Repeat("x", 60000))), 40)), errUnreadable.Error()},
		"too old":     {answerCalls(t, map[string]string{"initialize": codexHello}), "its server 0.178.0 " + errUnreadable.Error()},
	} {
		if open, err := codexServer(t, c.serve).list(t.Context()); err == nil || err.Error() != c.want || len(open) != 0 {
			t.Errorf("%s: %+v %v", name, open, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := codexServer(t, say(switching)).list(ctx); err != errSlow {
		t.Errorf("hang: %v", err)
	}
	p := testPlaces(t, nil)
	if _, err := (codex{p}).list(t.Context()); err != errNotInstalled {
		t.Errorf("missing: %v", err)
	}
	write(t, filepath.Join(p.home, ".codex/config.toml"), "", 0o600)
	if _, err := (codex{p}).list(t.Context()); err != errNotRunning {
		t.Errorf("no server: %v", err)
	}
}
