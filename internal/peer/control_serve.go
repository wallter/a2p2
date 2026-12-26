package peer

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/wire"
)

const linkAccepted = "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + upgradeLink + "\r\n\r\n"

// ServeHTTP is the route on the peer listener: a call, or a computer that offers a link.
func (c *Control) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	from := requestNode(r)
	if strangerRequest(r) {
		pullRefuse(w, &wire.PullError{Status: http.StatusForbidden, Code: wire.CodeNotMember})
		return
	}
	if r.Header.Get("Upgrade") != upgradeLink {
		c.answer(w, r, from)
		return
	}
	ok, wait := c.lim.take(from)
	var done func()
	if ok {
		done, ok = c.admit(from)
	}
	if !ok {
		pullRefuse(w, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited, RetryAfter: wait})
		return
	}
	defer done()
	conn, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		pullRefuse(w, wire.BadRequest("a link needs HTTP/1.1"))
		return
	}
	_ = conn.SetDeadline(time.Now().Add(c.lm.header))
	tc, ok := conn.(*tls.Conn)
	// Nothing may follow the offer before it is accepted.
	if _, err := conn.Write([]byte(linkAccepted)); err != nil || !ok || buf.Reader.Buffered() > 0 {
		conn.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	c.use(c.links, from, tc, 0)
}

// answer serves one call. The status line goes out before the work, so that the
// caller can tell a slow answer from a dead connection. A call that is cut off
// ends the stream without a whole reply.
func (c *Control) answer(w http.ResponseWriter, r *http.Request, from string) {
	if ok, wait := c.lim.take(from); !ok || !c.enter(from) {
		pullRefuse(w, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited, RetryAfter: wait})
		return
	}
	defer c.leave(from)
	q, refused := readCall(w, r)
	if r.Context().Err() != nil {
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(c.lm.call))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()
	reply := refused
	if reply.Code == "" {
		ctx, cancel := context.WithTimeout(r.Context(), c.lm.serve)
		defer cancel()
		reply = c.o.Serve(ctx, from, q)
	}
	b, err := json.Marshal(reply)
	if err != nil {
		b, _ = json.Marshal(remote.Reply{Code: remote.CodeFailed, Error: "the answer could not be written"})
	} else if len(b) > remote.MaxReply {
		b, _ = json.Marshal(remote.Reply{Code: remote.CodeTooBig, Error: "the answer is too big; ask for less"})
	}
	_, _ = w.Write(b)
}

func readCall(w http.ResponseWriter, r *http.Request) (q remote.Request, refused remote.Reply) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, remote.MaxRequest))
	var big *http.MaxBytesError
	switch {
	case errors.As(err, &big):
		return q, tooBigRequest
	case err != nil:
		return q, badCall
	}
	if q, err = remote.DecodeRequest(body); err != nil {
		return q, badCall
	}
	return q, remote.Reply{}
}

var (
	tooBigRequest = remote.Reply{Code: remote.CodeTooBig, Error: "the request is too big"}
	badCall       = remote.Reply{Code: remote.CodeBadRequest, Error: "not a request this a2p2 knows"}
)

func (c *Control) enter(from string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.busy[from] >= c.lm.perPeer || c.total >= c.lm.total {
		return false
	}
	c.busy[from]++
	c.total++
	return true
}

func (c *Control) leave(from string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total--
	if c.busy[from]--; c.busy[from] <= 0 {
		delete(c.busy, from)
	}
}

// Hold opens a link to computer and answers its calls until the link ends. The
// error is ErrUnreachable once the link was open or if computer did not answer,
// otherwise why it took none.
func (c *Control) Hold(ctx context.Context, computer string) error {
	conn, err := c.offer(ctx, computer)
	if err != nil {
		return err
	}
	ended := make(chan struct{})
	wc := watch(conn, func() { close(ended) })
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+pathControlV3, func(w http.ResponseWriter, r *http.Request) {
		if c.o.Member != nil && !c.o.Member(computer) {
			http.Error(w, "no shared room", http.StatusForbidden)
			return
		}
		c.answer(w, r, computer)
	})
	protos := new(http.Protocols)
	protos.SetUnencryptedHTTP2(true)
	srv := &http.Server{Handler: mux, Protocols: protos, HTTP2: c.lm.http2(c.lm.pingBack),
		ReadHeaderTimeout: c.lm.header, ReadTimeout: c.lm.header, WriteTimeout: c.lm.call, IdleTimeout: -1, MaxHeaderBytes: 16 << 10}
	defer context.AfterFunc(ctx, func() { wc.Close() })()
	_ = srv.Serve(&oneConn{conn: wc, ended: ended})
	srv.Close()
	return remote.ErrUnreachable
}

// oneConn is a listener of one connection. Serve on it returns when that has ended.
type oneConn struct {
	conn  net.Conn
	given bool
	ended chan struct{}
}

func (o *oneConn) Accept() (net.Conn, error) {
	if !o.given {
		o.given = true
		return o.conn, nil
	}
	<-o.ended
	return nil, net.ErrClosed
}

func (o *oneConn) Close() error   { return o.conn.Close() }
func (o *oneConn) Addr() net.Addr { return o.conn.LocalAddr() }

func (c *Control) offer(ctx context.Context, computer string) (*tls.Conn, error) {
	conn, err := c.dial(ctx, computer, "http/1.1")
	if err != nil {
		return nil, err
	}
	if err := c.askLink(ctx, conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func (c *Control) askLink(ctx context.Context, conn net.Conn) error {
	_ = conn.SetDeadline(time.Now().Add(c.lm.header))
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	if _, err := io.WriteString(conn, "POST "+pathControlV3+" HTTP/1.1\r\nHost: a2p2\r\nConnection: Upgrade\r\nUpgrade: "+
		upgradeLink+"\r\nContent-Length: 0\r\n\r\n"); err != nil {
		return unreachable(err)
	}
	// Byte by byte, since HTTP/2 may follow at once.
	resp, err := http.ReadResponse(bufio.NewReaderSize(oneByte{conn}, 16), nil)
	if err != nil {
		return unreachable(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return statusError(resp.StatusCode)
	}
	return conn.SetDeadline(time.Time{})
}

type oneByte struct{ r io.Reader }

func (o oneByte) Read(p []byte) (int, error) { return o.r.Read(p[:min(len(p), 1)]) }
