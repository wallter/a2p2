package members

// The room's permissions and room: the grants merged into one
// permission, the signed room, and the removal group a key names.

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

// permissionOf merges the grants' history permissions: the more
// restrictive applies.
func permissionOf(es map[string]entry, grants []string) Permission {
	sort.Strings(grants)
	p := Permission{Grants: grants, All: len(grants) > 0, Closed: len(grants) == 0}
	heads := map[string]map[string]bool{}
	for _, g := range grants {
		if es[g].History {
			continue
		}
		p.All = false
		for a, ids := range es[g].From {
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

// roomOf is the signed room of the entry with id root in es.
func roomOf(es []entry, root string) string {
	for _, e := range es {
		if e.ID == root {
			return e.room
		}
	}
	return ""
}

// removalKey names the removal group k (a fork key: the target and the
// period the removal ends) in byKey, apart from entry ids by its "r":
// "r" and the first 32 bytes of SHA-384(k), as wide as an id (D75), so
// two groups never share a name (D78; it was 8 bytes).
func removalKey(k string) string {
	sum := sha512.Sum384([]byte(k))
	return "r" + hex.EncodeToString(sum[:32])
}
