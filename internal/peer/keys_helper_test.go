package peer

import "github.com/wallter/a2p2/internal/core"

func newTestKey() *core.PrivateKey {
	k, err := core.GenerateKey()
	if err != nil {
		panic(err)
	}
	return k
}
