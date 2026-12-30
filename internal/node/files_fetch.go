// A person or an agent asks for one file of a message: what is answered, and
// whether the one who asks has been shown that message.

package node

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const (
	FetchHere        = "here"
	FetchPartial     = "partial"
	FetchComing      = "coming"
	FetchFetching    = "fetching"
	FetchUnavailable = "unavailable"
	FetchGone        = "gone"
	FetchTooLarge    = "too_large"
)

type FetchHolder struct {
	IDShared *bool  `json:"id_shared,omitempty"`
	Node     string `json:"node"`
	At       string `json:"at"`
	Answer   string `json:"answer"`
}

type FetchResult struct {
	FromShared *bool         `json:"from_shared,omitempty"`
	State      string        `json:"state"`
	Room       string        `json:"room,omitempty"`
	Message    string        `json:"message,omitempty"`
	Name       string        `json:"name,omitempty"`
	Path       string        `json:"path,omitempty"`
	Size       int64         `json:"size"`
	Have       int64         `json:"have,omitempty"`
	From       string        `json:"from,omitempty"`
	Reason     string        `json:"reason,omitempty"`
	Holders    []FetchHolder `json:"holders,omitempty"`
}

type FetchOpts struct {
	Agent, Room, SHA384, Message string
	Wait                         time.Duration
}

func notShownFile(agent string) error {
	if agent == "" {
		agent = "this agent"
	}
	return &UserError{Code: ErrorNotShown, Msg: "no message shown to " + agent + " lists that file: read it first; a withdrawn or expired message lists none"}
}

type fetchWait struct {
	deadline time.Time
	pending  FetchResult
	wake     <-chan struct{}
}

func (f *Files) Fetch(ctx context.Context, o FetchOpts) (FetchResult, error) {
	return f.fetch(ctx, o, nil)
}

func (f *Files) fetch(ctx context.Context, o FetchOpts, wait *fetchWait) (FetchResult, error) {
	if !core.ValidSHA384(o.SHA384) || o.Message != "" && !validRecordID(o.Message) || o.Room != "" && !core.ValidRoom(o.Room) {
		return FetchResult{}, &UserError{Code: ErrorInvalid, Msg: "fetch needs a sha384 of 96 lowercase hex, and a valid message and room if given"}
	}
	rooms := []string{o.Room}
	if o.Room == "" {
		f.r.mu.Lock()
		rooms = rooms[:0]
		for id := range f.r.rooms {
			rooms = append(rooms, id)
		}
		f.r.mu.Unlock()
		sort.Strings(rooms)
	}
	var gone *FetchResult
	for _, room := range rooms {
		var msgs []string
		if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
			msgs, err = rd.MessagesListing(room, o.SHA384)
			return err
		}); err != nil {
			return FetchResult{}, err
		}
		for _, msg := range msgs {
			if o.Message != "" && msg != o.Message {
				continue
			}
			c, err := f.check(ctx, room, msg, o.SHA384, "")
			if err != nil {
				return FetchResult{}, err
			}
			if c.mf == nil || c.mf.Winner == nil && !c.mf.Gone {
				continue
			}
			if !c.listed || c.isList {
				if g := goneResult(c, room, msg); gone == nil && g != nil && f.shownAny(ctx, o.Agent, room, c) {
					gone = g
				}
				continue
			}
			if ok, err := f.shown(ctx, o.Agent, room, c); err != nil {
				return FetchResult{}, err
			} else if !ok {
				continue
			}
			return f.fetchOne(ctx, o, room, msg, c, wait)
		}
	}
	if gone == nil && o.Message != "" {
		for _, room := range rooms {
			c, err := f.check(ctx, room, o.Message, o.SHA384, "")
			if err != nil {
				return FetchResult{}, err
			}
			if c.mf != nil && (c.mf.Gone || c.mf.Winner == nil || !c.mf.Winner.Keep) && f.shownAny(ctx, o.Agent, room, c) {
				gone = goneResult(c, room, o.Message)
				break
			}
		}
	}
	if gone != nil {
		return *gone, nil
	}
	return FetchResult{}, notShownFile(o.Agent)
}

func goneResult(c fileCheck, room, msg string) *FetchResult {
	if c.mf == nil {
		return nil
	}
	r := &FetchResult{State: FetchGone, Room: room, Message: msg, Reason: "replaced"}
	switch {
	case c.mf.Gone:
		r.Reason = "withdrawn"
	case c.mf.Winner == nil || !c.mf.Winner.Keep:
		r.Reason = "expired"
	}
	return r
}

func (f *Files) shown(ctx context.Context, agent, room string, c fileCheck) (bool, error) {
	var ok bool
	err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
		ok, err = shownTo(rd, agent, room, c)
		return err
	})
	return ok, err
}

func shownTo(rd *store.Reader, agent, room string, c fileCheck) (bool, error) {
	if c.selfAuth {
		h, ok, err := rd.Record(room, c.mf.Winner.ID)
		if err != nil {
			return false, err
		}
		if ok && h.Record.Fields().Agent == agent {
			return true, nil
		}
	}
	return rd.ShownVersion(agent, room, c.mf.Msg, c.mf.Winner.ID)
}

func (f *Files) shownAny(ctx context.Context, agent, room string, c fileCheck) bool {
	var ok bool
	_ = f.m.st.View(ctx, func(rd *store.Reader) (err error) {
		if c.selfAuth {
			if h, held, err := rd.Record(room, c.mf.Msg); err != nil || held && h.Record.Fields().Agent == agent {
				ok = err == nil
				return err
			}
		}
		if _, ok, err = rd.Read(agent, room, c.mf.Msg); err != nil || ok {
			return err
		}
		ok, err = rd.ShownText(agent, room, c.mf.Msg)
		return err
	})
	return ok
}

