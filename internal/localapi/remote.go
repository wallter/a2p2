package localapi

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

type (
	// RemoteStatus answers the operation status of Remote Control.
	RemoteStatus struct {
		Node    string `json:"node"`
		Name    string `json:"name"`
		Human   string `json:"human"`
		Local   string `json:"local"`
		Version string `json:"version"`
		Waiting int    `json:"waiting"` // requests for the person
	}

	// RemoteAgents answers the operation agents: those the page lists.
	RemoteAgents struct {
		Agents        []store.Agent            `json:"agents"`
		AgentsOmitted int                      `json:"agents_omitted,omitempty"`
		Listeners     map[string]node.Listener `json:"listeners,omitempty"`
	}

	// RemoteLogLine is a line of the log. computer and about are escaped.
	RemoteLogLine struct {
		At       string `json:"at"`
		Computer string `json:"computer"`
		ID       string `json:"id"`
		Op       string `json:"op"`
		About    string `json:"about,omitempty"`
		Result   string `json:"result"`
	}
	RemoteLogResp struct {
		Lines []RemoteLogLine `json:"lines"`
	}
)

// RemoteHost is this computer as another one sees it through Remote Control
// (package remote): every handler acts as the person here.
func RemoteHost(s *node.Surface, version string) remote.Host {
	return remote.Host{
		Rights: s.RemoteRights, Note: s.NoteRemote, Now: time.Now,
		Refusal: func(err error) (string, bool) {
			ue, ok := node.AsUserError(err)
			if !ok {
				return "", false
			}
			return ue.Msg, true
		},
		Handlers: map[string]remote.Handler{
			"status": on(func(ctx context.Context, _ Empty, _ string) (remote.Done, error) {
				qs, err := s.Waiting(ctx)
				return remote.Done{Result: RemoteStatus{Node: s.MachineID(), Name: s.Name(), Human: s.HumanID(), Local: s.LocalRoom(),
					Version: version, Waiting: len(qs)}}, err
			}),
			"rooms": on(func(ctx context.Context, r RoomListReq, _ string) (remote.Done, error) {
				rs, err := roomList(ctx, s, r)
				done := remote.Done{Result: rs}
				if r.Room != "" && len(rs.Rooms) == 1 {
					done.About = rs.Rooms[0].ID
				}
				return done, err
			}),
			"history": on(remoteHistory(s)),
			"search": on(func(ctx context.Context, r HistoryReq, key string) (remote.Done, error) {
				if strings.TrimSpace(r.Match) == "" {
					return remote.Done{}, userErr("a search needs the text to look for")
				}
				return remoteHistory(s)(ctx, r, key)
			}),
			"thread": on(func(ctx context.Context, r ThreadReq, _ string) (remote.Done, error) {
				if strings.TrimSpace(r.ID) == "" {
					return remote.Done{}, userErr("a thread is named by the id of one of its messages")
				}
				es, err := s.LookAtThread(ctx, r.ID, r.After)
				n := fitCount(len(es), remote.PageBytes, func(i int) node.Entry { return es[i] })
				return remote.Done{Result: Entries{Entries: EntriesOf(es[:n]), More: n < len(es)}, About: roomOf(es)}, err
			}),
			"trace": on(func(ctx context.Context, r IDReq, _ string) (remote.Done, error) {
				t, err := s.Trace(ctx, r.ID)
				return remote.Done{Result: TraceOf(t), About: t.Room}, err
			}),
			"sessions": on(func(ctx context.Context, _ Empty, _ string) (remote.Done, error) {
				ls, err := s.LiveSessions(ctx)
				return remote.Done{Result: ls}, err
			}),
			"agents": on(func(ctx context.Context, _ Empty, _ string) (remote.Done, error) {
				as, omitted, err := s.PageAgents(ctx)
				ls, _ := s.Listeners(as)
				return remote.Done{Result: RemoteAgents{Agents: as, AgentsOmitted: omitted, Listeners: ls}}, err
			}),
			"requests": on(func(ctx context.Context, _ Empty, _ string) (remote.Done, error) {
				qs, err := s.Waiting(ctx)
				return remote.Done{Result: RequestsResp{Requests: RequestsOf(qs)}}, err
			}),
			"send": on(func(ctx context.Context, r incomingSend, key string) (remote.Done, error) {
				return remoteSend(ctx, s, r, key)
			}),
			"ack": on(func(ctx context.Context, r remoteAck, _ string) (remote.Done, error) {
				if r.ID == "" || r.Version == "" {
					return remote.Done{}, userErr("name the message and the version that the person read")
				}
				h, err := s.PersonAck(ctx, nil, r.ID, r.Version)
				return remote.Done{Result: AckResp{Handled: h.ID, Already: h.Already}, About: h.Room, Again: h.Already}, err
			}),
		},
	}
}

type remoteAck struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

func on[Req any](fn func(context.Context, Req, string) (remote.Done, error)) remote.Handler {
	return func(ctx context.Context, args json.RawMessage, key string) (remote.Done, error) {
		var req Req
		if err := json.Unmarshal(args, &req); err != nil {
			return remote.Done{}, userErr("bad request: " + err.Error())
		}
		return fn(ctx, req, key)
	}
}

func roomOf(es []node.Entry) string {
	if len(es) == 0 {
		return ""
	}
	return es[0].Room
}

// remoteHistory names no agent, so that nothing is recorded as shown.
func remoteHistory(s *node.Surface) func(context.Context, HistoryReq, string) (remote.Done, error) {
	return func(ctx context.Context, r HistoryReq, _ string) (remote.Done, error) {
		es, more, err := s.Page(ctx, "", r.Room, r.Match, r.Before, r.Limit, nil,
			func(es []node.Entry) int { return fitting(es, remote.PageBytes) })
		done := remote.Done{Result: Entries{Entries: EntriesOf(es), More: more}}
		if r.Match == "" || r.Room != "" {
			done.About = roomOf(es)
		}
		return done, err
	}
}

// remoteSend sends as the person here. The key of the other computer is the
// reference of the send, so a repeated one gets the first result, also after a
// restart.
func remoteSend(ctx context.Context, s *node.Surface, r incomingSend, key string) (remote.Done, error) {
	sum := sha512.Sum384([]byte(key))
	r.Agent, r.ClientRef = s.HumanID(), sendOption{value: "remote:" + hex.EncodeToString(sum[:]), present: true}
	sent, err := send(ctx, s, r)
	if err != nil {
		return remote.Done{}, err
	}
	sent, err = PersonReplied(ctx, s, r.ReplyTo.value, sent)
	if err != nil { // the reply is written: this fails nothing
		slog.Error("remote control: reporting a message handled", "err", Scrub(err))
	}
	about := sent.Room
	if len(sent.To) > 0 {
		about = strings.Join(sent.To, ", ")
	}
	return remote.Done{Result: sent, About: about, Again: sent.Already}, nil
}

func remoteLog(ctx context.Context, s *node.Surface) (RemoteLogResp, error) {
	ls, err := s.RemoteLog(ctx)
	out := RemoteLogResp{Lines: []RemoteLogLine{}}
	for _, l := range ls {
		out.Lines = append(out.Lines, RemoteLogLine{At: Time(l.At), Computer: l.Computer, ID: l.ID, Op: l.Op, About: l.About, Result: l.Result})
	}
	return out, err
}
