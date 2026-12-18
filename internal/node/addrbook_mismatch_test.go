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
	b, peer := mismatchBook("203.0.113.7:7423", "198.51.100.2:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", "Example CA", now)
	got := b.Mismatches(peer, now)
	if len(got) != 1 || got[0].Addr != "203.0.113.7:7423" || got[0].Issuer != "Example CA" {
		t.Fatalf("%+v", got)
	}
}

func TestAMismatchIsForgottenWhenThatAddressLaterWorks(t *testing.T) {
	b, peer := mismatchBook("203.0.113.7:7423", "198.51.100.2:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", "X", now)
	b.Mismatch(peer, "198.51.100.2:7423", "Y", now)
	b.Worked(peer, "203.0.113.7:7423")
	got := b.Mismatches(peer, now)
	if len(got) != 1 || got[0].Addr != "198.51.100.2:7423" {
		t.Fatalf("%+v", got)
	}
}

func TestAMismatchExpiresAfterTheQuietPeriod(t *testing.T) {
	b, peer := mismatchBook("203.0.113.7:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", "X", now)
	if len(b.Mismatches(peer, now.Add(QuietAfter))) != 1 {
		t.Fatal("expired too soon")
	}
	if got := b.Mismatches(peer, now.Add(QuietAfter+time.Second)); len(got) != 0 {
		t.Fatalf("still shown after the quiet period: %+v", got)
	}
}

func TestTheMismatchTextEscapesAndCapsTheIssuerAndDoesNotCallItInspected(t *testing.T) {
	s := MismatchText("203.0.113.7:7423", "far", "Evil\x1b[2J\u202e"+strings.Repeat("x", 300))
	for _, bad := range []string{"\x1b", "\u202e", strings.Repeat("x", 100)} {
		if strings.Contains(s, bad) {
			t.Errorf("%q reached the text: %q", bad, s)
		}
	}
	if strings.Contains(s, "is inspected") || strings.Contains(s, "impossible") {
		t.Errorf("overclaims: %q", s)
	}
}
