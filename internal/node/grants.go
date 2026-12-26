package node

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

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

// Offer says in words what a grant would allow, and until when. It stores nothing.
func (b *GrantBook) Offer(ctx context.Context, ask GrantAsk) (until time.Time, text string, err error) {
	if ask.Lasts == 0 {
		ask.Lasts = GrantDefault
	}
	until = time.UnixMilli(b.o.Now().Add(ask.Lasts).UnixMilli()).UTC()
	g, err := b.grant(ask, until)
	if err != nil {
		return time.Time{}, "", err
	}
	return until, b.grantOffer(g), nil
}

func (b *GrantBook) grant(ask GrantAsk, until time.Time) (store.Grant, error) {
	g := store.Grant{Kind: store.GrantComputer, Who: strings.ToLower(strings.Join(strings.Fields(ask.Computer), "")), Origin: store.GrantByTerminal, Created: b.o.Now(), Until: until}
	if ask.Code != "" {
		d, err := b.devices.waiting(ask.Code, g.Created)
		if err != nil {
			return g, err
		}
		g.Kind, g.Who, g.Name = store.GrantDevice, d.who, d.name
	} else if err := b.checkComputer(g.Who); err != nil {
		return g, err
	}
	rights, err := remote.ParseRights(ask.May)
	if err != nil {
		return g, grantErr("%s", err.Error())
	}
	if g.Kind == store.GrantDevice && slices.Contains(rights, remote.Approve) {
		return g, grantErr("a phone or tablet cannot be let answer permission prompts in this version; another computer of yours can: a2p2 allow remote")
	}
	g.May = remote.JoinRights(rights)
	switch lasts := until.Sub(g.Created); {
	case lasts <= 0:
		return g, grantErr("a permission lasts some time, for example 90d")
	case lasts > GrantMax:
		return g, grantErr("a permission for another computer or a device lasts at most 365 days")
	case g.Kind == store.GrantComputer && !b.o.Shares(g.Who):
		return g, codedGrantErr(GrantNotAllowed, "no room is shared with computer %s. Connect the two first: a2p2 invite ROOM here, a2p2 join there. "+
			"The id must be the one that a2p2 status --fingerprint shows there", g.Who)
	}
	return g, nil
}

func (b *GrantBook) checkComputer(id string) error {
	switch {
	case !core.ValidNode(id):
		return grantErr("a computer is named by its full id, %d hex digits: a2p2 status --fingerprint there shows it", len(b.o.Self))
	case id == b.o.Self:
		return grantErr("that is this computer's own id; name the other computer's")
	}
	return nil
}

// Give stores the grant whose offer the person read. It takes the place
// of the one that this computer had. The code of a device works once.
func (b *GrantBook) Give(ctx context.Context, ask GrantAsk, until time.Time, shown string) (GrantView, error) {
	g, err := b.grant(ask, until)
	if err != nil {
		return GrantView{}, err
	}
	if b.grantOffer(g) != shown {
		return GrantView{}, grantErr("what the permission would allow changed since it was shown; run the command again")
	}
	if g.Kind == store.GrantDevice && !b.devices.take(ask.Code) {
		return GrantView{}, errNoDevice
	}
	g.ID = b.newID(GrantPrefix)
	if err := b.o.Store.AddGrant(ctx, g); err != nil {
		return GrantView{}, err
	}
	slog.Warn("remote control: a "+g.Kind+" may see or write here", "id", g.ID, g.Kind, grantWho(g), "may", g.May, "until", display.DateTime(g.Until))
	g.Rev = 1
	return b.grantView(g), b.grantsChanged(ctx)
}

func (b *GrantBook) newID(prefix string) string {
	var id [16]byte
	b.o.Rand(id[:])
	return prefix + hex.EncodeToString(id[:])
}

// UseConfig takes the entries of config.json, at each start of the
// daemon. One that a person stopped stays stopped. Unlike a grant given at a
// terminal, an entry may come before the room that the two computers share: it
// counts while they share one.
func (b *GrantBook) UseConfig(ctx context.Context, entries []ConfigGrant) error {
	now := b.o.Now()
	gs := make([]store.Grant, 0, len(entries))
	for _, e := range entries {
		if err := b.checkComputer(e.Computer); err != nil {
			return err
		}
		if !now.Before(e.Until) {
			slog.Warn(`an entry of "remote" in config.json gives nothing: its date is over`, "computer", e.Computer)
		}
		gs = append(gs, store.Grant{ID: b.newID(GrantPrefix), Kind: store.GrantComputer, Who: e.Computer, May: remote.JoinRights(e.May),
			Origin: store.GrantByConfig, Created: now, Until: e.Until})
	}
	if err := b.o.Store.ConfigGrants(ctx, gs, now); err != nil {
		return err
	}
	return b.grantsChanged(ctx)
}

