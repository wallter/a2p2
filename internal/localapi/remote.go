package localapi

import (
	"context"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

type (
	// RemoteStatus answers the operation status of Remote Control. It is small,
	// since a page asks it every few seconds: Changed is another text after
	// anything that rooms, mail, requests or history show may have changed.
	RemoteStatus struct {
		Node    string `json:"node"`
		Name    string `json:"name"`
		Human   string `json:"human"`
		Local   string `json:"local"`
		Version string `json:"version"`
		Waiting int    `json:"waiting"` // requests for the person
		Changed string `json:"changed"`

		May []remote.Right `json:"may"`
		// Prompts is another text after any change of the open permission prompts;
		// without one, or without the right to answer it, it is empty.
		Prompts string `json:"prompts,omitempty"`
	}

	// RemoteMail answers the operation mail: what the page there shows under
	// Needs you and For you.
	RemoteMail struct {
		Questions []Entry `json:"questions"`
		Replies   []Entry `json:"replies"`
		More      bool    `json:"more,omitempty"` // the newer ones did not fit
		// Mentions counts the unread messages that name the person, Activity is
		// the time of the newest message, both by room.
		Mentions map[string]int   `json:"mentions,omitempty"`
		Activity map[string]int64 `json:"activity,omitempty"`
		Alerts   []Alert          `json:"alerts,omitempty"` // those without a card of their own
	}

	// RemoteRooms answers the operation rooms. Versions has for each room another
	// text once its messages may look different.
	RemoteRooms struct {
		RoomsResp
		Versions map[string]string `json:"versions"`
	}

	// RemoteAgents answers the operation agents: those the page lists.
	RemoteAgents struct {
		Agents        []store.Agent            `json:"agents"`
		AgentsOmitted int                      `json:"agents_omitted,omitempty"`
		Listeners     map[string]node.Listener `json:"listeners,omitempty"`
		IdleAfterS    int                      `json:"idle_after_s"` // an agent counts as active for so long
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
func RemoteHost(s *node.Surface, version string, board *prompts.Board) remote.Host {
	start := rand.Text() // the counts of HistoryVersion and RoomVersions begin anew with the daemon
	var looks node.PageMemo
	h := remote.Host{
		Rights: s.RemoteRights, Note: s.NoteRemote, Now: time.Now,
		Refusal: func(err error) (string, bool) {
			ue, ok := node.AsUserError(err)
			if !ok {
				return "", false
			}
			return ue.Msg, true
		},
		Handlers: map[string]remote.Handler{
			"status": on(func(ctx context.Context, _ Empty, a remote.Ask) (remote.Done, error) {
				qs, err := s.Waiting(ctx)
				if err != nil {
					return remote.Done{}, err
				}
				changed, err := s.HistoryVersion(ctx)
				st := RemoteStatus{Node: s.MachineID(), Name: s.Name(), Human: s.HumanID(), Local: s.LocalRoom(),
					Version: version, Waiting: len(qs), Changed: start + "/" + changed, May: a.May}
				if slices.Contains(a.May, remote.Approve) {
					_, st.Prompts = board.Open()
				}
				return remote.Done{Result: st}, err
			}),
			"mail": on(func(ctx context.Context, _ Empty, _ remote.Ask) (remote.Done, error) {
				m, err := remoteMail(ctx, s, &looks)
				return remote.Done{Result: m}, err
			}),
			"rooms": on(func(ctx context.Context, r RoomListReq, _ remote.Ask) (remote.Done, error) {
				rs, err := roomList(ctx, s, r)
				if err != nil {
					return remote.Done{}, err
				}
				ids := make([]string, len(rs.Rooms))
				for i := range rs.Rooms {
					ids[i] = rs.Rooms[i].ID
				}
				versions, err := s.RoomVersions(ctx, ids)
				for id := range versions {
					versions[id] = start + "/" + versions[id]
				}
				done := remote.Done{Result: RemoteRooms{RoomsResp: rs, Versions: versions}}
				if r.Room != "" && len(rs.Rooms) == 1 {
					done.About = rs.Rooms[0].ID
				}
				return done, err
			}),
			"history": on(remoteHistory(s)),
			"search": on(func(ctx context.Context, r HistoryReq, a remote.Ask) (remote.Done, error) {
				if strings.TrimSpace(r.Match) == "" {
					return remote.Done{}, userErr("a search needs the text to look for")
				}
				return remoteHistory(s)(ctx, r, a)
			}),
			"thread": on(func(ctx context.Context, r ThreadReq, _ remote.Ask) (remote.Done, error) {
				if strings.TrimSpace(r.ID) == "" {
					return remote.Done{}, userErr("a thread is named by the id of one of its messages")
				}
				es, err := s.LookAtThread(ctx, r.ID, r.After)
				n := fitCount(len(es), remote.PageBytes, func(i int) node.Entry { return es[i] })
				return remote.Done{Result: Entries{Entries: EntriesOf(es[:n]), More: n < len(es)}, About: roomOf(es)}, err
			}),
			"trace": on(func(ctx context.Context, r IDReq, _ remote.Ask) (remote.Done, error) {
				t, err := s.Trace(ctx, r.ID)
				return remote.Done{Result: TraceOf(t), About: t.Room}, err
			}),
			"sessions": on(func(ctx context.Context, _ Empty, _ remote.Ask) (remote.Done, error) {
				ls, err := s.LiveSessions(ctx)
				return remote.Done{Result: ls}, err
			}),
			"agents": on(func(ctx context.Context, _ Empty, _ remote.Ask) (remote.Done, error) {
				as, omitted, err := s.PageAgents(ctx)
				ls, _ := s.Listeners(as)
				return remote.Done{Result: RemoteAgents{Agents: as, AgentsOmitted: omitted, Listeners: ls, IdleAfterS: int(node.IdleAfter / time.Second)}}, err
			}),
			"requests": on(func(ctx context.Context, _ Empty, _ remote.Ask) (remote.Done, error) {
				qs, err := s.Waiting(ctx)
				return remote.Done{Result: RequestsResp{Requests: RequestsOf(qs)}}, err
			}),
			"send": on(func(ctx context.Context, r incomingSend, a remote.Ask) (remote.Done, error) {
				return remoteSend(ctx, s, r, a.Key)
			}),
			"ack": on(func(ctx context.Context, r remoteAck, _ remote.Ask) (remote.Done, error) {
				if r.ID == "" || r.Version == "" {
					return remote.Done{}, userErr("name the message and the version that the person read")
				}
				h, err := s.PersonAck(ctx, nil, r.ID, r.Version)
				return remote.Done{Result: AckResp{Handled: h.ID, Already: h.Already}, About: h.Room, Again: h.Already}, err
			}),
		},
	}
	maps.Copy(h.Handlers, promptHandlers(board))
	return h
}

func remoteMail(ctx context.Context, s *node.Surface, looks *node.PageMemo) (RemoteMail, error) {
	in, err := s.LookAtPage(ctx, looks, "")
	if err != nil {
		return RemoteMail{}, err
	}
	n := fitCount(len(in.Questions), remote.PageBytes, func(i int) node.Entry { return in.Questions[i] })
	out := RemoteMail{Mentions: in.Mentions, More: n < len(in.Questions)}
	out.Questions, out.Replies = MailOf(in.Questions[:n])
	if out.Activity, err = s.RoomActivity(ctx); err != nil {
		return RemoteMail{}, err
	}
	alerts, err := s.PageAlerts(ctx)
	out.Alerts = AlertsOf(alerts)
	return out, err
}

type remoteAck struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

func on[Req any](fn func(context.Context, Req, remote.Ask) (remote.Done, error)) remote.Handler {
	return func(ctx context.Context, a remote.Ask) (remote.Done, error) {
		var req Req
		if err := json.Unmarshal(a.Args, &req); err != nil {
			return remote.Done{}, userErr("bad request: " + err.Error())
		}
		return fn(ctx, req, a)
	}
}

func roomOf(es []node.Entry) string {
	if len(es) == 0 {
		return ""
	}
	return es[0].Room
}

// remoteHistory names no agent, so that nothing is recorded as shown.
func remoteHistory(s *node.Surface) func(context.Context, HistoryReq, remote.Ask) (remote.Done, error) {
	return func(ctx context.Context, r HistoryReq, _ remote.Ask) (remote.Done, error) {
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
	r.Agent, r.Names, r.ClientRef = s.HumanID(), true, sendOption{value: "remote:" + hex.EncodeToString(sum[:]), present: true}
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
