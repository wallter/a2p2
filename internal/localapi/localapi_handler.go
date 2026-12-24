package localapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

func Handler(s *node.Surface, info Info) http.Handler {
	mux := &route{http.NewServeMux(), s.MarkActive}
	if info.Uses == nil {
		info.Uses = &PersonUses{}
	}
	handle(mux, "register", func(ctx context.Context, r RegisterReq) (RegisterResp, error) {
		a, err := s.RegisterIn(ctx, node.Registration{Harness: r.Harness, Label: r.Label, Cwd: r.Cwd,
			Shell: r.Shell, Session: r.Session, Names: r.NameSession})
		if err == nil && r.Unattended != "" && a.Label == node.HumanLabel {
			command := core.CleanLabel(r.Unattended)
			info.Uses.add(command, time.Now())
			slog.Warn("acting as the person with --person, away from a terminal or in an agent's shell", "command", command, "agent", a.ID)
		}
		return a, err
	})
	handle(mux, "session", s.SessionName)
	handle(mux, "send", func(ctx context.Context, r incomingSend) (SendResp, error) { return send(ctx, s, r) })
	handle(mux, "fetch", func(ctx context.Context, r FetchReq) (FetchResp, error) {
		if r.WaitMS < 0 || r.WaitMS > core.MaxFetchWaitMS {
			return FetchResp{}, userErr("wait_ms is 0 to 120000")
		}
		res, err := s.Fetch(ctx, r.Agent, r.Room, r.SHA384, r.Message, time.Duration(r.WaitMS)*time.Millisecond)
		return FetchOf(res), err
	})
	inboxRoutes(mux, s)
	allowRoutes(mux, s)
	secretRoutes(mux, s)
	roomRoutes(mux, s)
	statusRoutes(mux, s, info)
	serveVersions(mux.ServeMux, info.Version)
	return mux.ServeMux
}
