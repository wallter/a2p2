package core

import (
	"fmt"
	"strings"
	"testing"
)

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

func TestAnEntryAtTheMaximumGrantSizeFits(t *testing.T) {
	t.Parallel()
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

func TestAnEntryOneByteOverTheLimitIsRefused(t *testing.T) {
	t.Parallel()
	f := maxGrant()
	e, err := NewEntry(keyA, f)
	if err != nil {
		t.Fatal(err)
	}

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

func TestTheWriterRefusesAnEntryOneByteOverTheLimit(t *testing.T) {
	t.Parallel()
	f := EntryFields{Room: vRoom, Seq: 1, Kind: EntryCreate, Created: vCreated, Label: "x"}
	e, err := NewEntry(keyA, f)
	if err != nil {
		t.Fatal(err)
	}
	f.Label = strings.Repeat("x", 2+maxEntry-len(e.Header()))
	if _, err := NewEntry(keyA, f); err == nil || err.Error() != "too_large: header size" {
		t.Fatalf("a header one byte over the limit: %v, want the writer's too_large: header size", err)
	}
	f.Label = f.Label[1:]
	if _, err := NewEntry(keyA, f); RefusalCode(err) == CodeTooLarge {
		t.Fatalf("a header of exactly the limit was refused for its size: %v", err)
	}
}
