package core

import (
	"bytes"
	"testing"
)

func checkedBy(f func()) (checked, remembered int64) {
	c0, r0 := VerifyCounts()
	f()
	c1, r1 := VerifyCounts()
	return c1 - c0, r1 - r0
}

func TestASignatureVerifiedOnceIsRememberedOnlyForTheSameBytes(t *testing.T) {
	msg := []byte("a header the memo test signs " + t.Name())
	sig, err := keyA.Sign("a2p2 record v3", msg)
	if err != nil {
		t.Fatal(err)
	}
	pub := keyA.Public()
	if c, r := checkedBy(func() {
		if !pub.Verify("a2p2 record v3", msg, sig) {
			t.Fatal("a good signature did not verify")
		}
	}); c != 1 || r != 0 {
		t.Fatalf("first check: %d in full, %d remembered", c, r)
	}
	if c, r := checkedBy(func() {
		if !pub.Verify("a2p2 record v3", msg, sig) {
			t.Fatal("a good signature did not verify the second time")
		}
	}); c != 0 || r != 1 {
		t.Fatalf("second check: %d in full, %d remembered", c, r)
	}
	tampered := func(b []byte, i int) []byte {
		b = bytes.Clone(b)
		b[i] ^= 1
		return b
	}
	cases := []struct {
		name string
		key  *PublicKey
		ctx  string
		msg  []byte
		sig  []byte
	}{
		{"another key", keyB.Public(), "a2p2 record v3", msg, sig},
		{"another domain", pub, "a2p2 entry v3", msg, sig},
		{"another message", pub, "a2p2 record v3", tampered(msg, 0), sig},
		{"the ML-DSA half changed", pub, "a2p2 record v3", msg, tampered(sig, 10)},
		{"the P-384 half changed", pub, "a2p2 record v3", msg, tampered(sig, MLDSASignatureSize+10)},
	}
	for _, x := range cases {
		for i := range 2 {
			c, r := checkedBy(func() {
				if x.key.Verify(x.ctx, x.msg, x.sig) {
					t.Fatalf("%s: verified", x.name)
				}
			})
			if c != 1 || r != 0 {
				t.Fatalf("%s, try %d: %d in full, %d remembered", x.name, i+1, c, r)
			}
		}
	}
}

func TestOnlyRecordAndEntrySignaturesAreRemembered(t *testing.T) {
	msg := []byte("a session the memo test signs " + t.Name())
	sig, err := keyA.Sign("a2p2 session v3", msg)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		c, r := checkedBy(func() {
			if !keyA.Public().Verify("a2p2 session v3", msg, sig) {
				t.Fatal("a good signature did not verify")
			}
		})
		if c != 1 || r != 0 {
			t.Fatalf("try %d: %d in full, %d remembered", i+1, c, r)
		}
	}
}

func TestARecordWithAChangedSignatureIsRefusedAfterItsGoodCopyVerified(t *testing.T) {
	r := mustRecord(keyA, RecordFields{Room: vRoom, Epoch: vEpoch, Seq: 1, Kind: KindMessage, Agent: "claude", Created: vCreated, Text: "memo"})
	for range 2 {
		if err := r.VerifySignature(testKeys()); err != nil {
			t.Fatal(err)
		}
	}
	sig := r.Sig()
	sig[len(sig)-1] ^= 1
	bad, err := RecordFromParts(r.Header(), sig, r.Body())
	if err != nil {
		t.Fatal(err)
	}
	if bad.ID() != r.ID() {
		t.Fatal("the id should not cover the signature")
	}
	if RefusalCode(bad.VerifySignature(testKeys())) != CodeBadSignature {
		t.Fatal("a changed signature on a remembered record verified")
	}
}

func TestTheSignatureMemoIsBounded(t *testing.T) {
	var first memoKey
	first[0] = 1
	memoAdd(first)
	for i := range 2 * verifyMemoSize {
		var k memoKey
		k[1], k[2], k[3] = 2, byte(i), byte(i>>8)
		memoAdd(k)
	}
	verifyMemo.mu.Lock()
	n := len(verifyMemo.cur) + len(verifyMemo.prev)
	verifyMemo.mu.Unlock()
	if n > 2*verifyMemoSize {
		t.Fatalf("%d keys held", n)
	}
	if memoHas(first) {
		t.Fatal("the oldest key was kept")
	}
}