func (f *Files) fetchOne(ctx context.Context, o FetchOpts, room, msg string, c fileCheck, wait *fetchWait) (FetchResult, error) {
	res := FetchResult{Room: room, Message: msg, Name: c.ref.Name, Size: c.ref.Size}
	if c.how == "" && c.held {
		if err := f.m.st.UseHeld(ctx, room, o.SHA384, msg); err != nil {
			return res, err
		}
		c.how = store.HowLocal
	}
	from := ""
	if c.how == "" {
		if c.noSpace != nil && !c.hasPart && !c.wanting {
			res.State, res.Reason = FetchTooLarge, fetchSpaceReason("download", c.noSpace)
			return res, nil
		}
		deadline := time.Now().Add(min(max(o.Wait, time.Second), core.MaxFetchWaitMS*time.Millisecond))
		if wait != nil && wait.pending.State != "" {
			deadline = wait.deadline
			if !time.Now().Before(deadline) {
				return wait.pending, nil
			}
		}
		p, err := f.pull(room, msg, o.SHA384, c.mf.Author)
		if err != nil {
			return res, err
		}
		ended := p.wait(ctx, time.Until(deadline))
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if ended {
			if p.err != nil {
				return res, p.err
			}
			from = p.from
		}
		if ended && wait != nil {
			wait.wake = f.m.wakes.wait(room)
		}
		_ = f.m.hookAt("files:downloaded")
		if c, err = f.check(ctx, room, msg, o.SHA384, ""); err != nil {
			return res, err
		}
		if !c.listed || c.mf == nil || c.mf.Winner == nil {
			if g := goneResult(c, room, msg); g != nil {
				return *g, nil
			}
			return res, notShownFile(o.Agent)
		}
		if c.how == "" && !ended {
			res.State, res.Have = FetchFetching, c.part.Have
			return res, nil
		}
		if c.how == "" {
			return f.notHere(ctx, res, room, msg, o.SHA384, o.Agent, c)
		}
	}

	r := f.copyRule(msg, o.SHA384, o.Agent, c.mf.Winner.ID)
	refused := func() (FetchResult, error) {
		if c, cerr := f.check(ctx, room, msg, o.SHA384, ""); cerr == nil {
			if g := goneResult(c, room, msg); g != nil {
				return *g, nil
			}
		}
		return res, notShownFile(o.Agent)
	}
	l, err := f.grant(ctx, room, r)
	if errors.Is(err, errRevoked) {
		return refused()
	}
	if err != nil {
		return res, err
	}
	defer l.end()
	cp, err := f.m.st.PublishCopy(ctx, store.CopyReq{Room: room, Msg: msg, SHA384: o.SHA384, Agent: o.Agent, Name: c.ref.Name,
		Size: c.ref.Size}, f.gate(room, r), l.valid)
	switch {
	case errors.Is(err, store.ErrCopyRefused):
		return refused()
	case errors.Is(err, store.ErrNoSpace):
		res.State, res.Reason = FetchTooLarge, fetchSpaceReason("local copy", err)
		return res, nil
	case err != nil:
		return res, err
	}
	res.State, res.Path, res.From = FetchHere, f.m.st.CopyPath(cp.Path), from
	return res, nil
}

func fetchSpaceReason(stage string, err error) string {
	var space *store.NoSpaceError
	if errors.As(err, &space) {
		return fileSpaceReason("the "+stage+" needs", space)
	}
	return "not enough space for the " + stage
}

func (f *Files) notHere(ctx context.Context, res FetchResult, room, msg, sha, agent string, c fileCheck) (FetchResult, error) {
	if c.mf == nil || c.mf.Winner == nil {
		return res, notShownFile(agent)
	}
	var obs []store.FileObs
	_ = f.m.st.View(ctx, func(rd *store.Reader) error {
		all, err := rd.FileObs(room, msg, sha)
		if err != nil {
			return err
		}
		ms, err := rd.RoomMembers(room)
		if err != nil {
			return err
		}
		member := map[string]bool{}
		for _, m := range ms {
			member[m.Node] = m.Member
		}
		for _, ob := range all {
			if member[ob.Peer] {
				obs = append(obs, ob)
			}
		}
		return nil
	})
	for _, ob := range obs {
		res.Holders = append(res.Holders, FetchHolder{Node: ob.Peer, At: ob.At.UTC().Format(time.RFC3339), Answer: ob.Answer})
	}
	notYet := false
	for _, ob := range obs {
		notYet = notYet || ob.Answer == store.AnswerNotYet
	}
	switch {
	case c.lapsed:
		res.State, res.Reason = FetchUnavailable, "not_carried"
	case c.hasPart:
		res.State, res.Have = FetchPartial, c.part.Have
	case c.wanting || notYet && f.t != nil:
		res.State = FetchComing
	case !c.selfAuth && (f.t == nil || !f.t.CanDial(c.mf.Author)):
		_, err := f.issueWant(ctx, store.FileWant{Room: room, Msg: msg, Version: c.mf.Winner.ID, SHA384: sha,
			Author: c.mf.Author, Size: c.ref.Size, At: f.m.now()})
		switch {
		case errors.Is(err, store.ErrNoSpace):
			res.State, res.Reason = FetchTooLarge, fetchSpaceReason("download", err)
		case err != nil:
			return res, err
		default:
			res.State = FetchComing
		}
	default:
		res.State = FetchUnavailable
	}
	return res, nil
}
