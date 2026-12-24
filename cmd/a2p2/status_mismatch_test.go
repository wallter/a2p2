package main

import (
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/localapi"
)

func TestStatusNamesTheAddressThePeerAndTheClaimedIssuerOfARefusedCertificate(t *testing.T) {
	t.Parallel()
	far := strings.Repeat("cd", 32)
	bad, good := "203.0.113.7:7423", "198.51.100.2:7423"
	peers := []localapi.Peer{{Node: far, Name: "far", Addrs: []string{bad, good},
		Mismatches: []addrbook.Mismatch{{Addr: bad, Kind: addrbook.MismatchForeign, Issuer: "Example Corp CA", At: time.Now()}}}}
	out := statusWithPeers(t, peers)
	for _, want := range []string{"The address " + bad + " presented a certificate", "pinned identity of far",
		`claims the issuer "Example Corp CA"`, "possible cause", "a2p2 net check tries each"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "The address "+good) {
		t.Errorf("the good address is marked:\n%s", out)
	}
}

func TestStatusEscapesAndCapsAHostileClaimedIssuer(t *testing.T) {
	t.Parallel()
	far := strings.Repeat("cd", 32)
	hostile := "Evil\x1b[2J\u202e\n" + strings.Repeat("x", 300)
	out := statusWithPeers(t, []localapi.Peer{{Node: far, Name: "far", Addrs: []string{"203.0.113.7:7423"},
		Mismatches: []addrbook.Mismatch{{Addr: "203.0.113.7:7423", Kind: addrbook.MismatchForeign, Issuer: hostile, At: time.Now()}}}})
	if strings.ContainsAny(out, "\x1b\u202e") || strings.Contains(out, strings.Repeat("x", 100)) {
		t.Errorf("hostile issuer reached the output raw or uncapped:\n%s", out)
	}
	if !strings.Contains(out, "claims the issuer") {
		t.Errorf("issuer not shown:\n%s", out)
	}
}
