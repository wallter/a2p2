package core

import (
	"fmt"
	"strings"
	"testing"
)

// maxGrant is the largest entry a writer can sign: an admin grant with
// every field at its longest, parents and from at their counts (64
// parents; 64 authors of 16 heads), the target's key, the largest seq and
// a 64-character name.
func maxGrant() EntryFields {
	from := map[string][]string{}
	for a := range maxFromAuthors {
		var heads []string
		for h := range maxFromHeads {
			heads = append(heads, fakeID(fmt.Sprintf("head %d %d", a, h)))
		}
		from[fakeID(fmt.Sprintf("author %d", a))] = heads
	}
	var parents []string
	for p := range maxParents {
		parents = append(parents, fakeID(fmt.Sprintf("parent %d", p)))
	}
	return EntryFields{Room: vRoom, Seq: maxInt, Prev: parents[0], Parents: parents, Kind: EntryAdmin,
		TargetKey: keyB.Public(), Name: strings.Repeat("n", 64), History: true, From: from, Created: vCreated}
}

// An entry with parents and from at their maximum counts, a carried key
// and every other field at its longest is signed, and its wire object
// (with the signature) is accepted on receipt. The limit leaves little
// room beyond it, so a later field that grows the header is noticed here.
//
// Requirements: D1; PROTOCOL 3
func TestAnEntryAtTheMaximumGrantSizeFits(t *testing.T) {
	e, err := NewEntry(keyA, maxGrant())
	if err != nil {
		t.Fatalf("the largest grant was refused: %v", err)
	}
	n := len(e.Header())
	if n > maxEntry {
		t.Fatalf("largest header %d bytes, over the limit %d", n, maxEntry)
	}
	if maxEntry-n > 1024 {
		t.Fatalf("largest header %d bytes, the limit %d leaves %d unused: tighten it", n, maxEntry, maxEntry-n)
	}
	got, err := ParseEntry(e.Wire())
	if err != nil || got.ID() != e.ID() {
		t.Fatalf("the largest grant's wire object (%d bytes) was refused: %v", len(e.Wire()), err)
	}
	if err := got.VerifySignature(testKeys()); err != nil {
		t.Fatal(err)
	}
	t.Logf("largest entry header %d bytes, wire object %d bytes; limit %d", n, len(e.Wire()), maxEntry)
}

// One byte over the limit is refused, by the writer and on receipt.
//
// Requirements: D1; PROTOCOL 3
func TestAnEntryOneByteOverTheLimitIsRefused(t *testing.T) {
	f := maxGrant()
	e, err := NewEntry(keyA, f)
	if err != nil {
		t.Fatal(err)
	}
	// Pad with an unknown top-level field until the header is one byte
	// over: the size is checked before the fields are.
	over := maxEntry + 1 - len(e.Header())
	h := append([]byte(nil), e.Header()...)
	h = append(h[:len(h)-1], []byte(`,"x":"`+strings.Repeat("a", over-len(`,"x":""`))+`"}`)...)
	if len(h) != maxEntry+1 {
		t.Fatalf("built %d bytes", len(h))
	}
	if _, err := EntryFromParts(h, e.Sig()); RefusalCode(err) != CodeTooLarge {
		t.Fatalf("a header one byte over the limit: %v", err)
	}
	if _, err := ParseEntry(encodeWire(h, e.Sig(), nil)); RefusalCode(err) != CodeTooLarge {
		t.Fatalf("a wire object whose header is one byte over the limit: %v", err)
	}
}

// The writer itself refuses a header one byte over the limit, before
// signing ("header size", not the reader's S3 refusal of what it would
// have signed). A create's label is bounded only by the receipt rules,
// which run after the size check, so it pads the header to the byte.
//
// Requirements: D1; PROTOCOL 3
func TestTheWriterRefusesAnEntryOneByteOverTheLimit(t *testing.T) {
	f := EntryFields{Room: vRoom, Seq: 1, Kind: EntryCreate, Created: vCreated, Label: "x"}
	e, err := NewEntry(keyA, f)
	if err != nil {
		t.Fatal(err)
	}
	f.Label = strings.Repeat("x", 2+maxEntry-len(e.Header())) // header of maxEntry+1 bytes
	if _, err := NewEntry(keyA, f); err == nil || err.Error() != "too_large: header size" {
		t.Fatalf("a header one byte over the limit: %v, want the writer's too_large: header size", err)
	}
	f.Label = f.Label[1:] // exactly the limit: past the writer's size check, refused only for the label
	if _, err := NewEntry(keyA, f); RefusalCode(err) == CodeTooLarge {
		t.Fatalf("a header of exactly the limit was refused for its size: %v", err)
	}
}
