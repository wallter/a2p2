package peer

import "github.com/wallter/a2p2/internal/core"

// newTestKey is a fresh random key (wire v3, D75).
func newTestKey() *core.PrivateKey {
	k, err := core.GenerateKey()
	if err != nil {
		panic(err)
	}
	return k
}
