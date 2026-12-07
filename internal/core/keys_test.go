package core

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/mldsa"
	"crypto/sha512"
	"encoding/hex"
	"math/big"
	"testing"
)

// The node id is the first 32 bytes of SHA-384 over the domain, a zero
// byte and both public keys, worked out here apart from NodeID.
// Requirements: PROTOCOL section 0, D75
func TestANodeIdIsTheHashOfBothPublicKeys(t *testing.T) {
	pub := keyA.Public()
	ml, ec := pub.MLDSABytes(), pub.P384Bytes()
	if len(ml) != 2592 || len(ec) != 97 || ec[0] != 4 {
		t.Fatalf("halves: %d and %d bytes", len(ml), len(ec))
	}
	in := append([]byte("a2p2 node v3\x00"), ml...)
	sum := sha512.Sum384(append(in, ec...))
	want := hex.EncodeToString(sum[:32])
	if keyA.NodeID() != want || pub.NodeID() != want || !ValidNode(want) {
		t.Fatalf("node id %s, want %s", keyA.NodeID(), want)
	}
	if got, ok := NodeIDOf(ml, ec); !ok || got != want {
		t.Fatalf("NodeIDOf: %s %v", got, ok)
	}
	// Either half alone changes the id.
	other := keyB.Public()
	if id, _ := NodeIDOf(ml, other.P384Bytes()); id == want {
		t.Fatal("the P-384 half is not bound")
	}
	if id, _ := NodeIDOf(other.MLDSABytes(), ec); id == want {
		t.Fatal("the ML-DSA half is not bound")
	}
}

