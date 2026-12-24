package store

import (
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

func TestTheStartsKeptHaveALimitInBytes(t *testing.T) {
	t.Parallel()
	for _, links := range []int{0, 1, 100} {
		var c streamStarts
		n := 2*startsMax/sizeOfStart(headEpoch(0), manyLinks(links)) + 1
		for i := range n {
			c.put(headEpoch(i), manyLinks(links))
			c.put(headEpoch(i), manyLinks(links)) // twice charges once
		}
		held := 0
		for id, l := range c.m {
			held += sizeOfStart(id, l)
		}
		if _, ok := c.get(headEpoch(n - 1)); !ok || held != c.size || held > startsMax || held < startsMax*9/10 {
			t.Fatalf("%d links: %d of %d kept in %d bytes, counted as %d, the newest among them: %v", links, len(c.m), n, held, c.size, ok)
		}
	}
	var c streamStarts
	c.put("a", nil)
	c.put("huge", manyLinks(startsMax/16))
	if _, ok := c.get("a"); !ok || len(c.m) != 1 {
		t.Fatalf("%d kept after one too large for the cache", len(c.m))
	}
}

func manyLinks(n int) []StreamPos {
	out := make([]StreamPos, n)
	for i := range out {
		out[i] = StreamPos{headEpoch(i), 1}
	}
	return out
}
