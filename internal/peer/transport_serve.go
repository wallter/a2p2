package peer

// Serve: the peer listener's two routes, and the TLS configurations of
// both sides of a connection.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// ---- server ----

// peerMaxConcurrentStreams bounds concurrent HTTP/2 streams per peer link.
const peerMaxConcurrentStreams = 64

// Serve accepts peer connections on ln until ctx ends: /p/v3/join and
// /p/v3/pull, both answered by h.
func Serve(ctx context.Context, ln net.Listener, id *Identity, h Handler) error {
	cert, err := id.linkCert()
	if err != nil {
		ln.Close()
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("POST "+pathJoinV3, joinV3Route(h))
	mux.Handle("POST "+pathPullV3, newPullServer(ctx, h))
	if d, ok := h.(DialBackHandler); ok { // PROTOCOL 4.7; without it, 404 as on an older machine
		mux.Handle("POST "+pathDialBackV3, dialBackRoute(d))
	}
	if fh, ok := h.(FileHandler); ok {
		mux.Handle(pathFileV3, fileRoute(fh)) // GET and PUT, with their own limits (PROTOCOL 10.3)
	}
	protos := new(http.Protocols)
	protos.SetHTTP1(true) // the join exchange: HTTP/1.1, one request per connection
	protos.SetHTTP2(true) // the pull exchange: waiting pulls to one peer share one connection (ALPN h2)
	var in func(from, local string)
	if i, ok := h.(InboundHandler); ok {
		in = i.Inbound
	}
	var member func(string) bool
	if m, ok := h.(MemberHandler); ok {
		member = m.SharesRoom
	}
	tlsCfg := serverTLS(cert)
	// The listener completes each TLS handshake itself, so that a
	// connection is placed in a pool only once the client has proved its
	// key; the server is handed connections ready to serve.
	lln := newLimitListener(ln, tlsCfg, id, member)
	srv := &http.Server{
		Handler:           guard(newLimiters(), mux, in),
		Protocols:         protos,
		HTTP2:             &http.HTTP2Config{MaxConcurrentStreams: peerMaxConcurrentStreams},
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
		// Not used for handshakes (the listener does them); naming "h2"
		// here makes Serve answer HTTP/2 on connections that chose it.
		TLSConfig: tlsCfg,
	}
	// Requests end when ctx does, so that held (waiting) calls return.
	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	// Each request can tell which pool its connection is in, and the
	// identity its session proof proved (requestNode, requestKey).
	srv.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		if tc, ok := c.(*tls.Conn); ok {
			if lc, ok := tc.NetConn().(*limitConn); ok {
				return context.WithValue(ctx, connKey{}, lc)
			}
		}
		return ctx
	}
	down, failed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(down)
		select {
		case <-ctx.Done():
		case <-failed:
			return
		}
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(sctx) != nil {
			srv.Close()
		}
	}()
	err = srv.Serve(lln)
	if !errors.Is(err, http.ErrServerClosed) {
		// The listener failed for good: the connections it accepted end
		// now, not when ctx does.
		close(failed)
		lln.Close()
		srv.Close()
		lln.wg.Wait()
		return err
	}
	<-down // Serve returns as Shutdown starts; Shutdown waits for the handlers
	lln.wg.Wait()
	return nil
}

// serverTLS is the listener's TLS configuration. Any self-signed client
// certificate is accepted by crypto/tls (which still verifies the
// client's possession of the key); certNode then insists it is a
// well-formed node certificate. Whether that node may do anything is
// decided by internal/node.
func serverTLS(cert tls.Certificate) *tls.Config {
	cfg := linkTLS()
	cfg.Certificates = []tls.Certificate{cert}
	cfg.ClientAuth = tls.RequireAnyClientCert
	// HTTP/2 for pulls, HTTP/1.1 for joins.
	cfg.NextProtos = []string{"h2", "http/1.1"}
	// A resumed session presents no certificate of its own. No a2p2
	// client resumes one; a client that tries gets a full handshake.
	cfg.SessionTicketsDisabled = true
	// Called before crypto/tls checks the client's signature, so it
	// only checks the form; the pool is chosen after the handshake.
	cfg.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
		_, err := certNode(raw)
		return err
	}
	return cfg
}

// clientTLS is a dialling side's configuration: cert presented, and the
// server's certificate checked by check (certNode's form, then the
// caller's pin) inside the handshake, before any request byte is written.
// There is no CA, so chain verification is replaced by that check.
func clientTLS(cert tls.Certificate, check func(raw [][]byte) error) *tls.Config {
	cfg := linkTLS()
	cfg.Certificates = []tls.Certificate{cert}
	cfg.InsecureSkipVerify = true
	cfg.SessionTicketsDisabled = true
	cfg.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error { return check(raw) }
	return cfg
}
