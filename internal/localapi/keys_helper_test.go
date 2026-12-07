package localapi

import (
	"sync"

	"github.com/wallter/a2p2/internal/core"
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