// A stored private key gives back the same key and node id.
func TestAPrivateKeyRoundTripsThroughItsBytes(t *testing.T) {
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	b := k.Bytes()
	if len(b) != PrivateKeySize {
		t.Fatalf("%d bytes", len(b))
	}
	k2, err := NewPrivateKey(b)
	if err != nil || k2.NodeID() != k.NodeID() || !k2.Public().Equal(k.Public()) {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := NewPrivateKey(b[:79]); err == nil {
		t.Fatal("short key accepted")
	}
	zero := append([]byte(nil), b...)
	for i := 32; i < len(zero); i++ {
		zero[i] = 0
	}
	if _, err := NewPrivateKey(zero); err == nil {
		t.Fatal("zero P-384 scalar accepted")
	}
}

// Both halves are checked and both must hold (D75, owner decision 1).
// Requirements: PROTOCOL section 2 G1
func TestARecordWithAGoodMLDSAHalfAndABadP384HalfIsRefused(t *testing.T) {
	r := mustRecord(keyA, RecordFields{Room: vRoom, Epoch: vEpoch, Seq: 1, Kind: KindMessage, Agent: "claude", Created: vCreated, Text: "hi"})
	if err := r.VerifySignature(testKeys()); err != nil {
		t.Fatal(err)
	}
	sig := r.Sig()
	m := compositeMessage(recordDomain, r.Header())
	if mldsa.Verify(keyA.Public().MLDSA(), m, sig[:MLDSASignatureSize], &mldsa.Options{Context: compositeLabel}) != nil {
		t.Fatal("the ML-DSA half does not verify alone")
	}
	for name, i := range map[string]int{"r": MLDSASignatureSize + 5, "s": SignatureSize - 1} {
		bad, err := RecordFromParts(r.Header(), flipAt(sig, i), r.Body())
		if err != nil {
			t.Fatal(err)
		}
		if RefusalCode(bad.VerifySignature(testKeys())) != CodeBadSignature {
			t.Errorf("a bad %s in the P-384 half passed", name)
		}
	}
	// A P-384 half of zeros, and of r and s equal to the curve order.
	zeros := append(sig[:MLDSASignatureSize:MLDSASignatureSize], make([]byte, P384SignatureSize)...)
	n := keyA.ec.Curve.Params().N
	order := append(sig[:MLDSASignatureSize:MLDSASignatureSize], append(n.FillBytes(make([]byte, 48)), n.FillBytes(make([]byte, 48))...)...)
	for name, s := range map[string][]byte{"zeros": zeros, "order": order} {
		bad, _ := RecordFromParts(r.Header(), s, r.Body())
		if RefusalCode(bad.VerifySignature(testKeys())) != CodeBadSignature {
			t.Errorf("P-384 half of %s passed", name)
		}
	}
}

func TestARecordWithABadMLDSAHalfAndAGoodP384HalfIsRefused(t *testing.T) {
	r := mustRecord(keyA, RecordFields{Room: vRoom, Epoch: vEpoch, Seq: 1, Kind: KindMessage, Agent: "claude", Created: vCreated, Text: "hi"})
	sig := r.Sig()
	m := compositeMessage(recordDomain, r.Header())
	d := sha512.Sum384(m)
	rr := new(big.Int).SetBytes(sig[MLDSASignatureSize : MLDSASignatureSize+48])
	ss := new(big.Int).SetBytes(sig[MLDSASignatureSize+48:])
	if !ecdsa.Verify(&keyA.ec.PublicKey, d[:], rr, ss) {
		t.Fatal("the P-384 half does not verify alone")
	}
	bad, _ := RecordFromParts(r.Header(), flipAt(sig, 1000), r.Body())
	if RefusalCode(bad.VerifySignature(testKeys())) != CodeBadSignature {
		t.Fatal("a bad ML-DSA half passed")
	}
	// An ML-DSA half made under another domain (an entry's) is refused.
	other, err := keyA.sign(entryDomain, r.Header())
	if err != nil {
		t.Fatal(err)
	}
	mixed := append(other[:MLDSASignatureSize:MLDSASignatureSize], sig[MLDSASignatureSize:]...)
	bad, _ = RecordFromParts(r.Header(), mixed, r.Body())
	if RefusalCode(bad.VerifySignature(testKeys())) != CodeBadSignature {
		t.Fatal("an ML-DSA half of another domain passed")
	}
}

// A key is used for a node only if it hashes to that node id: in an
// entry, and when a lookup hands back another node's key.
// Requirements: PROTOCOL sections 2 and 3, D75
func TestAKeyThatDoesNotHashToItsNodeIdIsRefused(t *testing.T) {
	ec := mustEntry(keyA, EntryFields{Room: vRoom, Seq: 1, Kind: EntryCreate, Label: "x", Created: vCreated})
	ea := mustEntry(keyA, EntryFields{Room: vRoom, Seq: 2, Prev: ec.ID(), Parents: []string{ec.ID()}, Kind: EntryAdd,
		TargetKey: keyB.Public(), Name: "b", Created: vCreated})
	if ea.Key().NodeID() != nodeB || ea.Fields().Target != nodeB {
		t.Fatal("add does not carry the target's key")
	}
	h := bytes.Replace(ea.Header(), []byte(b64(keyB.Public().Bytes())), []byte(b64(keyC.Public().Bytes())), 1)
	if _, err := ParseEntry([]byte(signWireIn(entryDomain, keyA, h, nil))); RefusalCode(err) != CodeBadField {
		t.Fatalf("add with another key: %v", err)
	}
	// A create whose key is not its author's.
	hc := bytes.Replace(ec.Header(), []byte(b64(keyA.Public().Bytes())), []byte(b64(keyB.Public().Bytes())), 1)
	if _, err := ParseEntry([]byte(signWireIn(entryDomain, keyA, hc, nil))); RefusalCode(err) != CodeBadField {
		t.Fatalf("create with another key: %v", err)
	}
	// A lookup that answers with B's key for A.
	r := mustRecord(keyA, RecordFields{Room: vRoom, Epoch: vEpoch, Seq: 1, Kind: KindMessage, Agent: "claude", Created: vCreated, Text: "hi"})
	liar := func(string) *PublicKey { return keyB.Public() }
	if RefusalCode(r.VerifySignature(liar)) != CodeBadSignature {
		t.Fatal("a key of another node verified")
	}
}

// A record or entry whose author's key no one gave is refused
// unknown_key, not bad_signature.
func TestASignatureByAnUnknownKeyIsRefusedUnknownKey(t *testing.T) {
	r := mustRecord(keyA, RecordFields{Room: vRoom, Epoch: vEpoch, Seq: 1, Kind: KindMessage, Agent: "claude", Created: vCreated, Text: "hi"})
	if RefusalCode(r.VerifySignature(KeySet{}.Lookup)) != CodeUnknownKey || RefusalCode(r.VerifySignature(nil)) != CodeUnknownKey {
		t.Fatal("unknown key not refused unknown_key")
	}
	if _, err := r.Verified(nil); RefusalCode(err) != CodeUnknownKey {
		t.Fatal("Verified with no keys")
	}
	// A create entry needs no lookup: it carries its own key.
	ec := mustEntry(keyA, EntryFields{Room: vRoom, Seq: 1, Kind: EntryCreate, Label: "x", Created: vCreated})
	if _, err := ec.Verified(nil); err != nil {
		t.Fatalf("create: %v", err)
	}
}

// The message the two halves sign is RFC 10073's M' for
// MLDSA87-ECDSA-P384-SHA512, with the a2p2 domain as its context.
func TestTheCompositeMessageIsTheRFC10073Representative(t *testing.T) {
	m := compositeMessage("a2p2 record v3", []byte("abc"))
	prefix, _ := hex.DecodeString("436F6D706F73697465416C676F726974686D5369676E61747572657332303235")
	ph := sha512.Sum512([]byte("abc"))
	want := append(append(append(prefix, "COMPSIG-MLDSA87-ECDSA-P384-SHA512"...), 14), "a2p2 record v3"...)
	want = append(want, ph[:]...)
	if !bytes.Equal(m, want) {
		t.Fatalf("M' = %x", m)
	}
}

func BenchmarkSignRecord(b *testing.B) {
	f := RecordFields{Room: vRoom, Epoch: vEpoch, Seq: 1, Kind: KindMessage, Agent: "claude", Created: vCreated, Text: "a short message"}
	for b.Loop() {
		if _, err := NewRecord(keyA, f); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVerifyRecord(b *testing.B) {
	r := mustRecord(keyA, RecordFields{Room: vRoom, Epoch: vEpoch, Seq: 1, Kind: KindMessage, Agent: "claude", Created: vCreated, Text: "a short message"})
	keys := testKeys()
	for b.Loop() {
		if err := r.VerifySignature(keys); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParsePublicKey(b *testing.B) {
	raw := keyA.Public().Bytes()
	for b.Loop() {
		if _, err := ParsePublicKey(raw); err != nil {
			b.Fatal(err)
		}
	}
}

// r and s are range-checked (1 ≤ r, s < n) before ECDSA verification, so
// a P-384 half outside the group is refused by a2p2 itself, whatever the
// library would do with it.
// Requirements: PROTOCOL section 2 G1
func TestAP384ScalarOutsideOneToNIsOutOfRange(t *testing.T) {
	n := p384N
	for name, c := range map[string]struct {
		x    *big.Int
		want bool
	}{
		"0": {big.NewInt(0), false}, "1": {big.NewInt(1), true},
		"n-1": {new(big.Int).Sub(n, big.NewInt(1)), true}, "n": {new(big.Int).Set(n), false},
		"2^384-1": {new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 384), big.NewInt(1)), false},
	} {
		if scalarInRange(c.x) != c.want {
			t.Errorf("scalarInRange(%s) = %v", name, !c.want)
		}
	}
}
