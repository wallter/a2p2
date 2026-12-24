package store

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestTheStartOfAStreamIsDecodedOnceAndAgainOnlyAfterARestart(t *testing.T) {
	t.Parallel()
	s, path := openTest(t)
	a := testKey("author")
	first := mk(t, a, core.RecordFields{Epoch: headEpoch(1), Text: "one"})
	next := mk(t, a, core.RecordFields{Epoch: headEpoch(2), Links: []core.Link{{Epoch: headEpoch(1), Seq: 1, ID: first.ID()}}, Text: "two"})
	put(t, s, first, t0)
	put(t, s, next, t0)
	look := func(s *Store, decoded int) {
		t.Helper()
		if err := s.View(t.Context(), func(rd *Reader) error {
			got, err := rd.Streams(testRoom)
			if err != nil {
				return err
			}
			if len(got) != 2 || got[0].First.ID != first.ID() || len(got[0].First.Links) != 0 ||
				got[1].First.ID != next.ID() || !reflect.DeepEqual(got[1].First.Links, []StreamPos{{headEpoch(1), 1}}) {
				t.Errorf("streams %+v", got)
			}
			if rd.read != decoded {
				t.Errorf("decoded %d records, want %d", rd.read, decoded)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	look(s, 2)
	look(s, 0)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenTest(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	look(s, 2)
}

func TestTheStartsKeptHaveALimit(t *testing.T) {
	t.Parallel()
	var c streamStarts
	for i := range startsMax + 100 {
		c.put(fmt.Sprint(i), nil)
	}
	if _, ok := c.get(fmt.Sprint(startsMax + 99)); !ok || len(c.m) != startsMax {
		t.Fatalf("%d kept, the newest among them: %v", len(c.m), ok)
	}
}
