package localapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

func AfterConfirmation(n int, msg string) string {
	if n <= 0 {
		return msg
	}
	return fmt.Sprintf("%d confirmed from the previous page. %s", n, msg)
}

func Handler(s *node.Surface, info Info) http.Handler {
	mux := &route{http.NewServeMux(), s.MarkActive}
	if info.Uses == nil {
		info.Uses = &PersonUses{}
	}
	handle(mux, "register", func(ctx context.Context, r RegisterReq) (RegisterResp, error) {
		a, err := s.Register(ctx, r.Harness, r.Label, r.Cwd)
		if err == nil && r.Unattended != "" && a.Label == node.HumanLabel {
			command := core.CleanLabel(r.Unattended)
			info.Uses.add(command, time.Now())
			slog.Warn("acting as the person with --person, away from a terminal or in an agent's shell", "command", command, "agent", a.ID)
		}
		return RegisterResp{Agent: a, Features: features()}, err
	})
	handle(mux, "send", func(ctx context.Context, r incomingSend) (any, error) {
		in, err := r.input()
		if err != nil {
			return nil, err
		}
		files, err := r.Files.FilePaths()
		if err != nil {
			return nil, userErr(err.Error())
		}
		if len(files) > 0 {
			f, err := s.SendFiles(ctx, in, files)
			if err != nil {
				return nil, err
			}
			out := SendFilesOf(f)
			if len(f.To) > 0 {
				out.To = s.AgentIDs(ctx, f.To)
				if len(f.NotRegistered) > 0 {
					out.NotRegistered = s.AgentIDs(ctx, f.NotRegistered)
				}
				out.Quiet = quietMachinesOf(f.To, out.To, f.Quiet)
			}
			return out, nil
		}
		m, err := s.Send(ctx, in)
		if err == nil && in.ReplyTo != "" && m.ReplyVersion != "" {
			s.Answered(ctx, in.Agent, in.ReplyTo, m.ReplyVersion)
		}
		out := SendResp{ID: m.ID, Message: m.Message, Room: m.Room, RoomLabel: m.Label, ToOmitted: m.ToOmitted,
			OnlyMachine: m.OnlyMachine, Already: m.Already}
		if out.Message == "" {
			out.Message = out.ID
		}
		if err != nil || len(m.To) == 0 {
			return out, err
		}
		out.To = s.AgentIDs(ctx, m.To)
		if len(m.NotRegistered) > 0 {
			out.NotRegistered = s.AgentIDs(ctx, m.NotRegistered)
		}
		if len(m.NotSeen) > 0 {
			out.NotSeen = s.AgentIDs(ctx, m.NotSeen)
		}
		out.Quiet = quietMachinesOf(m.To, out.To, m.Quiet)
		return out, nil
	})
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

func quietMachinesOf(to []core.Addressee, toIDs []string, quiet []node.QuietMachine) []QuietMachine {
	var out []QuietMachine
	for _, q := range quiet {
		i := slices.IndexFunc(to, func(a core.Addressee) bool { return a.Node == q.Node })
		if i < 0 || i >= len(toIDs) {
			continue
		}
		_, id, _ := strings.Cut(toIDs[i], "@")
		out = append(out, QuietMachine{Machine: id, LastHeard: Time(q.LastHeard)})
	}
	return out
}
