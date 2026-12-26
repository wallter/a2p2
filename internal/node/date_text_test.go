package node

import (
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Not parallel: it changes the zone of the process.
func TestTheTimesOfAPermissionAreThoseOfThisComputerAndNameTheZone(t *testing.T) {
	old := time.Local
	t.Cleanup(func() { time.Local = old })
	time.Local = time.FixedZone("XST", int((5*time.Hour + 30*time.Minute).Seconds()))
	given := time.Date(2026, 4, 1, 20, 0, 0, 0, time.UTC)
	title, lines := allowanceText(store.Allowance{Kind: store.AllowRoom, Places: 1, Created: given, Expires: given.Add(time.Hour),
		LetIn: []store.AllowedUse{{Node: "n", By: "bot", AtMS: given.UnixMilli()}}}, "team")
	got := title + "\n" + strings.Join(lines, "\n")
	for _, want := range []string{"open until 2 April 2026, 02:30 XST", "given 2 April 2026, 01:30 XST", "by your permission of 01:30 XST"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "UTC") {
		t.Errorf("two zones:\n%s", got)
	}
}
