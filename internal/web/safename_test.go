package web

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// A name cut to 200 bytes is trimmed again: the cut can end at a space or a
// dot, which browsers and Windows strip or refuse. Another machine can send
// such a name (core.ValidFileName allows it).
func TestADownloadNameDoesNotEndInASpaceOrADotAfterTheCut(t *testing.T) {
	for _, name := range []string{strings.Repeat("x ", 101) + "ab", strings.Repeat("x.", 101) + "ab", strings.Repeat("y", 150) + strings.Repeat(" .", 50) + "z", strings.Repeat("é ", 80)} {
		got := safeName(name)
		if got != strings.Trim(got, ". ") || len(got) > 200 || got == "" || !utf8.ValidString(got) {
			t.Errorf("safeName(%q) = %q (%d bytes)", name, got, len(got))
		}
	}
}
