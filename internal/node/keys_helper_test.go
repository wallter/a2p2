package node

import (
	"context"
	"encoding/hex"
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Test keys (wire v3, D75): every key a test makes is kept here, so that
// signatures can be checked as a room's log would give the keys.
var testKeySet sync.Map // node id -> *core.PublicKey

func remember(k *core.PrivateKey) *core.PrivateKey {
	testKeySet.Store(k.NodeID(), k.Public())
	return k
}

// derive is the fixed test key of seed.
func derive(seed []byte) *core.PrivateKey { return remember(core.DeriveKey(seed)) }

// newTestKey is a fresh random key.
func newTestKey() *core.PrivateKey {
	k, err := core.GenerateKey()
	if err != nil {
		panic(err)
	}
	return remember(k)
}

// testKeys looks up the keys of every test key made in this package.
func testKeys(node string) *core.PublicKey {
	if k, ok := testKeySet.Load(node); ok {
		return k.(*core.PublicKey)
	}
	return nil
}

// learnHandle is s.Handle as a join request from the machine from, with
// the key its TLS handshake would have proved, as the peer layer passes it.
func learnHandle(s *JoinServer, ctx context.Context, from *lnode, addr string, body []byte) JoinReply {
	return s.Handle(ctx, from.key.Public(), addr, body)
}

// proposeAnyKnown is r.proposeAny for a change whose target's key the
// admin has been given, as its join connection would have proved it.
func proposeAnyKnown(r *Rooms, ctx context.Context, room string, c Change) (store.Request, error) {
	if k := testKeys(c.Target); k != nil {
		r.LearnKey(k)
	}
	return r.proposeAny(ctx, room, c)
}

// proposeKnown is r.Propose, likewise.
func proposeKnown(r *Rooms, ctx context.Context, room string, c Change) (store.Request, error) {
	if k := testKeys(c.Target); k != nil {
		r.LearnKey(k)
	}
	return r.Propose(ctx, room, c)
}

// cred is the invite id and proof that an open or accept from the machine
// joiner carries for tok (PROTOCOL 5.2), as JSON members without braces.
func cred(tok core.Token, joiner string) string {
	p, err := core.JoinProof(tok.Secret, joiner, hex.EncodeToString(tok.Fingerprint[:]))
	if err != nil {
		panic(err)
	}
	return `"invite":"` + secretHash(tok.Secret) + `","proof":"` + hex.EncodeToString(p[:]) + `"`
}
