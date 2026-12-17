package store

import (
	"sync"

	"github.com/wallter/a2p2/internal/core"
)

var testKeySet sync.Map

func remember(k *core.PrivateKey) *core.PrivateKey {
	testKeySet.Store(k.NodeID(), k.Public())
	return k
}

func derive(seed []byte) *core.PrivateKey { return remember(core.DeriveKey(seed)) }

func testKeys(node string) *core.PublicKey {
	if k, ok := testKeySet.Load(node); ok {
		return k.(*core.PublicKey)
	}
	return nil
}
