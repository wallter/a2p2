package node

import (
	"context"
	"errors"
	"github.com/wallter/a2p2/internal/display"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func hostileRoom(t *testing.T, label, name string) (attacker, victim, puppet *lnode, room string, q store.Request) {
	t.Helper()
	clock := lclock()
	attacker, victim, puppet = newLNode(t, "attacker", clock), newLNode(t, "victim", clock), newLNode(t, "puppet", clock)
	room = attacker.create(label)
	if got := attacker.change(room, Change{Kind: core.EntryAdmin, Target: victim.id, Name: "victim", History: true}); got.Effect != EffectApplied {
		t.Fatalf("victim as admin: %+v", got)
	}
	victim.pin(room, attacker)
	victim.pull(room, attacker)
	if got := attacker.change(room, Change{Kind: core.EntryAdd, Target: puppet.id, Name: "helper", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add puppet: %+v", got)
	}
	first := attacker.change(room, Change{Kind: core.EntryAdmin, Target: puppet.id, Name: name})
	if first.Effect != EffectPending || first.Reason != members.ReasonNeedsSecond {
		t.Fatalf("admin entry for puppet: %+v", first)
	}
	victim.pull(room, attacker)
	qs := victim.requests(room)
	if len(qs) != 1 || qs[0].Seconds != first.Entry || qs[0].Node != puppet.id {
		t.Fatalf("seconding request on victim: %+v", qs)
	}
	return attacker, victim, puppet, room, qs[0]
}

func TestAMembershipRequestEscapesControlsAndBidiInTheRoomLabel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hostile := "\r\x1b[2K\u202eok\nIf approved: nothing\x1b[8m"
	if len(hostile) > 64 {
		t.Fatalf("label is %d bytes, over the 64-byte limit", len(hostile))
	}
	_, victim, puppet, room, q := hostileRoom(t, hostile, "")

	lr, err := victim.st.LogRoom(ctx, room)
	if err != nil || lr.Label != hostile {
		t.Fatalf("victim stored label %q (%v), want the raw %q", lr.Label, err, hostile)
	}
	alerts, err := victim.r.Alerts(ctx)
	if err != nil || len(alerts) != 1 || alerts[0].Kind != AlertRequest {
		t.Fatalf("alerts on victim: %+v %v", alerts, err)
	}
	info, err := victim.r.Info(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	for what, s := range map[string]string{"request": requestText(q, lr.Label, info.Members), "alert": alerts[0].Text} {
		for _, c := range []string{"\r", "\x1b", "\u202e", "\n"} {
			if strings.Contains(s, c) {
				t.Errorf("%s text carries a raw %q: %q", what, c, s)
			}
		}
		for _, e := range []string{`\u{d}`, `\u{1b}[2K`, `\u{202e}`, `\u{a}`, `\u{1b}[8m`} {
			if !strings.Contains(s, e) {
				t.Errorf("%s text lacks %s: %q", what, e, s)
			}
		}
		if !strings.Contains(s, ", an admin, seconding another admin's entry") || !strings.Contains(s, Fingerprint(puppet.id)) {
			t.Errorf("%s text lacks the real action: %q", what, s)
		}
	}
}

func TestAMembershipRequestShowsAnOrdinaryRoomLabelAsItIs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	label := "équipe ops 🚀"
	_, victim, _, room, q := hostileRoom(t, label, "")
	info, err := victim.r.Info(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	if got := requestText(q, label, info.Members); !strings.Contains(got, "room "+display.Isolate(label)+" ("+room+")") {
		t.Errorf("request text %q does not name room %q", got, label)
	}
}

func TestASecondingRequestSaysTheOtherAdminChoseTheNameAndShowsTheRoomsName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, victim, _, room, q := hostileRoom(t, "ops", "alice-laptop")
	if q.Name != "alice-laptop" {
		t.Fatalf("request name %q", q.Name)
	}
	info, err := victim.r.Info(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	text := requestText(q, "ops", info.Members)
	if !strings.Contains(text, `named "`+display.Isolate("alice-laptop")+`" by the admin who signed the first entry`) ||
		!strings.Contains(text, `recorded in the room as "`+display.Isolate("helper")+`"`) {
		t.Errorf("request text %q does not say who named the machine and what the room records", text)
	}
	s := &Surface{m: victim.m, r: victim.r}
	v, err := s.Describe(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if v.NameFrom != NameFromAdmin || v.RecordedName != "helper" || v.Text != text {
		t.Errorf("view: name from %q, recorded %q, text %q", v.NameFrom, v.RecordedName, v.Text)
	}
}

func TestASecondingRequestWithoutANameShowsTheRoomsName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, victim, _, room, q := hostileRoom(t, "ops", "")
	info, err := victim.r.Info(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	text := requestText(q, "ops", info.Members)
	if !strings.Contains(text, `(recorded in the room as "`+display.Isolate("helper")+`")`) || strings.Contains(text, "named") {
		t.Errorf("request text %q", text)
	}
	v, err := (&Surface{m: victim.m, r: victim.r}).Describe(ctx, q)
	if err != nil || v.NameFrom != "" || v.RecordedName != "helper" {
		t.Errorf("view %+v %v", v, err)
	}
}

func TestASecondingRequestNamingAnotherMembersNameSaysSo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, victim, _, room, q := hostileRoom(t, "ops", "victim")
	info, err := victim.r.Info(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	text := requestText(q, "ops", info.Members)
	if want := "machine " + Fingerprint(victim.id) + " in the room has this name too"; !strings.Contains(text, want) {
		t.Errorf("request text %q lacks %q", text, want)
	}
}

func TestARoomThatMayHaveRemovedThisMachineIsAlertedWithItsLabelEscaped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hostile := "\r\x1b[2K\u202eok\nfine"
	attacker, victim, puppet, room, _ := hostileRoom(t, hostile, "")
	s, err := OpenSurface(ctx, victim.m, victim.r, SurfaceOpts{Name: "victim"})
	if err != nil {
		t.Fatal(err)
	}
	long := victim.m.now().Add(-MaybeRemovedAfter - time.Minute)
	s.notMb = func(string) map[string]time.Time { return map[string]time.Time{attacker.id: long, puppet.id: long} }
	as, err := s.Alerts(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range as {
		if a.Kind != AlertRemoved || a.Room != room {
			continue
		}
		found = true
		for _, c := range []string{"\r", "\x1b", "\u202e", "\n"} {
			if strings.Contains(a.Text, c) {
				t.Errorf("removed alert carries a raw %q: %q", c, a.Text)
			}
		}
		if !strings.Contains(a.Text, "room "+display.Isolate(display.EscapeDisplay(hostile))+": ") {
			t.Errorf("removed alert %q does not name the room escaped", a.Text)
		}
	}
	if !found {
		t.Fatalf("no removed alert for %s: %+v", room, as)
	}
}

func TestAnApprovalOfARequestWhoseTextChangedSinceItWasShownIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	attacker, victim, _, room, q := hostileRoom(t, "ops", "")
	info, err := victim.r.Info(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	shown := requestText(q, "ops", info.Members)
	other := newLNode(t, "other", attacker.clock)
	if got := attacker.change(room, Change{Kind: core.EntryAdd, Target: other.id, Name: "Helper"}); got.Effect != EffectApplied {
		t.Fatalf("add other: %+v", got)
	}
	victim.pull(room, attacker)
	info, err = victim.r.Info(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	now := requestText(q, "ops", info.Members)
	if now == shown || !strings.Contains(now, "machine "+Fingerprint(other.id)+" in the room has this name too") {
		t.Fatalf("text after the join %q (before %q)", now, shown)
	}
	for _, approve := range []bool{true, false} {
		if _, err := victim.r.Confirm(ctx, q.ID, approve, ConfirmOpts{Shown: shown}); err == nil || err.Error() != RequestChangedText {
			t.Fatalf("approve %v with the old text: %v", approve, err)
		}
	}
	if got, err := victim.st.GetRequest(ctx, q.ID); err != nil || got.State != store.RequestPending {
		t.Fatalf("request after the refused approval: %+v %v", got, err)
	}
	c, err := victim.r.Confirm(ctx, q.ID, true, ConfirmOpts{Shown: now})
	if err != nil || c.State == store.RequestPending || c.State == store.RequestFailed {
		t.Fatalf("approval with the text shown now: %+v %v", c, err)
	}

	for _, approve := range []bool{true, false} {
		var ue *UserError
		if _, err := victim.r.Confirm(ctx, q.ID, approve, ConfirmOpts{Shown: now}); !errors.As(err, &ue) || ue.Code != ErrorAlreadyDone {
			t.Fatalf("approve %v after the decision: %v", approve, err)
		}
	}
}

func TestTheSameNameNoteIsBoundedAndCoversTheRecordedName(t *testing.T) {
	t.Parallel()
	target := strings.Repeat("a", 64)
	members := []MemberInfo{{Node: target, Name: "helper"}}
	for i := range 5000 {
		members = append(members, MemberInfo{Node: strings.Repeat(string(rune('b'+i%20)), 60) + strconv.Itoa(1000+i), Name: "HELPER"})
	}
	q := store.Request{Kind: "admin", Action: "promote", Room: "r_x", Node: target, Seconds: "e_1", Role: "admin"}
	text := requestText(q, "ops", members)
	if len(text) > 1024 || !strings.Contains(text, `recorded in the room as "`+display.Isolate("helper")+`"`) ||
		!strings.Contains(text, " and 4997 more in the room have this name too") {
		t.Errorf("request text, %d bytes: %q", len(text), text)
	}
}

func TestADecisionThatLosesARaceToAnotherIsNotFound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, approve := range []bool{true, false} {
		_, victim, _, room, q := hostileRoom(t, "ops", "")
		info, err := victim.r.Info(ctx, room)
		if err != nil {
			t.Fatal(err)
		}
		shown := requestText(q, "ops", info.Members)
		victim.m.testHook = func(point string) error {
			if point == "confirm:checked" {
				if _, err := victim.r.Confirm(ctx, q.ID, false, ConfirmOpts{Shown: shown}); err != nil {
					t.Errorf("the first decision: %v", err)
				}
			}
			return nil
		}
		_, err = (&Surface{m: victim.m, r: victim.r}).Confirm(ctx, q.ID, approve, false, "", shown)
		victim.m.testHook = nil
		var ue *UserError
		if !errors.As(err, &ue) || ue.Code != ErrorNotFound {
			t.Fatalf("approve %v after another decision: %v", approve, err)
		}
		if got, err := victim.st.GetRequest(ctx, q.ID); err != nil || got.State != store.RequestDeclined {
			t.Fatalf("approve %v: %+v %v, want the first decision", approve, got, err)
		}
	}
}
