package addrbook

import (
	"testing"
	"time"
)

const mismatchShown = time.Hour

func mismatchBook(addrs ...string) (*Book, string) {
	b, peer := NewBook(), "peer-a"
	b.Replace(peer, addrs, time.Now())
	return b, peer
}

func TestAMismatchIsKeptPerAddressAndAGoodAddressOfTheSamePeerIsNotMarked(t *testing.T) {
	t.Parallel()
	b, peer := mismatchBook("203.0.113.7:7423", "198.51.100.2:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", MismatchForeign, "Example CA", now)
	got := b.Mismatches(peer, now, mismatchShown)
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
	got := b.Mismatches(peer, now, mismatchShown)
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
	if got := b.Mismatches(peer, now, mismatchShown); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestAMismatchExpiresAfterTheQuietPeriod(t *testing.T) {
	t.Parallel()
	b, peer := mismatchBook("203.0.113.7:7423")
	now := time.Now()
	b.Mismatch(peer, "203.0.113.7:7423", MismatchForeign, "X", now)
	if len(b.Mismatches(peer, now.Add(mismatchShown), mismatchShown)) != 1 {
		t.Fatal("expired too soon")
	}
	if got := b.Mismatches(peer, now.Add(mismatchShown+time.Second), mismatchShown); len(got) != 0 {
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
	if got := b.Mismatches(peer, now, mismatchShown); len(got) != 0 {
		t.Fatalf("recorded for an address that was not in the book: %+v", got)
	}
	if got := b.Mismatches("unknown-peer", now, mismatchShown); len(got) != 0 {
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
	if got := b.Mismatches(peer, now, mismatchShown); len(got) != 0 {
		t.Fatalf("a replaced address kept its mismatch: %+v", got)
	}
}
