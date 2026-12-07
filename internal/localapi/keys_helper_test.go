package localapi

import "github.com/wallter/a2p2/internal/core"

// derive is the fixed test key of seed (wire v3, D75).
func derive(seed []byte) *core.PrivateKey { return core.DeriveKey(seed) }
