package peer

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

	helloVersion = 0x03
	helloOK      = 0x00

	helloBadForm  = 0x01
	helloBadProof = 0x02

	roleClient = 0x01
	roleServer = 0x02

	helloSize = 1 + core.SignatureSize
)

var (
	ErrSessionRefused = errors.New("peer: the other machine refused this machine's session proof")
	ErrSessionProof   = errors.New("peer: the other machine did not prove its identity key for this session")
)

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

func signSession(cs tls.ConnectionState, id *Identity, role byte, other string) ([]byte, error) {
	m, err := sessionMessage(cs, role, id.NodeID(), other)
	if err != nil {
		return nil, err
	}
	return id.Key.Sign(sessionDomain, m)
}

func verifySession(cs tls.ConnectionState, key *core.PublicKey, role byte, self string, sig []byte) bool {
	m, err := sessionMessage(cs, role, key.NodeID(), self)
	return err == nil && key.Verify(sessionDomain, m, sig)
}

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
