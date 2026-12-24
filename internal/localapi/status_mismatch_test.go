package localapi

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
)

func TestStatusJSONCarriesTheMismatchRecordedInTheAddressBook(t *testing.T) {
	t.Parallel()
	a, b := newPair(t)
	q := joinRequestOn(t, a, b)
	call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: q.ID, Approve: true, Text: q.Text})
	addr := "203.0.113.7:7423"
	a.book.Replace(b.id, []string{addr}, time.Now())
	at := time.Now().Truncate(time.Second)
	a.book.Mismatch(b.id, addr, addrbook.MismatchForeign, "Example Corp CA", at)
	st := call[Status](t, a.c, "status", StatusReq{})
	if len(st.Peers) != 1 || st.Peers[0].Node != b.id || len(st.Peers[0].Mismatches) != 1 {
		t.Fatalf("peers %+v", st.Peers)
	}
	m := st.Peers[0].Mismatches[0]
	if m.Addr != addr || m.Issuer != "Example Corp CA" || m.Kind != addrbook.MismatchForeign || !m.At.Equal(at) {
		t.Fatalf("mismatch %+v", m)
	}
}
