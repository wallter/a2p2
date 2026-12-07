package members

import (
	"crypto/sha512"
	"encoding/hex"
	"strconv"
	"testing"
)

// A removal group is named by 32 bytes of SHA-384 of its fork key, as
// wide as an id (D75, D78), not 8: two distinct groups never share a name
// in byKey, so a grant cannot be resolved against another group's
// removal. Checked over many distinct groups, and against the digest.
//
// Requirements: T5
func TestRemovalGroupsNeverShareAnID(t *testing.T) {
	seen := map[string]string{}
	for i := 0; i < 200000; i++ {
		k := "target" + strconv.Itoa(i%97) + "|period" + strconv.Itoa(i)
		id := removalKey(k)
		if len(id) != 1+64 || id[0] != 'r' {
			t.Fatalf("%q names %q", k, id)
		}
		if other, ok := seen[id]; ok {
			t.Fatalf("%q and %q share %s", k, other, id)
		}
		seen[id] = k
	}
	sum := sha512.Sum384([]byte("x"))
	if removalKey("x") != "r"+hex.EncodeToString(sum[:32]) {
		t.Fatal("not the first 32 bytes of SHA-384")
	}
}
