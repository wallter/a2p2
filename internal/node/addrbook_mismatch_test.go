package node

import (
	"strings"
	"testing"
	"time"
)

func mismatchBook(addrs ...string) (*AddrBook, string) {
	b, peer := NewAddrBook(), "peer-a"
	b.Replace(peer, addrs, time.Now())
	return b, peer
}

func TestAMismatchIsKeptPerAddressAndAGoodAddressOfTheSamePeerIsNotMarked(t *testing.T) {
	t.Parallel()
	b, peer := mismatchBook("203.0.113.7:7423", "198.51.100.2:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", MismatchForeign, "Example CA", now)
	got := b.Mismatches(peer, now)
	if len(got) != 1 || got[0].Addr != "203.0.113.7:7423" || got[0].Issuer != "Example CA" || got[0].Kind != MismatchForeign {
		t.Fatalf("%+v", got)
	}
}

func TestAMismatchIsForgottenWhenThatAddressLaterWorks(t *testing.T) {
	t.Parallel()
	b, peer := mismatchBook("203.0.113.7:7423", "198.51.100.2:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", MismatchForeign, "X", now)
	b.Mismatch(peer, "198.51.100.2:7423", MismatchForeign, "Y", now)
	b.Worked(peer, "203.0.113.7:7423")
	got := b.Mismatches(peer, now)
	if len(got) != 1 || got[0].Addr != "198.51.100.2:7423" {
		t.Fatalf("%+v", got)
	}
}

func TestAMismatchOfAnAddressAlreadyWorkingFirstIsForgottenToo(t *testing.T) {
	t.Parallel()
	b, peer := mismatchBook("203.0.113.7:7423")
	now := time.Now()
	b.Worked(peer, "203.0.113.7:7423")
	b.Mismatch(peer, "203.0.113.7:7423", MismatchForeign, "X", now)
	b.Worked(peer, "203.0.113.7:7423")
	if got := b.Mismatches(peer, now); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestAMismatchExpiresAfterTheQuietPeriod(t *testing.T) {
	t.Parallel()
	b, peer := mismatchBook("203.0.113.7:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", MismatchForeign, "X", now)
	if len(b.Mismatches(peer, now.Add(QuietAfter))) != 1 {
		t.Fatal("expired too soon")
	}
	if got := b.Mismatches(peer, now.Add(QuietAfter+time.Second)); len(got) != 0 {
		t.Fatalf("still shown after the quiet period: %+v", got)
	}
}

func TestAMismatchIsNotKeptForAnAddressOrPeerThatIsNotInTheBook(t *testing.T) {
	t.Parallel()
	b, peer := mismatchBook("203.0.113.7:7423")
	now := time.Now()
	b.Mismatch(peer, "198.51.100.2:7423", MismatchForeign, "X", now)
	b.Mismatch("unknown-peer", "203.0.113.7:7423", MismatchForeign, "X", now)
	b.Learn(peer, []string{"198.51.100.2:7423"}, now)
	if got := b.Mismatches(peer, now); len(got) != 0 {
		t.Fatalf("recorded for an address that was not in the book: %+v", got)
	}
	if got := b.Mismatches("unknown-peer", now); len(got) != 0 {
		t.Fatalf("recorded for a peer that is not in the book: %+v", got)
	}
}

func TestAMismatchLeavesWithTheAddressThatIsReplaced(t *testing.T) {
	t.Parallel()
	b, peer := mismatchBook("203.0.113.7:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", MismatchForeign, "X", now)
	b.Replace(peer, []string{"198.51.100.2:7423"}, now)
	b.Replace(peer, []string{"203.0.113.7:7423"}, now)
	if got := b.Mismatches(peer, now); len(got) != 0 {
		t.Fatalf("a replaced address kept its mismatch: %+v", got)
	}
}

func TestTheMismatchTextEscapesAndCapsTheIssuerAndDoesNotCallItInspected(t *testing.T) {
	t.Parallel()
	s := MismatchText(AddrMismatch{Addr: "203.0.113.7:7423", Kind: MismatchForeign,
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
	s := MismatchText(AddrMismatch{Addr: "203.0.113.7:7423", Kind: MismatchOtherMachine}, "far")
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
