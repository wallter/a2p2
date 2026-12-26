package localapi

import (
	"context"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func statusRoutes(calls CallTable, s *node.Surface, info Info) {
	handle(calls, "trace", func(ctx context.Context, r IDReq) (TraceResp, error) {
		t, err := s.Trace(ctx, r.ID)
		return TraceOf(t), err
	})
	handle(calls, "alerts", func(ctx context.Context, r WaitReq) (AlertsResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AlertsResp{}, err
		}
		as, err := s.Alerts(ctx, wait)
		return AlertsResp{Alerts: AlertsOf(as)}, err
	})
	handle(calls, "requests", func(ctx context.Context, _ Empty) (RequestsResp, error) {
		qs, err := s.Waiting(ctx)
		return RequestsResp{Requests: RequestsOf(qs)}, err
	})
	handle(calls, "confirm", func(ctx context.Context, r ConfirmReq) (ConfirmResp, error) {
		c, err := s.Confirm(ctx, r.ID, r.Approve, r.NotCaughtUpOK, r.Terms, r.Text)
		return ConfirmResp{ID: c.ID, State: c.State, Reason: c.Reason, Effect: c.Effect}, err
	})
	handle(calls, "identity", func(ctx context.Context, r IdentityReq) (IdentityResp, error) {
		var out IdentityResp
		var err error
		switch {
		case r.Label != "" && r.Agent != "":
			return IdentityResp{}, userErr("identity takes agent or label, not both")
		case r.Label != "":
			out.AgentIdentity, err = s.IdentityByLabel(ctx, r.Label)
		default:
			out.AgentIdentity, err = s.Identity(ctx, r.Agent)
		}
		if err != nil {
			return IdentityResp{}, err
		}
		out.Version = info.Version
		return out, nil
	})
	handle(calls, "status", func(ctx context.Context, r StatusReq) (any, error) {
		if r.OpenFiles && (r.Brief || r.PeersOnly || r.LocalAgent != "") {
			return nil, userErr("open_files requires full status")
		}
		if r.PeersOnly {
			if r.Brief || r.LocalAgent != "" {
				return nil, userErr("choose only one of peers_only, brief or local_agent")
			}
			st, err := s.PeerStatus(ctx, r.Agent)
			if err != nil {
				return nil, err
			}
			out := StatusOf(st, nil, Info{})
			return map[string]any{"node": out.Node, "name": out.Name, "local": out.Local, "id_shared": out.IDShared,
				"rooms": out.Rooms, "agents": out.Agents, "agents_omitted": st.AgentsOmitted, "peers": out.Peers,
				"network": Network{State: out.Network.State}, "quarantined": out.Quarantined}, nil
		}
		if r.LocalAgent != "" {
			if r.Brief {
				return nil, userErr("choose brief or local_agent")
			}
			a, err := s.LocalAgent(ctx, r.LocalAgent)
			if err != nil {
				return nil, err
			}
			agents := []store.Agent{}
			var listener *node.Listener
			if a != nil {
				agents = append(agents, *a)
				l := s.Listener(a.Label)
				listener = &l
			}
			return struct {
				Agents   []store.Agent  `json:"agents"`
				Listener *node.Listener `json:"listener,omitempty"`
			}{agents, listener}, nil
		}
		if r.Brief {
			return BriefStatus{Node: s.MachineID(), Local: s.LocalRoom()}, nil
		}
		if r.OpenFiles {
			s.TryStorage(ctx)
		}
		st, err := s.Status(ctx)
		out := StatusOf(st, s.Addrs(), info)
		out.Unattended = info.Uses.get()
		out.Database = databaseSize(info.Database)
		if err == nil {
			listeners, since := s.Listeners(out.Agents)
			out.Listeners, out.ListenersSince = listeners, Time(since)
			out.Door, err = info.Door.forStatus(ctx)
		}
		if err == nil && r.OpenFiles {
			out.OpenFiles = openFiles()
		}
		return out, err
	})
	handle(calls, "sessions", func(ctx context.Context, _ Empty) (node.LiveSessions, error) { return s.LiveSessions(ctx) })
	handle(calls, "net", func(ctx context.Context, r NetReq) (NetResp, error) {
		n, err := s.SetNetwork(ctx, node.Network{State: r.State, Listen: r.Listen})
		return NetResp{Network: NetworkOf(n)}, err
	})
	handle(calls, "net/check", func(ctx context.Context, _ Empty) (node.NetCheck, error) {
		return s.NetCheck(ctx)
	})
	handle(calls, "ui", func(ctx context.Context, _ Empty) (UIResp, error) {
		if info.UIURL == nil {
			if info.UIFault != "" {
				return UIResp{}, &node.UserError{Code: node.ErrorNotFound, Msg: "the page could not be opened: " + info.UIFault}
			}
			return UIResp{}, userErr("this daemon serves no page")
		}
		return UIResp{URL: info.UIURL()}, nil
	})
	stop := func(ctx context.Context, _ Empty) (Empty, error) {
		if info.Stop != nil {
			go info.Stop()
		}
		return Empty{}, nil
	}
	handle(calls, "stop", stop)
}
