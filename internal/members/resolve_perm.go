package members

import (
	"crypto/sha512"
	"encoding/hex"
	"sort"
)

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// PermissionOf is what the given grants let a machine read. grant returns the
// history flag and the heads of one of them.
func PermissionOf(grants []string, grant func(id string) (history bool, from map[string][]string)) Permission {
	sort.Strings(grants)
	p := Permission{Grants: grants, All: len(grants) > 0, Closed: len(grants) == 0}
	heads := map[string]map[string]bool{}
	for _, g := range grants {
		history, from := grant(g)
		if history {
			continue
		}
		p.All = false
		for a, ids := range from {
			if heads[a] == nil {
				heads[a] = map[string]bool{}
			}
			for _, id := range ids {
				heads[a][id] = true
			}
		}
	}
	if len(heads) > 0 {
		p.From = map[string][]string{}
		for a, ids := range heads {
			p.From[a] = sortedKeys(ids)
		}
	}
	return p
}

func grantsIn(es map[string]entry) func(string) (bool, map[string][]string) {
	return func(id string) (bool, map[string][]string) { return es[id].History, es[id].From }
}

func roomOf(es []entry, root string) string {
	for _, e := range es {
		if e.ID == root {
			return e.room
		}
	}
	return ""
}

func removalKey(k string) string {
	sum := sha512.Sum384([]byte(k))
	return "r" + hex.EncodeToString(sum[:32])
}
