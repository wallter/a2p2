package daemon

import (
	"context"
	"io"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type filesPeerHandler struct {
	peerHandler
	f *node.Files
	s *node.SecretServer
}

func (h filesPeerHandler) ServeGet(ctx context.Context, from string, q node.FileGet) (*node.FileServe, error) {
	if !h.g.enter() {
		return nil, errStopping
	}
	defer h.g.leave()
	return h.f.ServeGet(ctx, from, q)
}

func (h filesPeerHandler) ServePut(ctx context.Context, from string, q node.FilePut, body io.Reader) (int64, error) {
	if !h.g.enter() {
		return 0, errStopping
	}
	defer h.g.leave()
	return h.f.ServePut(ctx, from, q, body)
}

func (h filesPeerHandler) ServeSecretGet(ctx context.Context, from, room, msg, id string) ([]byte, time.Duration, error) {
	if !h.g.enter() {
		return nil, 0, errStopping
	}
	defer h.g.leave()
	return h.s.ServeSecretGet(ctx, from, room, msg, id)
}

func (h filesPeerHandler) ServeSecretPut(ctx context.Context, from, room, msg, id string, data []byte, remaining time.Duration) error {
	if !h.g.enter() {
		return errStopping
	}
	defer h.g.leave()
	return h.s.ServeSecretPut(ctx, from, room, msg, id, data, remaining)
}
