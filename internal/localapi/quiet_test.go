package localapi

import (
	"strings"
	"testing"
)

// [A2, D96] The sentence names up to three machines with their times and
// counts the rest, so its size does not grow with the addressees.
func TestQuietTextNamesThreeMachinesAndCountsTheRest(t *testing.T) {
	one := QuietText([]QuietMachine{{Machine: "2b802b12", LastHeard: "2026-11-28T19:51:23.719Z"}})
	if !strings.Contains(one, "over 60 minutes") || !strings.HasSuffix(one, "waits: 2b802b12 (last 2026-11-28T19:51Z)") {
		t.Fatalf("one: %q", one)
	}
	if never := QuietText([]QuietMachine{{Machine: "2b802b12"}}); !strings.HasSuffix(never, "2b802b12 (never)") {
		t.Fatalf("never: %q", never)
	}
	full := strings.Repeat("a", 64)
	many := make([]QuietMachine, 32)
	for i := range many {
		many[i] = QuietMachine{Machine: full, LastHeard: "2026-11-28T19:51:23.719Z"}
	}
	got := QuietText(many)
	if strings.Count(got, full) != 3 || !strings.HasSuffix(got, " and 29 more") || len(got) > 500 {
		t.Fatalf("many, %d bytes: %q", len(got), got)
	}
}
