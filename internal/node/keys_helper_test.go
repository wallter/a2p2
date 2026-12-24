package node

import (
	"context"
	"encoding/hex"
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

var testKeySet sync.Map

func remember(k *core.PrivateKey) *core.PrivateKey {
	testKeySet.Store(k.NodeID(), k.Public())
	return k
}

func derive(seed []byte) *core.PrivateKey { return remember(core.DeriveKey(seed)) }

func newTestKey() *core.PrivateKey {
	k, err := core.GenerateKey()
	if err != nil {
		panic(err)
	}
	return remember(k)
}

func testKeys(node string) *core.PublicKey {
	if k, ok := testKeySet.Load(node); ok {
		return k.(*core.PublicKey)
	}
	return nil
}

func learnHandle(s *JoinServer, ctx context.Context, from *lnode, addr string, body []byte) wire.JoinReply {
	return s.Handle(ctx, from.key.Public(), addr, body)
}

func learnKey(r *Rooms, k *core.PublicKey) {
	if k == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.testKey == nil {
		ks := &sync.Map{}
		learnedKeys.Store(r, ks)
		r.testKey = func(node string) *core.PublicKey {
			if v, ok := ks.Load(node); ok {
				return v.(*core.PublicKey)
			}
			return nil
		}
	}
	v, _ := learnedKeys.Load(r)
	v.(*sync.Map).Store(k.NodeID(), k)
}

var learnedKeys sync.Map

func proposeAnyKnown(r *Rooms, ctx context.Context, room string, c Change) (store.Request, error) {
	learnKey(r, testKeys(c.Target))
	return r.propose(ctx, room, c, true)
}

func proposeKnown(r *Rooms, ctx context.Context, room string, c Change) (store.Request, error) {
	learnKey(r, testKeys(c.Target))
	return r.Propose(ctx, room, c)
}

func cred(tok core.Token, joiner string) string {
	p, err := core.JoinProof(tok.Secret, joiner, hex.EncodeToString(tok.Fingerprint[:]))
	if err != nil {
		panic(err)
	}
	return `"invite":"` + secretHash(tok.Secret) + `","proof":"` + hex.EncodeToString(p[:]) + `"`
}
