package node

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// ShortKey is the short form of an entry's key or version that seen takes.
func ShortKey(key string) string {
	mark, id := cutNotice(key)
	return mark + ShortID(id)
}

func isShort(id string) bool {
	return len(id) >= shortLen && len(id) < fullIDLen && core.IsLowerHex(id)
}

// fullKeys completes short keys. A key is the id of a message, or of the
// record that changed it. One that names no record stays as it is, and is
// refused as not shown; one that several share is refused with their ids, by
// its index in reads.
func (s *Surface) fullKeys(ctx context.Context, reads []store.Read) ([]store.Read, map[int][]string, error) {
	out, shared := slices.Clone(reads), map[int][]string{}
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		for i := range out {
			r := &out[i]
			if strings.HasPrefix(r.Key, "q_") {
				continue
			}
			if err := CheckMessagePrefix(r.Key); err != nil {
				return err
			}
			mark, id := cutNotice(r.Key)
			if id = strings.ToLower(id); !isShort(id) {
				continue
			}
			found, err := rd.RecordsWithPrefix(ctx, id, prefixScan)
			if err != nil {
				return err
			}
			ids := slices.Collect(maps.Keys(found))
			switch len(ids) {
			case 0:
			case 1:
				r.Key = mark + ids[0]
			default:
				shared[i] = slices.Sorted(maps.Keys(found))
			}
		}
		return nil
	})
	return out, shared, err
}

// fullVersions completes the versions: none is the message as first sent (an
// entry without a text has none), and a short one is the version last shown,
// if it is the only one of the message that starts so. What names another
// version than the one shown stays as it is, and is refused. shared
// holds those that several versions share, by index in reads.
func (v *roomView) fullVersions(g *agentState, reads []store.Read) (out []store.Read, shared map[int][]string, err error) {
	out, shared = slices.Clone(reads), map[int][]string{}
	for i := range out {
		r := &out[i]
		listed, ok := g.receipts[r.Key]
		if !ok || listed == "" || r.Version == listed {
			continue
		}
		_, id := cutNotice(r.Key)
		if r.Version == "" {
			r.Version = id
			continue
		}
		short := strings.ToLower(r.Version)
		if !isShort(short) || !strings.HasPrefix(listed, short) {
			continue
		}
		edits, err := v.counted(id, core.KindReplace)
		if err != nil {
			return nil, nil, err
		}
		same := []string{listed}
		if id != listed && strings.HasPrefix(id, short) {
			same = append(same, id)
		}
		for _, e := range edits {
			if e.id != listed && strings.HasPrefix(e.id, short) {
				same = append(same, e.id)
			}
		}
		if len(same) > 1 {
			slices.Sort(same)
			shared[i] = same
			continue
		}
		r.Version = listed
	}
	return out, shared, nil
}
