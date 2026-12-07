package node

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// A stranger's pull whose detail holds about 250,000 positions in nb and
// as many in w, as a 4 MiB body can, is checked in linear time: refused
// or accepted well inside a second, and a w that is not a subset of nb,
// or not ascending, is still refused.
//
// Requirements: N1
func TestAHugeDetailListIsCheckedInLinearTime(t *testing.T) {
	const n = 250000
	nb := make([]int64, n)
	w := make([]int64, n)
	for i := range nb {
		nb[i] = int64(i + 2)
		w[i] = int64(i + 2)
	}
	d := func(nb, w []int64) []store.StreamDetail {
		return []store.StreamDetail{{E: "00000000000000aa", C: n + 2, X: 1, NB: nb, W: w}}
	}
	timed := func(name string, dd []store.StreamDetail, wantErr bool) {
		t.Helper()
		start := time.Now()
		err := checkDetail(dd)
		if el := time.Since(start); el > 500*time.Millisecond {
			t.Errorf("%s: took %v", name, el)
		}
		if (err != nil) != wantErr {
			t.Errorf("%s: err = %v, want error %v", name, err, wantErr)
		}
	}
	timed("w equal to nb", d(nb, w), false)
	var evens []int64
	for i := 0; i < n; i += 2 {
		evens = append(evens, w[i])
	}
	timed("w half of nb", d(nb, evens), false)
	notSub := append([]int64(nil), w...)
	notSub[n-1] = n + 2 // in range of c, not in nb? nb ends at n+1
	timed("w not a subset", d(nb, notSub), true)
	unordered := append([]int64(nil), w...)
	unordered[0], unordered[n-1] = unordered[n-1], unordered[0]
	timed("w unordered", d(nb, unordered), true)
	timed("w longer than nb", d(nb[:10], w), true)
}
