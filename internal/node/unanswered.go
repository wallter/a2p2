// The sentence after a send about earlier messages that got no reply. Computers
// that do not answer are in no_answer.go.

package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// A message to somebody by name is worth asking after between these ages.
const (
	unansweredAfter = time.Hour
	unansweredFor   = 3 * 24 * time.Hour
)

// unanswered lists addressed thread starters and choice questions (D259)
// that nobody answered or reported handled, or "". FYI messages ask for nothing.
// A failure costs the sentence, never the answer it is part of.
func (s *Surface) unanswered(ctx context.Context, label string, rooms []string) string {
	if IsPerson(label) {
		return ""
	}
	now, self := s.m.now(), core.Addressee{Node: s.m.ID, Agent: label}
	var found []*rec
	for _, room := range rooms {
		var ids []string
		if err := s.m.st.View(ctx, func(rd *store.Reader) (err error) {
			ids, err = rd.Unanswered(room, s.m.ID, label, now.Add(-unansweredFor), now.Add(-unansweredAfter))
			return err
		}); err != nil || len(ids) == 0 {
			continue
		}
		_ = s.m.viewWith(ctx, room, (*roomView).loadForEntries, func(v *roomView) error {
			for _, id := range ids {
				h, err := v.get(id)
				if err != nil || h == nil {
					return err
				}
				if h.f.Parent != "" && len(h.f.Choices) == 0 {
					continue
				}
				others := slices.ContainsFunc(h.f.To, func(a core.Addressee) bool { return a != self })
				if others && !core.IsFYI(h.f.Text) {
					found = append(found, h)
				}
			}
			return nil
		})
	}
	if len(found) == 0 {
		return ""
	}
	slices.SortFunc(found, func(a, b *rec) int { return b.f.Created.Compare(a.f.Created) })
	var each []string
	for _, h := range found[:min(len(found), maxNoted)] {
		to := nameSome(s.AgentIDs(ctx, h.f.To))
		each = append(each, fmt.Sprintf("%s (to %s, %s)", ShortID(h.id), to, display.Age(now.Sub(h.f.Created))))
	}
	what := "messages you sent to somebody by name are older than 1 h and neither answered nor handled"
	if len(found) == 1 {
		what = "message you sent to somebody by name is older than 1 h and neither answered nor handled"
	}
	return fmt.Sprintf("%d %s: %s", len(found), what, strings.Join(each, ", "))
}
