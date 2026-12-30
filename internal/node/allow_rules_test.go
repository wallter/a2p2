package node

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

var (
	ruleSelf  = strings.Repeat("a", 64)
	ruleOther = strings.Repeat("b", 64)
	ruleThird = strings.Repeat("c", 64)
	ruleNow   = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
)

func TestAllowTermsAPersonMayGive(t *testing.T) {
	t.Parallel()
	named := []string{ruleOther}
	for _, tc := range []struct {
		name string
		t    allowTerms
		want string
	}{
		{"paired with one computer", allowTerms{store.AllowPair, named, 0, 0}, ""},
		{"unbound pair", allowTerms{store.AllowPair, nil, 0, 0}, "one computer"},
		{"multiple paired computers", allowTerms{store.AllowPair, []string{ruleOther, ruleThird}, 0, 0}, "one computer"},
		{"a short-lived pair", allowTerms{store.AllowPair, named, 0, time.Hour}, "until stopped"},
		{"one unnamed machine for an hour", allowTerms{store.AllowRoom, nil, 1, time.Hour}, ""},
		{"unnamed for longer than an hour", allowTerms{store.AllowRoom, nil, 1, time.Hour + time.Second}, "needs the full id"},
		{"named for seven days", allowTerms{store.AllowRoom, named, 1, AllowMax}, ""},
		{"named for longer than seven days", allowTerms{store.AllowRoom, named, 1, AllowMax + time.Second}, "at most 7 days"},
		{"two named", allowTerms{store.AllowRoom, []string{ruleOther, ruleThird}, 2, AllowMax}, ""},
		{"one named, two places, for days", allowTerms{store.AllowRoom, named, 2, AllowMax}, "exactly those"},
		{"named twice", allowTerms{store.AllowRoom, []string{ruleOther, ruleOther}, 2, time.Hour}, "named twice"},
		{"a short id", allowTerms{store.AllowRoom, []string{"bbbbbbbb"}, 1, time.Hour}, "full id"},
		{"this machine", allowTerms{store.AllowRoom, []string{ruleSelf}, 1, time.Hour}, "own id"},
		{"too many machines", allowTerms{store.AllowRoom, nil, AllowMaxMachines + 1, time.Hour}, "1 to 5"},
		{"no machine", allowTerms{store.AllowRoom, nil, 0, time.Hour}, "1 to 5"},
		{"no time", allowTerms{store.AllowRoom, nil, 1, 0}, "some time"},
		{"a join that names the admin, for days", allowTerms{store.AllowJoin, named, 1, AllowMax}, ""},
		{"a join that names nobody, for a minute", allowTerms{store.AllowJoin, nil, 1, time.Minute}, "full id"},
		{"a join of two rooms", allowTerms{store.AllowJoin, named, 2, time.Minute}, "one room"},
		{"another kind", allowTerms{"files", named, 1, time.Minute}, "room or for a join"},
	} {
		err := checkAllowTerms(tc.t, ruleSelf)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

func ruleAllowance(kind string) store.Allowance {
	return store.Allowance{ID: "p1", Kind: kind, Room: "r", Machines: []string{ruleOther}, Places: 1,
		Net: NetworkOn, Listen: "0.0.0.0:7423", NetBase: "d1",
		Created: ruleNow.Add(-time.Hour), Seen: ruleNow.Add(-time.Minute), Expires: ruleNow.Add(time.Hour)}
}

func whyNot(t *testing.T, err error) string {
	t.Helper()
	var no *AllowRefused
	if err != nil && !errors.As(err, &no) {
		t.Fatalf("not a refusal by the rules: %v", err)
	}
	if no == nil {
		return ""
	}
	return no.Why
}

func TestAllowanceOver(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*store.Allowance)
		now  time.Time
		want string
	}{
		{"open", nil, ruleNow, ""},
		{"its last moment", nil, ruleNow.Add(time.Hour - time.Millisecond), ""},
		{"its end", nil, ruleNow.Add(time.Hour), store.EndedTime},
		{"a clock set forward", nil, ruleNow.AddDate(1, 0, 0), store.EndedTime},
		{"a clock corrected by a little", nil, ruleNow.Add(-time.Minute - AllowClockSlack), ""},
		{"a clock set back", nil, ruleNow.Add(-time.Minute - AllowClockSlack - time.Millisecond), store.EndedClock},
		{"used up", func(a *store.Allowance) { a.Used = 1 }, ruleNow, store.EndedUsed},
		{"stopped", func(a *store.Allowance) { a.Ended, a.Why = ruleNow, store.EndedStopped }, ruleNow, store.EndedStopped},
	} {
		a := ruleAllowance(store.AllowRoom)
		if tc.edit != nil {
			tc.edit(&a)
		}
		if got := allowanceOver(a, tc.now); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAllowApproveOnlyWhatThePermissionCovers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*store.AllowanceFacts, *roomFacts)
		want string
	}{
		{"all holds", func(*store.AllowanceFacts, *roomFacts) {}, ""},
		{"no machine named", func(f *store.AllowanceFacts, _ *roomFacts) { f.Allowance.Machines = nil }, ""},
		{"expired", func(f *store.AllowanceFacts, _ *roomFacts) { f.Now = ruleNow.Add(time.Hour) }, store.EndedTime},
		{"stopped", func(f *store.AllowanceFacts, _ *roomFacts) {
			f.Allowance.Ended, f.Allowance.Why = ruleNow, store.EndedStopped
		}, store.EndedStopped},
		{"clock set back", func(f *store.AllowanceFacts, _ *roomFacts) { f.Now = ruleNow.Add(-time.Hour) }, store.EndedClock},
		{"used up", func(f *store.AllowanceFacts, _ *roomFacts) { f.Allowance.Used = 1 }, store.EndedUsed},
		{"a permission to join", func(f *store.AllowanceFacts, _ *roomFacts) { f.Allowance.Kind = store.AllowJoin }, whyKind},
		{"an ordinary invite", func(f *store.AllowanceFacts, _ *roomFacts) { f.Invite.Allowance = "" }, whyNotInvite},
		{"an invite of another permission", func(f *store.AllowanceFacts, _ *roomFacts) { f.Invite.Allowance = "p0" }, whyNotInvite},
		{"an invite bound to another machine", func(f *store.AllowanceFacts, _ *roomFacts) { f.Invite.BoundKey = ruleThird }, whyNotDescribed},
		{"another room", func(f *store.AllowanceFacts, _ *roomFacts) { f.Request.Room, f.Invite.Room = "r2", "r2" }, whyOtherRoom},
		{"another machine", func(f *store.AllowanceFacts, _ *roomFacts) { f.Request.Node, f.Invite.BoundKey = ruleThird, ruleThird },
			whyMachine + ruleThird},
		{"an add that makes an admin", func(f *store.AllowanceFacts, _ *roomFacts) { f.Request.Action = ActionAdmitAdmin }, whyAction},
		{"an admin entry", func(f *store.AllowanceFacts, _ *roomFacts) { f.Request.Kind = string(core.EntryAdmin) }, whyAction},
		{"a promotion", func(f *store.AllowanceFacts, _ *roomFacts) { f.Request.Action = ActionPromote }, whyAction},
		{"a rejoin", func(f *store.AllowanceFacts, _ *roomFacts) { f.Request.Action = ActionRejoin }, whyAction},
		{"a removal", func(f *store.AllowanceFacts, _ *roomFacts) {
			f.Request.Kind, f.Request.Action = string(core.EntryRemove), ActionRemove
		}, whyAction},
		{"the admin role", func(f *store.AllowanceFacts, _ *roomFacts) { f.Invite.Role = RoleAdmin }, whyInviteTerms},
		{"earlier messages", func(f *store.AllowanceFacts, _ *roomFacts) { f.Request.History = true }, whyInviteTerms},
		{"a machine the log names", func(_ *store.AllowanceFacts, r *roomFacts) { r.Known = true }, whyKnown},
		{"a machine the store recorded", func(f *store.AllowanceFacts, _ *roomFacts) { f.Recorded = true }, whyKnown},
		{"a second admin", func(_ *store.AllowanceFacts, r *roomFacts) { r.SoleAdmin = false }, whySoleAdmin},
		{"not caught up", func(_ *store.AllowanceFacts, r *roomFacts) { r.CaughtUp = false }, whyNotCaughtUp},
	} {
		f := store.AllowanceFacts{Allowance: ruleAllowance(store.AllowRoom), Now: ruleNow,
			Invite: store.Invite{Allowance: "p1", Request: "q1", Room: "r", Role: RoleMember, BoundKey: ruleOther},
			Request: store.Request{ID: "q1", Kind: string(core.EntryAdd), Action: ActionAdmit, Room: "r", Node: ruleOther,
				Role: RoleMember}}
		r := roomFacts{SoleAdmin: true, CaughtUp: true}
		tc.edit(&f, &r)
		if got := whyNot(t, mayApprove(f, r)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAllowInviteAndOpenRules(t *testing.T) {
	t.Parallel()
	ok := store.AllowanceFacts{Allowance: ruleAllowance(store.AllowRoom), Now: ruleNow, Invite: store.Invite{Room: "r", Role: RoleMember}}
	for _, tc := range []struct {
		name string
		edit func(*store.AllowanceFacts)
		sole bool
		want string
	}{
		{"covered", func(*store.AllowanceFacts) {}, true, ""},
		{"another room", func(f *store.AllowanceFacts) { f.Invite.Room = "r2" }, true, whyOtherRoom},
		{"an admin", func(f *store.AllowanceFacts) { f.Invite.Role = RoleAdmin }, true, whyInviteTerms},
		{"history", func(f *store.AllowanceFacts) { f.Invite.History = true }, true, whyInviteTerms},
		{"one open for the one place", func(f *store.AllowanceFacts) { f.OpenInvites = 1 }, true, whyInviteOpen},
		{"one open, one of two places used", func(f *store.AllowanceFacts) {
			f.OpenInvites, f.Allowance.Places, f.Allowance.Used = 1, 2, 1
		}, true, whyInviteOpen},
		{"one open for two places", func(f *store.AllowanceFacts) { f.OpenInvites, f.Allowance.Places = 1, 2 }, true, ""},
		{"not the sole admin", func(*store.AllowanceFacts) {}, false, whySoleAdmin},
		{"over", func(f *store.AllowanceFacts) { f.Now = ruleNow.Add(2 * time.Hour) }, true, store.EndedTime},
	} {
		f := ok
		tc.edit(&f)
		if got := whyNot(t, mayInvite(f, tc.sole)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	a := ruleAllowance(store.AllowRoom)
	if whyNot(t, mayOpen(a, ruleOther, ruleNow)) != "" || whyNot(t, mayOpen(a, ruleThird, ruleNow)) != whyMachine+ruleThird ||
		whyNot(t, mayOpen(a, ruleOther, ruleNow.Add(time.Hour))) != store.EndedTime {
		t.Error("mayOpen")
	}
	a.Machines = nil
	if whyNot(t, mayOpen(a, ruleThird, ruleNow)) != "" {
		t.Error("a permission that names nobody refused a machine")
	}
}

func TestAllowNetworkOnceAsShownAndOnlyFromWhatWasShown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*store.AllowanceFacts)
		want string
	}{
		{"as shown", func(*store.AllowanceFacts) {}, ""},
		{"another port", func(f *store.AllowanceFacts) { f.Request.Name = "0.0.0.0:9" }, whyNetTerms},
		{"another state", func(f *store.AllowanceFacts) { f.Request.Action, f.Request.Name = NetworkOutbound, "" }, whyNetTerms},
		{"a proxy", func(f *store.AllowanceFacts) { f.Request.Draft = `{"proxy":"http://x:1"}` }, whyNetTerms},
		{"a second time", func(f *store.AllowanceFacts) { f.Allowance.NetRequest = "d2" }, whyNetUsed},
		{"after another decision", func(f *store.AllowanceFacts) { f.Decision = "d9" }, whyNetChanged},
		{"a permission without networking", func(f *store.AllowanceFacts) { f.Allowance.Net = "" }, whyNetNone},
		{"over", func(f *store.AllowanceFacts) { f.Now = ruleNow.Add(2 * time.Hour) }, store.EndedTime},
	} {
		f := store.AllowanceFacts{Allowance: ruleAllowance(store.AllowRoom), Now: ruleNow, Decision: "d1",
			Request: store.Request{Action: NetworkOn, Name: "0.0.0.0:7423"}}
		tc.edit(&f)
		if got := whyNot(t, mayNetwork(f)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAllowJoinOnlyFromTheNamedAdmin(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*store.AllowanceFacts, *Preview)
		want string
	}{
		{"covered", func(*store.AllowanceFacts, *Preview) {}, ""},
		{"another admin", func(_ *store.AllowanceFacts, p *Preview) { p.Admin = ruleThird }, whyAdmin + ruleThird},
		{"the admin role", func(_ *store.AllowanceFacts, p *Preview) { p.Role = RoleAdmin }, whyInviteTerms},
		{"history", func(_ *store.AllowanceFacts, p *Preview) { p.History = true }, whyInviteTerms},
		{"a room held already", func(_ *store.AllowanceFacts, p *Preview) { p.Member = true }, whyRejoin},
		{"another join in progress", func(f *store.AllowanceFacts, _ *Preview) { f.Joining = true }, whyJoining},
		{"a permission for a room", func(f *store.AllowanceFacts, _ *Preview) { f.Allowance.Kind = store.AllowRoom }, whyKind},
	} {
		f := store.AllowanceFacts{Allowance: ruleAllowance(store.AllowJoin), Now: ruleNow}
		p := Preview{Admin: ruleOther, Role: RoleMember}
		tc.edit(&f, &p)
		if got := whyNot(t, mayJoin(f, p)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAllowNetworkTakenBackOnlyWhenUnused(t *testing.T) {
	t.Parallel()
	ended := func() store.NetworkTaken {
		a := ruleAllowance(store.AllowRoom)
		a.Ended, a.Why, a.NetRequest = ruleNow, store.EndedTime, "d2"
		return store.NetworkTaken{Allowance: a, Decision: "d2"}
	}
	for _, tc := range []struct {
		name string
		edit func(*store.NetworkTaken)
		want bool
	}{
		{"ended unused", func(*store.NetworkTaken) {}, true},
		{"still open", func(x *store.NetworkTaken) { x.Allowance.Ended = time.Time{} }, false},
		{"used", func(x *store.NetworkTaken) { x.Allowance.Used = 1 }, false},
		{"decided again by the person", func(x *store.NetworkTaken) { x.Decision = "d3" }, false},
		{"it turned nothing on", func(x *store.NetworkTaken) { x.Allowance.NetRequest, x.Decision = "", "" }, false},
		{"taken back already", func(x *store.NetworkTaken) { x.Allowance.NetOff = "d3" }, false},
		{"a join still waits", func(x *store.NetworkTaken) { x.Until = ruleNow.Add(time.Minute) }, false},
		{"that join waits no longer", func(x *store.NetworkTaken) { x.Until = ruleNow }, true},
		{"another permission needs it", func(x *store.NetworkTaken) { x.Needed = true }, false},
	} {
		x := ended()
		tc.edit(&x)
		if got := mayTakeBack(x, ruleNow); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestPairRequiresThePinnedPeerAndOrdinaryMembershipWithHistory(t *testing.T) {
	t.Parallel()
	a := store.Allowance{ID: store.PairIDPrefix + "id", Kind: store.AllowPair, Machines: []string{ruleOther}, Created: ruleNow, Expires: time.Unix(0, 0), Used: 9}
	f := store.AllowanceFacts{Allowance: a, Now: ruleNow.Add(365 * 24 * time.Hour), OpenInvites: 4,
		Invite:  store.Invite{Allowance: a.ID, Request: "q", Room: "r", Role: RoleMember, History: true, BoundKey: ruleOther},
		Request: store.Request{ID: "q", Kind: string(core.EntryAdd), Action: ActionAdmit, Room: "r", Node: ruleOther, Role: RoleMember, History: true}}
	r := roomFacts{SoleAdmin: true, CaughtUp: true}
	p := Preview{Admin: ruleOther, Role: RoleMember, History: true}
	for _, err := range []error{mayInvite(f, true), mayOpen(a, ruleOther, f.Now), mayApprove(f, r), mayJoin(f, p), mayUse(f, store.AllowJoin)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if mayNetwork(f) == nil || mayInvite(f, false) == nil || mayOpen(a, ruleThird, f.Now) == nil || mayDial(f, ruleThird) == nil {
		t.Fatal("pairing widened networking, administration or peer scope")
	}
	for _, tc := range []struct {
		role    string
		history bool
	}{{RoleMember, false}, {RoleAdmin, true}, {RoleAdmin, false}} {
		bad := f
		bad.Invite.Role, bad.Invite.History = tc.role, tc.history
		if mayInvite(bad, true) == nil || mayApprove(bad, r) == nil {
			t.Errorf("bad invite: %+v", tc)
		}
		bad = f
		bad.Request.Role, bad.Request.History = tc.role, tc.history
		if mayApprove(bad, r) == nil {
			t.Errorf("bad request: %+v", tc)
		}
		if mayJoin(f, Preview{Admin: ruleOther, Role: tc.role, History: tc.history}) == nil || joinedAs(store.Join{Allowance: a.ID}, tc.role, tc.history) == "" {
			t.Errorf("bad join: %+v", tc)
		}
	}
	if joinedAs(store.Join{Allowance: a.ID}, RoleMember, true) != "" || joinedAs(store.Join{Allowance: "p_setup"}, RoleMember, true) == "" {
		t.Fatal("mixed up pair and setup join terms")
	}
	wrong := f
	wrong.Invite.BoundKey, wrong.Request.Node = ruleThird, ruleThird
	if mayApprove(wrong, r) == nil {
		t.Fatal("admitted a different peer")
	}
	wrong = f
	wrong.Request.Room, wrong.Invite.Room = LocalLabel, LocalLabel
	if mayInvite(wrong, true) == nil || mayApprove(wrong, r) == nil {
		t.Fatal("admitted a peer to the local room")
	}
	f.OpenInvites = 5
	if mayInvite(f, true) == nil {
		t.Fatal("sixth pending invitation allowed")
	}
	f.OpenInvites = 0
	f.Allowance.Ended, f.Allowance.Why = ruleNow, store.EndedStopped
	if mayInvite(f, true) == nil || mayOpen(f.Allowance, ruleOther, f.Now) == nil || mayApprove(f, r) == nil || mayJoin(f, p) == nil || mayUse(f, store.AllowJoin) == nil {
		t.Fatal("stopped pair granted permission")
	}
}
