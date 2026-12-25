package node

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

// Remote Control's permissions (D230, D233): which other computer or device of
// this person may see and write here. Only this computer decides, for each request anew.

// GrantDefault is how long a grant lasts that names no time, GrantMax the most
// a2p2 allow remote gives.
const (
	GrantDefault = 90 * 24 * time.Hour
	GrantMax     = 365 * 24 * time.Hour
)

// GrantPrefix starts the id of a grant.
const GrantPrefix = "g_"

// GrantAsk is a grant that a person asks for at a terminal.
type GrantAsk struct {
	Computer string // full id; empty for a device
	Code     string // that a device shows (devices.go)
	May      []string
	Lasts    time.Duration
}

// ConfigGrant is an entry of "remote" in config.json.
type ConfigGrant struct {
	Computer string
	May      []remote.Right
	Until    time.Time
}

// grantSignal tells the link and the door when who may ask here changed.
type grantSignal struct {
	mu   sync.Mutex
	last []string
	tell func()
}

// OfferGrant says in words what a grant would allow, and until when. It stores nothing.
func (s *Surface) OfferGrant(ctx context.Context, ask GrantAsk) (until time.Time, text string, err error) {
	if ask.Lasts == 0 {
		ask.Lasts = GrantDefault
	}
	until = time.UnixMilli(s.m.now().Add(ask.Lasts).UnixMilli()).UTC()
	g, err := s.grant(ask, until)
	if err != nil {
		return time.Time{}, "", err
	}
	return until, s.grantOffer(g), nil
}

func (s *Surface) grant(ask GrantAsk, until time.Time) (store.Grant, error) {
	g := store.Grant{Kind: store.GrantComputer, Who: nodeID(ask.Computer), Origin: store.GrantByTerminal, Created: s.m.now(), Until: until}
	if ask.Code != "" {
		d, err := s.devices.waiting(ask.Code, g.Created)
		if err != nil {
			return g, err
		}
		g.Kind, g.Who, g.Name = store.GrantDevice, d.who, d.name
	} else if err := s.checkComputer(g.Who); err != nil {
		return g, err
	}
	rights, err := remote.ParseRights(ask.May)
	if err != nil {
		return g, userErr("%s", err.Error())
	}
	if g.Kind == store.GrantDevice && slices.Contains(rights, remote.Approve) {
		return g, userErr("a phone or tablet cannot be let answer permission prompts in this version; another computer of yours can: a2p2 allow remote")
	}
	g.May = remote.JoinRights(rights)
	switch lasts := until.Sub(g.Created); {
	case lasts <= 0:
		return g, userErr("a permission lasts some time, for example 90d")
	case lasts > GrantMax:
		return g, userErr("a permission for another computer or a device lasts at most 365 days")
	case g.Kind == store.GrantComputer && !s.r.SharesRoom(g.Who):
		return g, codedErr(ErrorNotAllowed, "no room is shared with computer %s. Connect the two first: a2p2 invite ROOM here, a2p2 join there. "+
			"The id must be the one that a2p2 status --fingerprint shows there", g.Who)
	}
	return g, nil
}

func (s *Surface) checkComputer(id string) error {
	switch {
	case !core.ValidNode(id):
		return userErr("a computer is named by its full id, %d hex digits: a2p2 status --fingerprint there shows it", len(s.m.ID))
	case id == s.m.ID:
		return userErr("that is this computer's own id; name the other computer's")
	}
	return nil
}

// GiveGrant stores the grant whose offer the person read. It takes the place
// of the one that this computer had. The code of a device works once.
func (s *Surface) GiveGrant(ctx context.Context, ask GrantAsk, until time.Time, shown string) (GrantView, error) {
	g, err := s.grant(ask, until)
	if err != nil {
		return GrantView{}, err
	}
	if s.grantOffer(g) != shown {
		return GrantView{}, userErr("what the permission would allow changed since it was shown; run the command again")
	}
	if g.Kind == store.GrantDevice && !s.devices.take(ask.Code) {
		return GrantView{}, errNoDevice
	}
	g.ID = s.grantID()
	if err := s.m.st.AddGrant(ctx, g); err != nil {
		return GrantView{}, err
	}
	slog.Warn("remote control: a "+g.Kind+" may see or write here", "id", g.ID, g.Kind, grantWho(g), "may", g.May, "until", alertTime(g.Until))
	g.Rev = 1
	return s.grantView(g), s.grantsChanged(ctx)
}

func (s *Surface) grantID() string { return GrantPrefix + strings.TrimPrefix(s.r.newID(), "q_") }

// UseConfigGrants takes the entries of config.json, at each start of the
// daemon. One that a person stopped stays stopped. Unlike a grant given at a
// terminal, an entry may come before the room that the two computers share: it
// counts while they share one.
func (s *Surface) UseConfigGrants(ctx context.Context, entries []ConfigGrant) error {
	now := s.m.now()
	gs := make([]store.Grant, 0, len(entries))
	for _, e := range entries {
		if err := s.checkComputer(e.Computer); err != nil {
			return err
		}
		if !now.Before(e.Until) {
			slog.Warn(`an entry of "remote" in config.json gives nothing: its date is over`, "computer", e.Computer)
		}
		gs = append(gs, store.Grant{ID: s.grantID(), Kind: store.GrantComputer, Who: e.Computer, May: remote.JoinRights(e.May),
			Origin: store.GrantByConfig, Created: now, Until: e.Until})
	}
	if err := s.m.st.ConfigGrants(ctx, gs, now); err != nil {
		return err
	}
	return s.grantsChanged(ctx)
}

