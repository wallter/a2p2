package store

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

// The runs against a plain set of numbers: after any batches of changes to one
// stream, they hold exactly the positions whose last change left no live text.
func TestRunsAndMissingEqualASetOfNumbersAfterAnyChanges(t *testing.T) {
	t.Parallel()
	const last = 40
	stream := [2]string{"author", "epoch"}
	reasons := []string{ReasonLive, ReasonMissing, ReasonExpired, ReasonWithdrawn}
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		rt := roomText{}
		set := map[int64]textNote{}
		for step := range 30 {
			var notes []textNote
			for range 1 + rng.Intn(12) {
				seq := 1 + rng.Int63n(last)
				n := textNote{author: stream[0], epoch: stream[1], seq: seq, reason: reasons[rng.Intn(len(reasons))],
					id: fmt.Sprint("m", seq), created: rng.Int63n(1000)}
				notes = append(notes, n)
				if n.reason == ReasonLive {
					delete(set, seq)
				} else {
					set[seq] = n
				}
			}
			before, was := rt[stream], streamText{}
			if before != nil {
				was = streamText{slices.Clone(before.runs), slices.Clone(before.missing)}
			}
			rt = rt.with(notes)
			// A reader may still hold the text of the commit before.
			if before != nil && !reflect.DeepEqual(*before, was) {
				t.Fatalf("seed %d step %d: with changed the value it began from", seed, step)
			}

			var runs []span
			var missing []missingText
			for n := int64(1); n <= last; n++ {
				note, ok := set[n]
				if !ok {
					continue
				}
				if k := len(runs); k > 0 && runs[k-1].hi == n-1 {
					runs[k-1].hi = n
				} else {
					runs = append(runs, span{n, n})
				}
				if note.reason == ReasonMissing {
					missing = append(missing, missingText{n, note.id, note.created})
				}
			}
			got := rt[stream]
			if (got == nil) != (len(set) == 0) {
				t.Fatalf("seed %d step %d: stream kept %v with %d positions without text", seed, step, got != nil, len(set))
			}
			if got == nil {
				continue
			}
			if !slices.Equal(got.runs, runs) || !slices.Equal(got.missing, missing) {
				t.Fatalf("seed %d step %d:\nruns    %v\nwant    %v\nmissing %v\nwant    %v", seed, step, got.runs, runs, got.missing, missing)
			}

			// Listed again as numbers, up to contig, with the live texts that are
			// past retention in between.
			contig := rng.Int63n(last + 1)
			var extra, want []int64
			for n := int64(1); n <= contig; n++ {
				if _, ok := set[n]; ok {
					want = append(want, n)
				} else if rng.Intn(4) == 0 {
					extra, want = append(extra, n), append(want, n)
				}
			}
			if all := expandMerged(got.runs, extra, contig); !slices.Equal(all, want) {
				t.Fatalf("seed %d step %d: up to %d with %v: got %v, want %v", seed, step, contig, extra, all, want)
			}
		}
	}
}
