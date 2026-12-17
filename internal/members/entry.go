package members

import (
	"crypto/sha512"
	"encoding/hex"
	"github.com/wallter/a2p2/internal/core"
	"sort"
	"strconv"
	"strings"
)

type entryKind string

const (
	kCreate entryKind = "create"
	kAdd    entryKind = "add"
	kRemove entryKind = "remove"
	kAdmin  entryKind = "admin"
)

type entry struct {
	ID      string
	Author  string
	Seq     int64
	Prev    string
	Parents []string
	Kind    entryKind
	Target  string

	History bool
	From    map[string][]string

	src  *core.VerifiedEntry
	room string
	size int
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
