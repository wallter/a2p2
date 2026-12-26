package addrbook

import (
	"slices"
	"testing"
	"time"
)

func TestAComputerIsSilentOnceNoneOfItsAddressesAnsweredTwice(t *testing.T) {
	t.Parallel()
	b := NewBook()
	silent := func(want time.Time, addrs ...string) {
		t.Helper()
		if got, since := b.Silent(wNode); !slices.Equal(got, addrs) || !since.Equal(want) {
			t.Fatalf("silent at %v since %v, want %v since %v", got, since, addrs, want)
		}
	}
	silent(time.Time{})
	// The loopback address is dialled only on the word of an invite.
	b.Listed(wNode, []string{"192.0.2.1:7443", "192.0.2.2:7443"}, bookT0)
	b.Heard(wNode, []string{"127.0.0.1:7443"}, bookT0)
	fail := func(addr string, after time.Duration) { b.Failed(wNode, addr, bookT0.Add(after)) }
	fail("192.0.2.1:7443", 0)
	fail("192.0.2.1:7443", time.Second)
	fail("192.0.2.2:7443", time.Minute)
	silent(time.Time{})
	fail("192.0.2.2:7443", time.Hour)
	silent(bookT0.Add(time.Minute), "192.0.2.1:7443", "192.0.2.2:7443")
	b.Learn(wNode, []string{"192.0.2.3:7443"}, bookT0)
	silent(time.Time{})
}

func TestTheAddressOfAnInviteTakesThePlaceOfOneThatFails(t *testing.T) {
	t.Parallel()
	b := NewBook()
	b.Replace(wNode, addrsN("old", 8), bookT0)
	b.Learn(wNode, []string{"new:7443"}, bookT0)
	if slices.Contains(b.Addrs(wNode), "new:7443") {
		t.Fatal("it took the place of an address that may work")
	}
	b.Failed(wNode, "old3:7443", bookT0)
	b.Learn(wNode, []string{"new:7443"}, bookT0)
	if got := b.Addrs(wNode); len(got) != 8 || !slices.Contains(got, "new:7443") {
		t.Fatalf("%v", got)
	}
}