// grantOver says why an open grant has ended, or nothing. That the last shared
// room is lost needs no look here: the store ends the grant in the same step.
func (s *Surface) grantOver(g store.Grant) string {
	now := s.m.now()
	if g.Used.After(now) { // the clock was set back: that makes no grant longer
		now = g.Used
	}
	used := g.Used
	if used.Before(g.Created) {
		used = g.Created
	}
	switch {
	case !now.Before(g.Until):
		return store.EndedTime
	case g.Kind == store.GrantDevice:
		if now.Sub(used) >= DeviceUnused {
			return store.EndedUnused
		}
	}
	return ""
}

// SettleGrants ends the grants whose time is over.
func (s *Surface) SettleGrants(ctx context.Context) error {
	ended, err := s.m.st.SettleGrants(ctx, s.m.now(), s.grantOver)
	if err != nil {
		return err
	}
	logEndedGrants(ended)
	return s.grantsChanged(ctx)
}

func logEndedGrants(ended []store.Grant) {
	for _, g := range ended {
		slog.Warn("remote control: a "+g.Kind+" may no longer see or write here", "id", g.ID, g.Kind, grantWho(g), "why", g.Why)
	}
}

// Grants lists every grant, the newest first.
func (s *Surface) Grants(ctx context.Context) ([]GrantView, error) {
	if err := s.SettleGrants(ctx); err != nil {
		return nil, err
	}
	gs, err := s.m.st.Grants(ctx)
	return s.grantViews(gs), err
}

func (s *Surface) shownGrants(ctx context.Context) ([]GrantView, error) {
	gs, err := s.Grants(ctx)
	return slices.DeleteFunc(gs, func(g GrantView) bool { return !g.Open() && !g.Shown() }), err
}

func (s *Surface) grantViews(gs []store.Grant) []GrantView {
	out := make([]GrantView, 0, len(gs))
	for _, g := range gs {
		out = append(out, s.grantView(g))
	}
	return out
}

// StopGrants ends the grant id, or every open one if id is empty.
func (s *Surface) StopGrants(ctx context.Context, id string) ([]GrantView, error) {
	ended, err := s.m.st.StopGrants(ctx, id, s.m.now())
	if err != nil {
		return nil, err
	}
	logEndedGrants(ended)
	return s.grantViews(ended), s.grantsChanged(ctx)
}

func (s *Surface) DismissGrant(ctx context.Context, id string, rev int64) error {
	err := s.m.st.DismissGrant(ctx, id, rev)
	if errors.Is(err, store.ErrNotFound) {
		return codedErr(ErrorNotFound, "no such permission")
	}
	return err
}

// RemoteRights is what a computer, by its full id, or a device, by the id of its
// grant, may do here at this moment: nothing without an open grant whose date is
// not over, and for a computer nothing while no room is shared.
func (s *Surface) RemoteRights(ctx context.Context, who string) ([]remote.Right, error) {
	open, err := s.m.st.OpenGrants(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range open {
		if asker(g) == who && s.inEffect(g) {
			return remote.SplitRights(g.May), nil
		}
	}
	return nil, nil
}

// asker is how requests and the log name who has the grant g. The id of a grant
// is never one of a computer, which is hex and proved by its key.
func asker(g store.Grant) string {
	if g.Kind == store.GrantDevice {
		return g.ID
	}
	return g.Who
}

func (s *Surface) inEffect(g store.Grant) bool {
	return g.Open() && s.grantOver(g) == "" && (g.Kind == store.GrantDevice || s.r.SharesRoom(g.Who))
}

// GrantedComputers lists the full ids of the computers that may do something
// here now. SurfaceOpts.OnGrants tells when it changed.
func (s *Surface) GrantedComputers(ctx context.Context) ([]string, error) {
	all, err := s.granted(ctx)
	return slices.DeleteFunc(all, func(who string) bool { return strings.HasPrefix(who, GrantPrefix) }), err
}

func (s *Surface) granted(ctx context.Context) ([]string, error) {
	open, err := s.grantsInEffect(ctx)
	out := []string{}
	for _, g := range open {
		out = append(out, asker(g))
	}
	slices.Sort(out)
	return out, err
}

func (s *Surface) grantsInEffect(ctx context.Context) ([]store.Grant, error) {
	open, err := s.m.st.OpenGrants(ctx)
	return slices.DeleteFunc(open, func(g store.Grant) bool { return !s.inEffect(g) }), err
}

// SomebodyMay reports whether a computer or device has the right now.
func (s *Surface) SomebodyMay(ctx context.Context, right remote.Right) (bool, error) {
	open, err := s.grantsInEffect(ctx)
	return slices.ContainsFunc(open, func(g store.Grant) bool { return slices.Contains(remote.SplitRights(g.May), right) }), err
}

func (s *Surface) grantsChanged(ctx context.Context) error {
	open, err := s.grantsInEffect(ctx)
	if err != nil {
		return err
	}
	now := []string{}
	for _, g := range open {
		now = append(now, asker(g)+" "+g.May)
	}
	slices.Sort(now)
	w := &s.grants
	w.mu.Lock()
	changed := !slices.Equal(now, w.last)
	w.last = now
	w.mu.Unlock()
	if changed && w.tell != nil {
		w.tell()
	}
	return nil
}

// NoteRemote writes a line of the log of Remote Control. A refused computer that
// shares no room is a stranger, who can have any number of ids: it gets no line,
// or it could push all others out.
func (s *Surface) NoteRemote(ctx context.Context, l remote.Line) error {
	if l.Result == remote.CodeNotAllowed && !strings.HasPrefix(l.Computer, GrantPrefix) && !s.r.SharesRoom(l.Computer) {
		return nil
	}
	return s.m.st.NoteRemote(ctx, store.RemoteLine{At: s.m.now(), Who: l.Computer, Op: l.Op, About: l.About, Result: l.Result}, l.Did())
}
