package remote

import (
	"fmt"
	"slices"
	"strings"
)

// Right is one word of what another computer may do here. A stored word that
// this version does not know gives nothing.
type Right string

const (
	See     Right = "see"     // what the page here shows its person
	Write   Right = "write"   // messages, as the person here
	Approve Right = "approve" // permission prompts: see them and answer each, once; never given unless named
)

// ParseRights checks what a person gave, and returns it in one order. Approve
// brings see with it, not write.
func ParseRights(words []string) ([]Right, error) {
	given := map[Right]bool{}
	for _, w := range words {
		switch r := Right(strings.TrimSpace(w)); r {
		case See, Write:
			given[r] = true
		case Approve:
			given[r], given[See] = true, true
		default:
			return nil, fmt.Errorf(`%.40q is not a right: give "see", "write" or "approve"`, w)
		}
	}
	if !given[See] {
		return nil, fmt.Errorf(`"see" is missing: it is the least another computer can get, and "write" goes with it`)
	}
	return slices.DeleteFunc([]Right{See, Write, Approve}, func(r Right) bool { return !given[r] }), nil
}

// JoinRights and SplitRights are the stored form.
func JoinRights(rs []Right) string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = string(r)
	}
	return strings.Join(out, ",")
}

func SplitRights(s string) []Right {
	var out []Right
	for w := range strings.SplitSeq(s, ",") {
		if w != "" {
			out = append(out, Right(w))
		}
	}
	return out
}
