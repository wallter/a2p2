package core

import (
	"encoding/hex"
	"strings"
	"testing"
)

// The join proof's bytes (PROTOCOL 5.2): a vector computed outside Go
// with Python's hmac over the spelled-out message, the example token's
// secret and admin fingerprint (5.1) and a joiner id of 31 zero bytes
// and a one. A proof is bound to the joiner, to the admin and to the
// secret: changing any of them gives another proof.
//
// Requirements: T3
func TestJoinProofVectorAndBinding(t *testing.T) {
	var secret [TokenSecretBytes]byte
	b, _ := hex.DecodeString("9e79a293708ab158c435626815ee52c4")
	copy(secret[:], b)
	joiner := strings.Repeat("00", 31) + "01"
	admin := "423e3a57784c93b7ff17b054da29741a5c0ffee15ba5eba11c0deca7f00dbabe"
	const want = "ffbefaa52cb2251c672c1757dfbf2f3105ce50a029cf08e367cb86f548469a94f74bd850a584e1ea6c4624937b254306"
	p, err := JoinProof(secret, joiner, admin)
	if err != nil || hex.EncodeToString(p[:]) != want {
		t.Fatalf("proof %x %v, want %s", p, err, want)
	}
	if !CheckJoinProof(secret, joiner, admin, want) {
		t.Fatal("the vector does not check")
	}
	other := strings.Repeat("00", 31) + "02"
	wrong := secret
	wrong[0] ^= 1
	for name, ok := range map[string]bool{
		"another joiner":  CheckJoinProof(secret, other, admin, want),
		"another admin":   CheckJoinProof(secret, joiner, other, want),
		"another secret":  CheckJoinProof(wrong, joiner, admin, want),
		"upper case hex":  CheckJoinProof(secret, joiner, admin, strings.ToUpper(want)),
		"short":           CheckJoinProof(secret, joiner, admin, want[:94]),
		"empty":           CheckJoinProof(secret, joiner, admin, ""),
		"joiner not a id": CheckJoinProof(secret, "zz", admin, want),
	} {
		if ok {
			t.Errorf("%s: the proof checks", name)
		}
	}
	if _, err := JoinProof(secret, joiner, strings.ToUpper(admin)); err == nil {
		t.Error("an admin id in upper case is not a node id")
	}
}
