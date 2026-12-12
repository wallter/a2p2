package node

// The rules of setup permissions (D98), and nothing else: pure functions
// over plain values, so that what an agent may do while no person is there
// can be read, and tested, in one place. The store calls them inside the
// transaction that does the act (store.Under); allow.go gathers the facts.

import (
	"net"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Limits of a permission. They are fixed, not configured: a setting would
// let a program change them without a person seeing it.
const (
	// AllowDefault is how long a permission lasts when no time is given.
	AllowDefault = time.Hour
	// AllowUnnamedMax is the longest one that does not name the machines
	// that may join: whoever holds an invite gets in under it.
	AllowUnnamedMax = time.Hour
	// AllowMax is the longest permission.
	AllowMax = 7 * 24 * time.Hour
	// AllowMaxMachines is the most machines one permission lets in.
	AllowMaxMachines = 5
	// AllowInviteTTL is how long an invite made under one is valid: an
	// agent uses it at once, and one that leaks is short-lived.
	AllowInviteTTL = 10 * time.Minute
	// AllowClockSlack is how far the clock may run behind the latest time
	// seen before the permission ends: a time service corrects a clock by
	// seconds, so more is a clock set back.
	AllowClockSlack = 2 * time.Minute
)

// allowTerms are a permission as a person asks for it.
type allowTerms struct {
	Kind     string
	Machines []string
	Places   int
	Lasts    time.Duration
}

// checkAllowTerms refuses a permission no person may give. self is this
// machine's id.
func checkAllowTerms(t allowTerms, self string) error {
	seen := map[string]bool{}
	for _, m := range t.Machines {
		switch {
		case !core.ValidNode(m):
			return userErr("a machine is named by its full id, %d hex digits: a2p2 status --fingerprint there shows it", len(self))
		case m == self:
			return userErr("that is this computer's own id; name the other computer's")
		case seen[m]:
			return userErr("a machine is named twice")
		}
		seen[m] = true
	}
	switch {
	case t.Lasts <= 0:
		return userErr("a permission lasts some time, for example 1h")
	case t.Lasts > AllowMax:
		return userErr("a permission lasts at most 7 days")
	case t.Kind == store.AllowJoin && len(t.Machines) != 1:
		return userErr("name the one computer whose invite may be accepted, by its full id: a2p2 status --fingerprint there shows it")
	case t.Kind == store.AllowJoin && t.Places != 1:
		return userErr("a permission to join is for one room")
	case t.Kind == store.AllowJoin:
		return nil
	case t.Kind != store.AllowRoom:
		return userErr("a permission is for a room or for a join")
	case t.Places < 1 || t.Places > AllowMaxMachines:
		return userErr("a permission lets in 1 to %d computers", AllowMaxMachines)
	case len(t.Machines) > 0 && len(t.Machines) != t.Places:
		return userErr("a permission that names its computers is for exactly those")
	case len(t.Machines) == 0 && t.Lasts > AllowUnnamedMax:
		return userErr("longer than one hour needs the full id of every computer that may join: " +
			"a2p2 status --fingerprint there shows it")
	}
	return nil
}

// allowanceOver says why a is over at now, "" while it is not.
func allowanceOver(a store.Allowance, now time.Time) string {
	switch {
	case !a.Open():
		return a.Why
	case now.Before(a.Seen.Add(-AllowClockSlack)):
		return store.EndedClock
	case !now.Before(a.Expires):
		return store.EndedTime
	case a.Used >= a.Places:
		return store.EndedUsed
	}
	return ""
}

// AllowRefused is why an act is not covered by the permission it named.
type AllowRefused struct{ Why string }

func (e *AllowRefused) Error() string { return "not covered by the permission: " + e.Why }

func uncovered(why string) error { return &AllowRefused{why} }

// Why a permission does not cover an act.
const (
	whyKind         = "it is for something else"
	whyOtherRoom    = "it is for another room"
	whyNetUsed      = "networking was turned on under it already"
	whyNetNone      = "it does not cover networking"
	whyNetChanged   = "networking was decided again since it was given"
	whyNetTerms     = "it covers other networking terms"
	whyInviteOpen   = "an invite for each free place is open; it can be used, or expires 10 minutes after it was made"
	whyInviteTerms  = "it covers only an ordinary member, without earlier messages"
	whyNotInvite    = "the invite was not made under it"
	whyAction       = "it lets in a new ordinary member and nothing else"
	whyMachine      = "a computer it does not name used the invite: "
	whyKnown        = "the computer is, or was, a member of the room"
	whySoleAdmin    = "this computer is not the room's only admin"
	whyNotCaughtUp  = "this computer has not caught up with the room's log"
	whyAdmin        = "the invite is from a computer it does not name: "
	whyJoining      = "a join under it is in progress"
	whyLink         = "the invite carries an https:// link address"
	whyRejoin       = "this computer is a member of the room already"
	whyNotDescribed = "the request is not the one the invite raised"
)

// ReasonGaveMore is why a join under a permission ended although the admin
// machine signed it.
const ReasonGaveMore = "the admin machine gave this computer more than the permission covers, which is an ordinary member without earlier messages"

// mayUse are the checks every act has in common.
func mayUse(f store.AllowanceFacts, kind string) error {
	if why := allowanceOver(f.Allowance, f.Now); why != "" {
		return uncovered(why)
	}
	if f.Allowance.Kind != kind {
		return uncovered(whyKind)
	}
	return nil
}

// mayNetwork: networking may be turned on as q says, once, as shown, and
// only while the decision in force is the one the person saw.
func mayNetwork(f store.AllowanceFacts) error {
	a, q := f.Allowance, f.Request
	if err := mayUse(f, a.Kind); err != nil {
		return err
	}
	switch {
	case a.Net == "":
		return uncovered(whyNetNone)
	case a.NetRequest != "":
		return uncovered(whyNetUsed)
	case f.Decision != a.NetBase:
		return uncovered(whyNetChanged)
	case q.Action != a.Net || q.Name != a.Listen || q.Draft != "":
		return uncovered(whyNetTerms)
	}
	return nil
}

// mayInvite: an invite for the room, for an ordinary member without
// history, while a place is free for it.
func mayInvite(f store.AllowanceFacts, soleAdmin bool) error {
	a, inv := f.Allowance, f.Invite
	if err := mayUse(f, store.AllowRoom); err != nil {
		return err
	}
	switch {
	case inv.Room != a.Room:
		return uncovered(whyOtherRoom)
	case !ordinary(inv.Role, inv.History) || inv.Code != "":
		return uncovered(whyInviteTerms)
	case !soleAdmin:
		return uncovered(whySoleAdmin)
	case f.OpenInvites >= a.Places-a.Used:
		return uncovered(whyInviteOpen)
	}
	return nil
}

// mayOpen: machine, the key the connection proved, may open an invite made
// under a, before the invite is bound to it.
func mayOpen(a store.Allowance, machine string, now time.Time) error {
	if why := allowanceOver(a, now); why != "" {
		return uncovered(why)
	}
	if len(a.Machines) > 0 && !slices.Contains(a.Machines, machine) {
		return uncovered(whyMachine + machine)
	}
	return nil
}

// roomFacts is the room as this machine holds it while it decides.
type roomFacts struct {
	SoleAdmin bool // this machine is the room's only admin
	CaughtUp  bool // it may sign (Rooms.maySign)
	Known     bool // an entry of the log names the machine already
}

// mayApprove: the join f.Request, raised by f.Invite, may be approved with
// no person there. The invite's expiry is checked by the store itself, as
// for a person (store.ErrInviteExpired).
func mayApprove(f store.AllowanceFacts, room roomFacts) error {
	a, q, inv := f.Allowance, f.Request, f.Invite
	if err := mayUse(f, store.AllowRoom); err != nil {
		return err
	}
	switch {
	case inv.Allowance != a.ID:
		return uncovered(whyNotInvite)
	case inv.Request != q.ID || inv.BoundKey != q.Node || inv.Room != q.Room:
		return uncovered(whyNotDescribed)
	case q.Room != a.Room:
		return uncovered(whyOtherRoom)
	case q.Kind != string(core.EntryAdd) || q.Action != ActionAdmit:
		return uncovered(whyAction)
	case !ordinary(q.Role, q.History) || !ordinary(inv.Role, inv.History):
		return uncovered(whyInviteTerms)
	case len(a.Machines) > 0 && !slices.Contains(a.Machines, q.Node):
		return uncovered(whyMachine + q.Node)
	case room.Known || f.Recorded:
		return uncovered(whyKnown)
	case !room.SoleAdmin:
		return uncovered(whySoleAdmin)
	case !room.CaughtUp:
		return uncovered(whyNotCaughtUp)
	}
	return nil
}

// mayDial: an invite from admin, the machine its token names, may be
// opened: checked before anything is dialled.
func mayDial(f store.AllowanceFacts, admin string, links int) error {
	if err := mayUse(f, store.AllowJoin); err != nil {
		return err
	}
	switch {
	case !slices.Contains(f.Allowance.Machines, admin):
		return uncovered(whyAdmin + admin)
	case links > 0:
		return uncovered(whyLink)
	case f.Joining:
		return uncovered(whyJoining)
	}
	return nil
}

// netServes: networking as it is, now, does what want asks for; what want
// leaves empty is anything. A machine that listens dials out as well.
func netServes(now, want Network) bool {
	return (want.State != NetworkOn || now.State == NetworkOn) && (want.Listen == "" || now.Listen == want.Listen)
}

// ordinary: the role and history permission of an ordinary member, the only
// ones given or taken under a permission.
func ordinary(role string, history bool) bool { return role == RoleMember && !history }

// joinedAs judges what the room's log gives this machine once join jn is
// signed, which may be more than the preview said. "" allows it.
func joinedAs(jn store.Join, role string, history bool) string {
	if jn.Allowance == "" || ordinary(role, history) {
		return ""
	}
	return ReasonGaveMore
}

// mayJoin: the previewed room may be accepted.
func mayJoin(f store.AllowanceFacts, p Preview, links int) error {
	if err := mayDial(f, p.Admin, links); err != nil {
		return err
	}
	switch {
	case p.Member:
		return uncovered(whyRejoin)
	case !ordinary(p.Role, p.History):
		return uncovered(whyInviteTerms)
	}
	return nil
}

// mayTakeBack: networking goes back to off, because the permission that
// turned it on ended unused, nobody decided anything about networking
// since, and nothing that began under it needs it.
func mayTakeBack(x store.NetworkTaken, now time.Time) bool {
	a := x.Allowance
	return !a.Open() && a.Used == 0 && a.NetRequest != "" && a.NetOff == "" && a.NetRequest == x.Decision &&
		!x.Needed && !now.Before(x.Until)
}

// checkListen says why listen is not an address to listen on.
func checkListen(listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || strings.ContainsAny(host, " /") {
		return userErr("listen on host:port, for example 0.0.0.0:7423")
	}
	return nil
}
