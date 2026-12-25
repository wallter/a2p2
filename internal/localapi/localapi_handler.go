package localapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// Handler serves every call on the socket.
func Handler(s *node.Surface, info Info) http.Handler {
	mux := http.NewServeMux()
	for name, call := range Calls(s, info) {
		mux.HandleFunc("POST "+callPath(name), serve(name, call, s.MarkActive))
	}
	serveVersions(mux, info.Version)
	return mux
}

func Calls(s *node.Surface, info Info) CallTable {
	calls := CallTable{}
	if info.Uses == nil {
		info.Uses = &PersonUses{}
	}
	handle(calls, "register", func(ctx context.Context, r RegisterReq) (RegisterResp, error) {
		a, err := s.RegisterIn(ctx, node.Registration{Harness: r.Harness, Label: r.Label, Cwd: r.Cwd,
			Shell: r.Shell, Session: r.Session, Names: r.NameSession})
		if err == nil && r.Unattended != "" && a.Label == node.HumanLabel {
			command := core.CleanLabel(r.Unattended)
			info.Uses.add(command, time.Now())
			slog.Warn("acting as the person with --person, away from a terminal or in an agent's shell", "command", command, "agent", a.ID)
		}
		return a, err
	})
	handle(calls, "session", s.SessionName)
	handle(calls, "send", func(ctx context.Context, r incomingSend) (SendResp, error) { return send(ctx, s, r) })
	handle(calls, "fetch", func(ctx context.Context, r FetchReq) (FetchResp, error) {
		if r.WaitMS < 0 || r.WaitMS > core.MaxFetchWaitMS {
			return FetchResp{}, userErr("wait_ms is 0 to 120000")
		}
		res, err := s.Fetch(ctx, r.Agent, r.Room, r.SHA384, r.Message, time.Duration(r.WaitMS)*time.Millisecond)
		return FetchOf(res), err
	})
	inboxRoutes(calls, s)
	allowRoutes(calls, s)
	remoteRoutes(calls, s)
	computerRoutes(calls, info.Computers)
	doorRoute(calls, info.Door)
	promptRoute(calls, info.Claude)
	roomRoutes(calls, s)
	statusRoutes(calls, s, info)
	return calls
}
