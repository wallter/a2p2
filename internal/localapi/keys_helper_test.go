package localapi

import "github.com/wallter/a2p2/internal/core"

func derive(seed []byte) *core.PrivateKey { return core.DeriveKey(seed) }
