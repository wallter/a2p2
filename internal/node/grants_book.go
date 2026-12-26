package node

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// GrantBookOpts is what a GrantBook needs of the computer it belongs to.
type GrantBookOpts struct {
	Store *store.Store
	Self  string // the full id of this computer
	Now   func() time.Time
	Rand  func([]byte)

	Shares func(computer string) bool                       // whether it shares a room with this one
	NameOf func(computer string) string                     // the name it gave itself, or ""
	Rooms  func(context.Context) (map[string]string, error) // the label of each room, by its id

	// Changed hears that a computer or device got or lost its permission. It
	// must not block. It may be nil.
	Changed func()
}

// GrantBook is the permissions of one computer.
type GrantBook struct {
	o       GrantBookOpts
	devices deviceWaits

	mu   sync.Mutex
	last []string // who may do what, as Changed last heard it
}

func NewGrantBook(o GrantBookOpts) *GrantBook { return &GrantBook{o: o} }

// The codes of a GrantRefusal, as the local API has them. Without one the request was wrong.
const (
	GrantNotAllowed = "not_allowed"
	GrantNotFound   = "not_found"
)

// GrantRefusal is why a person does not get what they asked for, in words for them.
type GrantRefusal struct{ Code, Msg string }

func (r *GrantRefusal) Error() string { return r.Msg }

func grantErr(format string, a ...any) error { return &GrantRefusal{Msg: fmt.Sprintf(format, a...)} }

func codedGrantErr(code, format string, a ...any) error {
	return &GrantRefusal{code, fmt.Sprintf(format, a...)}
}
