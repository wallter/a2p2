package peer

// The session proof (PROTOCOL section 0, "Session proof"; D75): after the
// TLS handshake and before any HTTP, each side signs this TLS session with
// its whole composite identity key. The handshake alone proves only the
// certificate's ML-DSA-87 TLS key, a key separate from the identity that
// the identity signed (the certificate binding, link.go); the proof shows
// the peer holds both halves of the identity now, for this connection.
//
//	client → server  0x03 ‖ client proof (4,724 bytes)
//	server → client  0x00 ‖ server proof (4,724 bytes), or one refusal byte
//
// A proof is the composite signature, domain "a2p2 session v3", of
//
//	role (0x01 client, 0x02 server) ‖ signer's node id (32 bytes) ‖
//	other side's node id (32 bytes) ‖ TLS exporter (48 bytes)
//
// with the exporter label "EXPORTER-a2p2 session v3" and no context. The
// server verifies the client's proof before it signs its own, so a peer
// that cannot prove its key costs one verification and gets nothing; the
// client verifies the server's before it writes a byte of HTTP.

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

const (
	sessionDomain   = "a2p2 session v3"
	sessionExporter = "EXPORTER-a2p2 session v3"
	exporterSize    = 48

	helloVersion = 0x03 // the client's first byte
	helloOK      = 0x00 // the server's first byte when the client's proof held
	// The server's refusals: one byte, then the connection is closed.
	helloBadForm  = 0x01 // not a hello: wrong first byte (an HTTP request, an older client)
	helloBadProof = 0x02 // the proof does not verify for the certificate's identity

	roleClient = 0x01
	roleServer = 0x02

	helloSize = 1 + core.SignatureSize // 4,724 bytes each way
)

// ErrSessionRefused is a client's failure when the server refused its
// session proof, and ErrSessionProof when the server's own proof did not
// verify. Either way no request was sent.
var (
	ErrSessionRefused = errors.New("peer: the other machine refused this machine's session proof")
	ErrSessionProof   = errors.New("peer: the other machine did not prove its identity key for this session")
)

// sessionMessage is what a proof signs: role, the signer's and the other
// side's node ids, and the TLS exporter of the connection.
func sessionMessage(cs tls.ConnectionState, role byte, signer, other string) ([]byte, error) {
	s, err1 := hex.DecodeString(signer)
	o, err2 := hex.DecodeString(other)
	if err1 != nil || err2 != nil || len(s) != core.NodeIDSize || len(o) != core.NodeIDSize {
		return nil, errors.New("peer: bad node id for a session proof")
	}
	ekm, err := cs.ExportKeyingMaterial(sessionExporter, nil, exporterSize)
	if err != nil {
		return nil, err
	}
	m := make([]byte, 0, 1+2*core.NodeIDSize+exporterSize)
	m = append(m, role)
	m = append(m, s...)
	m = append(m, o...)
	return append(m, ekm...), nil
}

// signSession is id's proof of the session as role, to other.
func signSession(cs tls.ConnectionState, id *Identity, role byte, other string) ([]byte, error) {
	m, err := sessionMessage(cs, role, id.NodeID(), other)
	if err != nil {
		return nil, err
	}
	return id.Key.Sign(sessionDomain, m)
}

// verifySession reports whether sig is key's proof of the session as role,
// to self.
func verifySession(cs tls.ConnectionState, key *core.PublicKey, role byte, self string, sig []byte) bool {
	m, err := sessionMessage(cs, role, key.NodeID(), self)
	return err == nil && key.Verify(sessionDomain, m, sig)
}

// clientHello runs the client's side on a finished handshake: it sends
// id's proof, then reads and checks the server's against the identity the
// server's certificate named. On nil, the server has proved its identity
// for this connection.
func clientHello(ctx context.Context, tc *tls.Conn, id *Identity) error {
	cs := tc.ConnectionState()
	server := PeerKey(cs)
	if server == nil {
		return ErrSessionProof
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = tc.SetDeadline(dl)
		defer tc.SetDeadline(time.Time{})
	}
	stop := context.AfterFunc(ctx, func() { _ = tc.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	sig, err := signSession(cs, id, roleClient, server.NodeID())
	if err != nil {
		return err
	}
	if _, err := tc.Write(append([]byte{helloVersion}, sig...)); err != nil {
		return err
	}
	var b [helloSize]byte
	if _, err := io.ReadFull(tc, b[:1]); err != nil {
		return err
	}
	if b[0] != helloOK {
		return fmt.Errorf("%w (code %d)", ErrSessionRefused, b[0])
	}
	if _, err := io.ReadFull(tc, b[1:]); err != nil {
		return err
	}
	if !verifySession(cs, server, roleServer, id.NodeID(), b[1:]) {
		return ErrSessionProof
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// serverHello runs the server's side on a finished handshake, under the
// connection's deadline: it reads the client's proof, checks it against
// the identity the client's certificate named, and only then sends its
// own. It returns the identity proven, or an error after which the
// connection is closed.
func serverHello(tc *tls.Conn, id *Identity) (*core.PublicKey, error) {
	cs := tc.ConnectionState()
	client := PeerKey(cs)
	if client == nil {
		return nil, ErrSessionProof
	}
	var b [helloSize]byte
	if _, err := io.ReadFull(tc, b[:1]); err != nil {
		return nil, err
	}
	if b[0] != helloVersion {
		_, _ = tc.Write([]byte{helloBadForm})
		return nil, errors.New("peer: the client sent no session proof")
	}
	if _, err := io.ReadFull(tc, b[1:]); err != nil {
		return nil, err
	}
	if !verifySession(cs, client, roleClient, id.NodeID(), b[1:]) {
		_, _ = tc.Write([]byte{helloBadProof})
		return nil, ErrSessionProof
	}
	sig, err := signSession(cs, id, roleServer, client.NodeID())
	if err != nil {
		return nil, err
	}
	if _, err := tc.Write(append([]byte{helloOK}, sig...)); err != nil {
		return nil, err
	}
	return client, nil
}

// dialLink completes the TLS handshake on tc and the session proof, within
// ctx; on any failure tc is closed. The handshake's own check (cfg) has
// already pinned the server's node id when this returns nil.
func dialLink(ctx context.Context, tc *tls.Conn, id *Identity) error {
	if err := tc.HandshakeContext(ctx); err != nil {
		tc.Close()
		return err
	}
	if err := clientHello(ctx, tc, id); err != nil {
		tc.Close()
		return err
	}
	return nil
}
