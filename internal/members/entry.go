package members

import "github.com/wallter/a2p2/internal/core"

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
