package node

import (
	"net"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const (
	AllowDefault = time.Hour

	AllowUnnamedMax = time.Hour

	AllowMax = 7 * 24 * time.Hour

	AllowMaxMachines = 5

	AllowInviteTTL = 10 * time.Minute

	AllowClockSlack = 2 * time.Minute
)

type allowTerms struct {
	Kind     string
	Machines []string
	Places   int
	Lasts    time.Duration
}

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
	case t.Kind == store.AllowPair:
		if len(t.Machines) != 1 || t.Places != 0 || t.Lasts != 0 {
			return userErr("a pairing names one computer by its full id and lasts until stopped")
		}
		return nil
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

func allowanceOver(a store.Allowance, now time.Time) string {
	switch {
	case !a.Open():
		return a.Why
	case a.Kind == store.AllowPair:
		if len(a.Machines) != 1 || !core.ValidNode(a.Machines[0]) {
			return whyKind
		}
		return ""
	case now.Before(a.Seen.Add(-AllowClockSlack)):
		return store.EndedClock
	case !now.Before(a.Expires):
		return store.EndedTime
	case a.Used >= a.Places:
		return store.EndedUsed
	}
	return ""
}

type AllowRefused struct{ Why string }

func (e *AllowRefused) Error() string { return "not covered by the permission: " + e.Why }

func uncovered(why string) error { return &AllowRefused{why} }

const (
	whyKind         = "it is for something else"
	whyOtherRoom    = "it is for another room"
	whyNetUsed      = "networking was turned on under it already"
	whyNetNone      = "it does not cover networking"
	whyNetChanged   = "networking was decided again since it was given"
	whyNetTerms     = "it covers other networking terms"
	whyInviteOpen   = "an invite for each free place is open; it can be used, or expires 10 minutes after it was made"
	whyInviteTerms  = "it covers only an ordinary member, without earlier messages"
	whyPairTerms    = "pairing covers only an ordinary member with earlier messages"
	whyPairOpen     = "five invites to this computer are open already"
	whyNotInvite    = "the invite was not made under it"
	whyAction       = "it lets in a new ordinary member and nothing else"
	whyMachine      = "a computer it does not name used the invite: "
	whyKnown        = "the computer is, or was, a member of the room"
	whySoleAdmin    = "this computer is not the room's only admin"
	whyNotCaughtUp  = "this computer has not caught up with the room's log"
	whyAdmin        = "the invite is from a computer it does not name: "
	whyJoining      = "a join under it is in progress"
	whyRejoin       = "this computer is a member of the room already"
	whyNotDescribed = "the request is not the one the invite raised"
)

const ReasonGaveMore = "the role or history granted by the admin machine differs from the permission"

func mayUse(f store.AllowanceFacts, kind string) error {
	if why := allowanceOver(f.Allowance, f.Now); why != "" {
		return uncovered(why)
	}
	if f.Allowance.Kind == store.AllowPair && (kind == store.AllowRoom || kind == store.AllowJoin) {
		return nil
	}
	if f.Allowance.Kind != kind {
		return uncovered(whyKind)
	}
	return nil
}

func mayNetwork(f store.AllowanceFacts) error {
	a, q := f.Allowance, f.Request
	if err := mayUse(f, a.Kind); err != nil {
		return err
	}
	switch {
	case a.Kind == store.AllowPair || a.Net == "":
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

func mayInvite(f store.AllowanceFacts, soleAdmin bool) error {
	a, inv := f.Allowance, f.Invite
	if err := mayUse(f, store.AllowRoom); err != nil {
		return err
	}
	switch {
	case !coveredRoom(a, inv.Room):
		return uncovered(whyOtherRoom)
	case !coveredMember(a, inv.Role, inv.History):
		return inviteTermsError(a)
	case !soleAdmin:
		return uncovered(whySoleAdmin)
	case a.Kind == store.AllowPair:
		if f.OpenInvites >= 5 {
			return uncovered(whyPairOpen)
		}
	case f.OpenInvites >= a.Places-a.Used:
		return uncovered(whyInviteOpen)
	}
	return nil
}

func mayOpen(a store.Allowance, machine string, now time.Time) error {
	if why := allowanceOver(a, now); why != "" {
		return uncovered(why)
	}
	if len(a.Machines) > 0 && !slices.Contains(a.Machines, machine) {
		return uncovered(whyMachine + machine)
	}
	return nil
}

type roomFacts struct {
	SoleAdmin bool
	CaughtUp  bool
	Known     bool
}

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
	case !coveredRoom(a, q.Room):
		return uncovered(whyOtherRoom)
	case q.Kind != string(core.EntryAdd) || q.Action != ActionAdmit:
		return uncovered(whyAction)
	case !coveredMember(a, q.Role, q.History) || !coveredMember(a, inv.Role, inv.History):
		return inviteTermsError(a)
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

func mayDial(f store.AllowanceFacts, admin string) error {
	if err := mayUse(f, store.AllowJoin); err != nil {
		return err
	}
	switch {
	case !slices.Contains(f.Allowance.Machines, admin):
		return uncovered(whyAdmin + admin)
	case f.Joining:
		return uncovered(whyJoining)
	}
	return nil
}

func netServes(now, want Network) bool {
	return (want.State != NetworkOn || now.State == NetworkOn) && (want.Listen == "" || now.Listen == want.Listen)
}

func coveredRoom(a store.Allowance, room string) bool {
	if a.Kind == store.AllowPair {
		// Surface.allowRoom checks the resolved ID against this machine's local room.
		return room != "" && room != LocalLabel
	}
	return room == a.Room
}

func coveredMember(a store.Allowance, role string, history bool) bool {
	return role == RoleMember && history == (a.Kind == store.AllowPair)
}

func inviteTermsError(a store.Allowance) error {
	if a.Kind == store.AllowPair {
		return uncovered(whyPairTerms)
	}
	return uncovered(whyInviteTerms)
}

func joinedAs(jn store.Join, role string, history bool) string {
	if jn.Allowance == "" || role == RoleMember && history == strings.HasPrefix(jn.Allowance, store.PairIDPrefix) {
		return ""
	}
	return ReasonGaveMore
}

func mayJoin(f store.AllowanceFacts, p Preview) error {
	if err := mayDial(f, p.Admin); err != nil {
		return err
	}
	switch {
	case p.Member:
		return uncovered(whyRejoin)
	case !coveredMember(f.Allowance, p.Role, p.History):
		return inviteTermsError(f.Allowance)
	}
	return nil
}

func mayTakeBack(x store.NetworkTaken, now time.Time) bool {
	a := x.Allowance
	return !a.Open() && a.Used == 0 && a.NetRequest != "" && a.NetOff == "" && a.NetRequest == x.Decision &&
		!x.Needed && !now.Before(x.Until)
}

func CheckListen(listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || strings.ContainsAny(host, " /") {
		return userErr("listen on host:port, for example 0.0.0.0:7423")
	}
	return nil
}
