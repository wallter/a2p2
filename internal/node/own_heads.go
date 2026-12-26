package node

import (
	"errors"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// maxAheadHeads bounds the ends a machine whose clock is wrong again and again
// leaves unlinked, well under store.MaxHeadsPerAuthor.
const maxAheadHeads = store.MaxHeadsPerAuthor / 2

// ownHeads is the ends of the author's streams: what no other stream links to.
func (v *roomView) ownHeads(author string) ([]core.Link, error) {
	return v.headsUpTo(author, func(s streamKey) int64 { return v.contig[s] })
}

// startLinks is what a new stream of this machine continues: its own ends.
// Records dated so far ahead that the others do not take them yet are left
// out, with all that follows them, or the new stream would wait for them too.
// parted says that some were.
func (v *roomView) startLinks(author string) (links []core.Link, parted bool, err error) {
	all, err := v.ownHeads(author)
	if err != nil || len(all) == 0 || len(all) >= maxAheadHeads {
		return all, false, err
	}
	ahead, err := v.ownAhead(author)
	if err != nil || len(ahead) == 0 {
		return all, false, err
	}
	upTo := func(s streamKey) int64 {
		if seq, ok := ahead[s.epoch]; ok {
			return seq - 1
		}
		return v.contig[s]
	}
	for again := true; again; {
		again = false
		for s, first := range v.first {
			if s.author != author || upTo(s) == 0 {
				continue
			}
			for _, l := range first.Links {
				if l.Seq > upTo(streamKey{author, l.Epoch}) {
					ahead[s.epoch], again = 1, true
				}
			}
		}
	}
	links, err = v.headsUpTo(author, upTo)
	return links, true, err
}

// ownAhead is the first position of each stream that the others do not take yet.
func (v *roomView) ownAhead(author string) (map[string]int64, error) {
	return v.rd.FirstAfter(v.room, author, v.now.Add(store.FutureSlack))
}

func (v *roomView) headsUpTo(author string, upTo func(streamKey) int64) ([]core.Link, error) {
	covered := make(map[string]bool)
	for k, first := range v.first {
		if k.author != author || upTo(k) == 0 {
			continue
		}
		for _, link := range first.Links {
			if link.Seq == upTo(streamKey{author, link.Epoch}) {
				covered[link.Epoch] = true
			}
		}
	}
	var out []core.Link
	for _, s := range v.streams {
		n := upTo(streamKey{s.Author, s.Epoch})
		if s.Author != author || n == 0 || covered[s.Epoch] {
			continue
		}
		r, err := v.at(streamKey{author, s.Epoch}, n, 1)
		if err != nil {
			return nil, err
		}
		if r == nil {
			return nil, errors.New("own stream lost a record")
		}
		out = append(out, core.Link{Epoch: s.Epoch, Seq: n, ID: r.id})
	}
	slices.SortFunc(out, func(a, b core.Link) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
