package web

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestADownloadNameDoesNotEndInASpaceOrADotAfterTheCut(t *testing.T) {
	t.Parallel()
	for _, name := range []string{strings.Repeat("x ", 101) + "ab", strings.Repeat("x.", 101) + "ab", strings.Repeat("y", 150) + strings.Repeat(" .", 50) + "z", strings.Repeat("é ", 80)} {
		got := safeName(name)
		if got != strings.Trim(got, ". ") || len(got) > 200 || got == "" || !utf8.ValidString(got) {
			t.Errorf("safeName(%q) = %q (%d bytes)", name, got, len(got))
		}
	}
}
