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
	Approve Right = "approve" // permission prompts; no operation needs it yet, so nobody can give it
)

// ParseRights checks what a person gave, and returns it in one order.
func ParseRights(words []string) ([]Right, error) {
	given := map[Right]bool{}
	for _, w := range words {
		switch r := Right(strings.TrimSpace(w)); r {
		case See, Write:
			given[r] = true
		case Approve:
			return nil, fmt.Errorf(`"approve" cannot be given yet: this version of a2p2 lets another computer see and write`)
		default:
			return nil, fmt.Errorf(`%.40q is not a right: give "see", or "see" and "write"`, w)
		}
	}
	if !given[See] {
		return nil, fmt.Errorf(`"see" is missing: it is the least another computer can get, and "write" goes with it`)
	}
	return slices.DeleteFunc([]Right{See, Write}, func(r Right) bool { return !given[r] }), nil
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
