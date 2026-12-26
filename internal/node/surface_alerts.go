// All alerts of this computer in one list: from the rooms, the disk, the network,
// permissions and open questions.

package node

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/grants"
)

// PageAlerts are the alerts that a page has no card for: requests, questions and
// permissions it draws from their own lists. Every other alert is among them.
func (s *Surface) PageAlerts(ctx context.Context) ([]Alert, error) {
	report, err := s.r.report(ctx)
	if err != nil {
		return nil, err
	}
	return s.pageAlerts(ctx, report)
}

func (s *Surface) pageAlerts(ctx context.Context, report roomReport) ([]Alert, error) {
	as, err := s.roomAlerts(ctx, report)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(s.appendAlerts(as, nil, nil, s.fault(), nil), func(a Alert) bool { return a.Kind == AlertRequest }), nil
}

func (s *Surface) Alerts(ctx context.Context, wait time.Duration) ([]Alert, error) {
	if wait < 0 || wait > MaxWait {
		return nil, userErr("wait is 0 to 120 seconds")
	}
	deadline := time.Now().Add(wait)
	for {
		wake := s.m.wakes.wait(everyRoom)
		page, err := s.LookAtPage(ctx, "")
		if err != nil {
			return nil, err
		}
		qs := page.Questions
		report, err := s.r.report(ctx)
		if err != nil {
			return nil, err
		}
		as, err := s.roomAlerts(ctx, report)
		if err != nil {
			return nil, err
		}
		vs, err := s.shownAllowances(ctx)
		if err != nil {
			return nil, err
		}
		gs, err := s.grants.Shown(ctx)
		if err != nil {
			return nil, err
		}
		as = s.appendAlerts(as, vs, gs, s.fault(), qs)
		if len(as) > 0 || wait == 0 {
			return as, nil
		}
		if !waitUntil(ctx, wake, deadline, nil) {
			return as, ctx.Err()
		}
	}
}

func (s *Surface) roomAlerts(ctx context.Context, report roomReport) ([]Alert, error) {
	as, err := s.r.alertsForRooms(ctx, report)
	if err != nil {
		return nil, err
	}
	if f := s.m.st.TryWrite(ctx, false); f != nil {
		as = append(as, Alert{Kind: AlertStorage, Text: f.What() + ". " + f.Do(), Since: f.Since})
	}
	for _, r := range report.rooms {
		if s.mayBeRemoved(r) {
			as = append(as, Alert{Kind: AlertRemoved, Room: r.ID, Text: "room " + display.Isolate(display.EscapeDisplay(r.Label)) + ": " + MaybeRemovedText})
		}
	}
	return as, nil
}

func (s *Surface) appendAlerts(as []Alert, vs []AllowanceView, gs []grants.View, f string, qs []Entry) []Alert {
	as = append(as, allowanceAlerts(vs)...)
	as = append(as, grantAlerts(gs)...)
	if f != "" && s.net.State == NetworkOn {
		as = append(as, Alert{Kind: AlertNetwork, Text: "networking is on, " + f})
	}
	for _, q := range qs {
		if !Asks(q) {
			continue
		}
		who := display.EscapeDisplay(q.From)
		if m := AuthorMark(q.From, q.Here); m != "" {
			who += " [" + m + "]"
		}
		if q.Edited {
			who += " [edited]"
		}
		if c := ChangedWords(q.ChangedBy, q.Here); c != "" {
			who += " [" + c + "]"
		}
		as = append(as, Alert{Kind: AlertQuestion, ID: q.ID, Room: q.Room, Since: q.Created, Text: who + " asks: " + display.EscapeDisplayText(q.Text)})
	}
	return as
}
