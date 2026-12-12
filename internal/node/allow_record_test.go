package node

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Test 5 of the review: after seven days away everything is still shown,
// in status and as alerts, until dismissed, and what happens after a
// dismissal is shown again.
func TestAllowRecordIsShownUntilDismissed(t *testing.T) {
	clock, _, a, b, room := allowPair(t)
	ctx := context.Background()
	other := a.create("other")
	pa, _ := ready(t, a, b, room)
	unused := a.give(AllowAsk{Room: other})
	alerts := func() (ids []string, text string) {
		t.Helper()
		as, err := a.s.Alerts(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range as {
			if x.Kind == AlertPermission {
				ids, text = append(ids, x.ID), text+x.Text+"\n"
			}
		}
		return ids, text
	}
	if ids, _ := alerts(); !slices.Equal(ids, []string{unused.ID, pa.ID}) {
		t.Fatalf("new permissions are not announced: %v", ids)
	}
	if err := a.s.DismissAllow(ctx, pa.ID, a.record(pa.ID).Rev); err != nil {
		t.Fatal(err)
	}
	if ids, _ := alerts(); !slices.Equal(ids, []string{unused.ID}) {
		t.Fatalf("after a dismissal: %v", ids)
	}
	stale := a.record(pa.ID).Rev
	tok := a.allowedInvite(room)
	if ids, _ := alerts(); len(ids) != 2 {
		t.Fatalf("an invite made after a dismissal is not shown: %v", ids)
	}
	if o, err := b.allowedJoin(tok); err != nil || o.State != JoinStateSigned {
		t.Fatalf("join: %+v %v", o, err)
	}
	*clock = clock.Add(7 * 24 * time.Hour)
	a.again()
	if err := a.s.DismissAllow(ctx, pa.ID, stale); err != nil { // a page that showed the record before the join
		t.Fatal(err)
	}
	ids, text := alerts()
	if !slices.Equal(ids, []string{unused.ID, pa.ID}) {
		t.Fatalf("after seven days: %v", ids)
	}
	for _, w := range []string{b.id, "listens on 0.0.0.0:7423", "not used", store.EndedTime, store.EndedUsed} {
		if !strings.Contains(text, w) {
			t.Errorf("the alerts lack %q:\n%s", w, text)
		}
	}
	st, err := a.s.Status(ctx)
	if err != nil || len(st.Allowances) != 2 {
		t.Fatalf("status: %+v %v", st.Allowances, err)
	}
	for _, id := range ids {
		if err := a.s.DismissAllow(ctx, id, a.record(id).Rev); err != nil {
			t.Fatal(err)
		}
	}
	if ids, _ := alerts(); len(ids) != 0 {
		t.Fatalf("after dismissing all: %v", ids)
	}
	if st, _ := a.s.Status(ctx); len(st.Allowances) != 0 {
		t.Fatalf("status after dismissing all: %+v", st.Allowances)
	}
}
