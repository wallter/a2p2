package daemon

import (
	"context"
	"io"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

type filesPeerHandler struct {
	peerHandler
	f *node.Files
}

func (h filesPeerHandler) ServeGet(ctx context.Context, from string, q wire.FileGet) (*wire.FileServe, error) {
	if !h.g.enter() {
		return nil, errStopping
	}
	defer h.g.leave()
	return h.f.ServeGet(ctx, from, q)
}

func (h filesPeerHandler) ServePut(ctx context.Context, from string, q wire.FilePut, body io.Reader) (int64, error) {
	if !h.g.enter() {
		return 0, errStopping
	}
	defer h.g.leave()
	return h.f.ServePut(ctx, from, q, body)
}