// grantOver says why an open grant has ended, or nothing. That the last shared
// room is lost needs no look here: the store ends the grant in the same step.
func (b *GrantBook) grantOver(g store.Grant) string {
	now := b.o.Now()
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

// Settle ends the grants whose time is over.
func (b *GrantBook) Settle(ctx context.Context) error {
	ended, err := b.o.Store.SettleGrants(ctx, b.o.Now(), b.grantOver)
	if err != nil {
		return err
	}
	logEndedGrants(ended)
	return b.grantsChanged(ctx)
}

func logEndedGrants(ended []store.Grant) {
	for _, g := range ended {
		slog.Warn("remote control: a "+g.Kind+" may no longer see or write here", "id", g.ID, g.Kind, grantWho(g), "why", g.Why)
	}
}

// List lists every grant, the newest first.
func (b *GrantBook) List(ctx context.Context) ([]GrantView, error) {
	if err := b.Settle(ctx); err != nil {
		return nil, err
	}
	gs, err := b.o.Store.Grants(ctx)
	return b.grantViews(gs), err
}

// Shown lists the grants that are open or that changed since the person dismissed them.
func (b *GrantBook) Shown(ctx context.Context) ([]GrantView, error) {
	gs, err := b.List(ctx)
	return slices.DeleteFunc(gs, func(g GrantView) bool { return !g.Open() && !g.Shown() }), err
}

func (b *GrantBook) grantViews(gs []store.Grant) []GrantView {
	out := make([]GrantView, 0, len(gs))
	for _, g := range gs {
		out = append(out, b.grantView(g))
	}
	return out
}

// Stop ends the grant id, or every open one if id is empty.
func (b *GrantBook) Stop(ctx context.Context, id string) ([]GrantView, error) {
	ended, err := b.o.Store.StopGrants(ctx, id, b.o.Now())
	if err != nil {
		return nil, err
	}
	logEndedGrants(ended)
	return b.grantViews(ended), b.grantsChanged(ctx)
}

// Dismiss notes that the person read the grant id as it was at rev.
func (b *GrantBook) Dismiss(ctx context.Context, id string, rev int64) error {
	err := b.o.Store.DismissGrant(ctx, id, rev)
	if errors.Is(err, store.ErrNotFound) {
		return codedGrantErr(GrantNotFound, "no such permission")
	}
	return err
}

// Rights is what a computer, by its full id, or a device, by the id of its
// grant, may do here at this moment: nothing without an open grant whose date is
// not over, and for a computer nothing while no room is shared.
func (b *GrantBook) Rights(ctx context.Context, who string) ([]remote.Right, error) {
	open, err := b.o.Store.OpenGrants(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range open {
		if asker(g) == who && b.inEffect(g) {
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

func (b *GrantBook) inEffect(g store.Grant) bool {
	return g.Open() && b.grantOver(g) == "" && (g.Kind == store.GrantDevice || b.o.Shares(g.Who))
}

// Computers lists the full ids of the computers that may do something
// here now. GrantBookOpts.Changed tells when it changed.
func (b *GrantBook) Computers(ctx context.Context) ([]string, error) {
	all, err := b.granted(ctx)
	return slices.DeleteFunc(all, func(who string) bool { return strings.HasPrefix(who, GrantPrefix) }), err
}

func (b *GrantBook) granted(ctx context.Context) ([]string, error) {
	open, err := b.grantsInEffect(ctx)
	out := []string{}
	for _, g := range open {
		out = append(out, asker(g))
	}
	slices.Sort(out)
	return out, err
}

func (b *GrantBook) grantsInEffect(ctx context.Context) ([]store.Grant, error) {
	open, err := b.o.Store.OpenGrants(ctx)
	return slices.DeleteFunc(open, func(g store.Grant) bool { return !b.inEffect(g) }), err
}

// SomebodyMay reports whether a computer or device has the right now.
func (b *GrantBook) SomebodyMay(ctx context.Context, right remote.Right) (bool, error) {
	open, err := b.grantsInEffect(ctx)
	return slices.ContainsFunc(open, func(g store.Grant) bool { return slices.Contains(remote.SplitRights(g.May), right) }), err
}

func (b *GrantBook) grantsChanged(ctx context.Context) error {
	open, err := b.grantsInEffect(ctx)
	if err != nil {
		return err
	}
	now := []string{}
	for _, g := range open {
		now = append(now, asker(g)+" "+g.May)
	}
	slices.Sort(now)
	b.mu.Lock()
	changed := !slices.Equal(now, b.last)
	b.last = now
	b.mu.Unlock()
	if changed && b.o.Changed != nil {
		b.o.Changed()
	}
	return nil
}

// Note writes a line of the log of Remote Control. A refused computer that
// shares no room is a stranger, who can have any number of ids: it gets no line,
// or it could push all others out.
func (b *GrantBook) Note(ctx context.Context, l remote.Line) error {
	if l.Result == remote.CodeNotAllowed && !strings.HasPrefix(l.Computer, GrantPrefix) && !b.o.Shares(l.Computer) {
		return nil
	}
	return b.o.Store.NoteRemote(ctx, store.RemoteLine{At: b.o.Now(), Who: l.Computer, Op: l.Op, About: l.About, Result: l.Result}, l.Did())
}
