package grants

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Opts is what a Book needs of the computer it belongs to.
type Opts struct {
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

// Book is the permissions of one computer.
type Book struct {
	o       Opts
	devices deviceWaits

	mu   sync.Mutex
	last []string // who may do what, as Changed last heard it
}

func New(o Opts) *Book { return &Book{o: o} }

// The codes of a Refusal, as the local API has them. Without one the request was wrong.
const (
	CodeNotAllowed = "not_allowed"
	CodeNotFound   = "not_found"
)

// Refusal is why a person does not get what they asked for, in words for them.
type Refusal struct{ Code, Msg string }

func (r *Refusal) Error() string { return r.Msg }

func userErr(format string, a ...any) error { return &Refusal{Msg: fmt.Sprintf(format, a...)} }

func codedErr(code, format string, a ...any) error { return &Refusal{code, fmt.Sprintf(format, a...)} }
