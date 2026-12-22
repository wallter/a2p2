package members

import (
	"crypto/sha512"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
)

// The model the tests search with: an entry's id is a hash of its fields.
var final = ruleSet{idOf: entry.hash}

func resolveSet(entries []entry) State { return final.resolve(entries) }

// resolve judges a set without a pinned create entry.
func (r ruleSet) resolve(entries []entry) State {
	return r.resolveShared(entries, map[string]*State{}, "")
}

func newEntry(e entry) entry {
	e.Parents = append([]string(nil), e.Parents...)
	sort.Strings(e.Parents)
	e.ID = e.hash()
	return e
}

func (e entry) hash() string {
	var b strings.Builder
	fields := []string{e.Author, strconv.FormatInt(e.Seq, 10), e.Prev, strings.Join(e.Parents, ","), string(e.Kind), e.Target}
	if e.History || len(e.From) > 0 {
		fields = append(fields, strconv.FormatBool(e.History))
		for _, a := range sortedKeys(e.From) {
			fields = append(fields, a, strings.Join(e.From[a], ","))
		}
	}
	for _, s := range fields {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	}
	sum := sha512.Sum384([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}
