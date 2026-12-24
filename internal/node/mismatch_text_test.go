package node

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/addrbook"
)

func TestTheMismatchTextEscapesAndCapsTheIssuerAndDoesNotCallItInspected(t *testing.T) {
	t.Parallel()
	s := MismatchText(addrbook.Mismatch{Addr: "203.0.113.7:7423", Kind: addrbook.MismatchForeign,
		Issuer: "Evil\x1b[2J\u202e" + strings.Repeat("x", 300)}, "far")
	for _, bad := range []string{"\x1b", "\u202e", strings.Repeat("x", 100)} {
		if strings.Contains(s, bad) {
			t.Errorf("%q reached the text: %q", bad, s)
		}
	}
	if strings.Contains(s, "is inspected") || strings.Contains(s, "impossible") {
		t.Errorf("overclaims: %q", s)
	}
}

func TestTheTextForAnotherA2p2MachineSaysSoAndDoesNotMentionInspection(t *testing.T) {
	t.Parallel()
	s := MismatchText(addrbook.Mismatch{Addr: "203.0.113.7:7423", Kind: addrbook.MismatchOtherMachine}, "far")
	for _, want := range []string{"203.0.113.7:7423", "different a2p2 machine than far", "may now belong to someone else", "a2p2 refused it"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q lacks %q", s, want)
		}
	}
	if strings.Contains(strings.ToLower(s), "inspect") {
		t.Errorf("mentions inspection: %q", s)
	}
}

func TestTheUnpinnedAdviceDoesNotClaimAPinnedIdentityWasCompared(t *testing.T) {
	t.Parallel()
	s := InterceptedAdvice("203.0.113.7:7423", "Example CA", false, false)
	if strings.Contains(s, "pinned") || !strings.Contains(s, "not an a2p2 machine's own") || !strings.Contains(s, "possible cause") {
		t.Errorf("%q", s)
	}
	if p := InterceptedAdvice("203.0.113.7:7423", "Example CA", true, false); !strings.Contains(p, "pinned identity") {
		t.Errorf("%q", p)
	}
}
