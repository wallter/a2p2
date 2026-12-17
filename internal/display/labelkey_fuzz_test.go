package display

import (
	"strings"
	"testing"
)

func FuzzLabelKey(f *testing.F) {
	f.Add("team")
	f.Add("  Team\u00a0Alpha  ")
	f.Add("שלום (prod)")
	f.Add("a\u2068b\u2069c")
	f.Fuzz(func(t *testing.T, s string) {
		k := LabelKey(s)
		if k != strings.TrimSpace(k) {
			t.Fatalf("LabelKey(%q) = %q has surrounding whitespace", s, k)
		}
		if strings.ContainsAny(k, "\r\n\t") {
			t.Fatalf("LabelKey(%q) = %q contains raw control whitespace", s, k)
		}
		_ = Isolated(s)
		_ = RightToLeft(s)
	})
}
