package peer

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

const peerMaxConcurrentStreams = 64

func Serve(ctx context.Context, ln net.Listener, id *Identity, h Handler) error {
	cert, err := id.linkCert()
	if err != nil {
		ln.Close()
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("POST "+pathJoinV3, joinV3Route(h))
	mux.Handle("POST "+pathPullV3, newPullServer(ctx, h))
	if d, ok := h.(DialBackHandler); ok {
		mux.Handle("POST "+pathDialBackV3, dialBackRoute(d))
	}
	if fh, ok := h.(FileHandler); ok {
		mux.Handle(pathFileV3, fileRoute(fh))
	}
	if sh, ok := h.(SecretHandler); ok {
		mux.Handle(pathSecretV3, secretRoute(sh))
	}
	protos := new(http.Protocols)
	protos.SetHTTP1(true)
	protos.SetHTTP2(true)
	var in func(from, local string)
	if i, ok := h.(InboundHandler); ok {
		in = i.Inbound
	}
	var member func(string) bool
	if m, ok := h.(MemberHandler); ok {
		member = m.SharesRoom
	}
	tlsCfg := serverTLS(cert)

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

		TLSConfig: tlsCfg,
	}

	srv.BaseContext = func(net.Listener) context.Context { return ctx }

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

		close(failed)
		lln.Close()
		srv.Close()
		lln.wg.Wait()
		return err
	}
	<-down
	lln.wg.Wait()
	return nil
}

func serverTLS(cert tls.Certificate) *tls.Config {
	cfg := linkTLS()
	cfg.Certificates = []tls.Certificate{cert}
	cfg.ClientAuth = tls.RequireAnyClientCert

	cfg.NextProtos = []string{"h2", "http/1.1"}

	cfg.SessionTicketsDisabled = true

	cfg.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
		_, err := certNode(raw)
		return err
	}
	return cfg
}

func clientTLS(cert tls.Certificate, check func(raw [][]byte) error) *tls.Config {
	cfg := linkTLS()
	cfg.Certificates = []tls.Certificate{cert}
	cfg.InsecureSkipVerify = true
	cfg.SessionTicketsDisabled = true
	cfg.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error { return check(raw) }
	return cfg
}
