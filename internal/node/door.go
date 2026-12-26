package node

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Door is what a person decided about the door for a phone (D233): the address
// under which a browser reaches it, and through which port of this computer.
type Door struct {
	On     bool
	Origin string // https://NAME, exactly as a browser sends it
	Owner  string // the login that the network must name; empty: none is asked for
	Port   int
}

// How the store has it.
const (
	doorOn  = "on"
	doorOff = "off"
)

// DefaultDoorPort is beside those of the page and of other computers.
const DefaultDoorPort = 7424

// Host is what a browser names as the Host of a request.
func (d Door) Host() string { return strings.TrimPrefix(d.Origin, "https://") }

// Serve reports whether Tailscale serves the name, and so says who visits.
func (d Door) Serve() bool {
	name, _, _ := strings.Cut(d.Host(), ":")
	return strings.HasSuffix(name, ".ts.net")
}

// CheckDoor checks what a person typed, and writes the address as browsers do.
func CheckDoor(origin, owner string) (Door, error) {
	origin = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(origin)), "/")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsFunc(u.Host, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return Door{}, grantErr("--origin is the address that the phone opens: https:// and a name, such as https://box.example.ts.net")
	}
	d := Door{On: true, Origin: strings.TrimSuffix(origin, ":443"), Owner: strings.TrimSpace(owner), Port: DefaultDoorPort}
	if strings.ContainsFunc(d.Owner, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return Door{}, grantErr("--owner is a login as Tailscale shows it, such as you@example.com")
	}
	if d.Serve() && d.Owner == "" {
		return Door{}, grantErr("Tailscale says who opens an address of its own, so name yourself: --owner LOGIN, the login that Tailscale shows for you " +
			"(tailscale whois $(tailscale ip -4) prints it, and the app on the phone names the account)")
	}
	return d, nil
}

// LoadDoor reads the last decision.
func (b *GrantBook) LoadDoor(ctx context.Context) (Door, error) {
	q, ok, err := b.o.Store.LatestDecision(ctx, store.RequestDoor)
	if err != nil || !ok || q.Action != doorOn {
		return Door{}, err
	}
	port, owner, _ := strings.Cut(q.Role, " ")
	d := Door{On: true, Origin: q.Name, Owner: owner}
	d.Port, err = strconv.Atoi(port)
	return d, err
}

// SaveDoor stores the decision of a person at a terminal.
func (b *GrantBook) SaveDoor(ctx context.Context, d Door) error {
	now := b.o.Now()
	q := store.Request{ID: b.newID("q_"), Kind: store.RequestDoor, Action: doorOff, Created: now, DecidedAt: time.UnixMilli(now.UnixMilli())}
	if d.On {
		q.Action, q.Name, q.Role = doorOn, d.Origin, strings.TrimSpace(strconv.Itoa(d.Port)+" "+d.Owner)
	}
	return b.o.Store.RecordDecision(ctx, q)
}
