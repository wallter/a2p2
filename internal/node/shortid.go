package node

// Short message ids (DESIGN section 6). A message id is 64 hex
// characters; people and agents copy it into reply, ack, thread, before,
// replaces and trace. Every surface that takes one also takes a prefix of
// at least MinIDPrefix hex characters that names exactly one message an
// agent of this machine may read (resolveID), and the CLI's and the MCP
// tools' text shows ShortIDLen characters. JSON keeps full ids. An entry
// whose short id another message held here shares is marked IDsFull, and
// shown with its ids in full, so that a short id shown always resolves.

import (
	"context"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

// ShortIDLen is how many hex characters of a message id the text of the
// CLI and the MCP tools shows; MinIDPrefix is the shortest prefix taken.
const (
	ShortIDLen  = 12
	MinIDPrefix = ShortIDLen
	fullIDLen   = 64
)

// shortLen is ShortIDLen and MinIDPrefix; a test lowers it, so that two
// messages share a short id without hashing 2^48 headers.
var shortLen = ShortIDLen

// ShortID is message id id as text shows it: its first ShortIDLen
// characters when it is a full message id, else id unchanged (a request
// id, or "").
func ShortID(id string) string {
	if len(id) == fullIDLen && isLowerHex(id) {
		return id[:shortLen]
	}
	return id
}

// The marks before a message id in the key of a notice about it: its text
// expired here, or its author is no longer admitted.
const (
	expiredMark = "x:"
	voidedMark  = "v:"
)

// cutNotice splits an entry's key into a notice's mark, if it has one, and
// the message id.
func cutNotice(key string) (mark, id string) {
	for _, m := range []string{expiredMark, voidedMark} {
		if id, ok := strings.CutPrefix(key, m); ok {
			return m, id
		}
	}
	return "", key
}

// resolveID is message id id in full: a prefix of MinIDPrefix to 63 hex
// characters (either case, and after a notice's mark, which it keeps) becomes the one
// message of the rooms held here, whose author is not hidden, that it
// starts. Anything else is returned as given, and the caller's exact
// lookup decides. A prefix that names no message is also returned as
// given, so the caller says it is not held; one that names more than one
// is refused without naming them; one shorter than MinIDPrefix is
// refused.
func (s *Surface) resolveID(ctx context.Context, id string) (string, error) {
	keep, id := cutNotice(id)
	low := strings.ToLower(id)
	if !isLowerHex(low) || len(low) >= fullIDLen {
		if len(low) == fullIDLen && isLowerHex(low) {
			return keep + low, nil
		}
		return keep + id, nil
	}
	if len(low) < shortLen {
		return "", userErr("message id %s is too short: give at least %d of its hex characters, as inbox shows them", id, shortLen)
	}
	rooms, err := s.m.st.LogRooms(ctx)
	if err != nil {
		return "", err
	}
	byRoom := map[string][]string{}
	var order []string
	crowded := false
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, r := range rooms {
			ids, err := rd.MessageIDs(r.ID, low, prefixScan)
			if err != nil {
				return err
			}
			// So many alike that hidden ones might keep a second visible
			// one out of view: refused as naming more than one.
			crowded = crowded || len(ids) == prefixScan
			if len(ids) > 0 {
				byRoom[r.ID] = ids
				order = append(order, r.ID)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	var found []string
	for _, room := range order {
		// Only what a reader here may be shown counts: not the records
		// of an author no longer admitted (roomView.hidden).
		err := s.m.view(ctx, room, func(v *roomView) error {
			for _, c := range byRoom[room] {
				if r, err := v.get(c); err != nil {
					return err
				} else if r != nil {
					found = append(found, c)
				}
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	switch {
	case crowded:
	case len(found) == 0:
		return keep + id, nil
	case len(found) == 1:
		return keep + found[0], nil
	}
	return "", userErr("message id %s names more than one message here: give more of its characters", id)
}

// prefixScan is how many messages of one room a prefix is compared with:
// enough that records of hidden authors cannot crowd a second visible
// match out of the count.
const prefixScan = 16

// resolveIDs is resolveID of each non-empty *id, in place.
func (s *Surface) resolveIDs(ctx context.Context, ids ...*string) error {
	for _, p := range ids {
		if *p == "" {
			continue
		}
		full, err := s.resolveID(ctx, *p)
		if err != nil {
			return err
		}
		*p = full
	}
	return nil
}

// markShortShared sets IDsFull on each entry of es whose own, parent's or
// thread's short id another message held here starts with too: text then
// shows that entry's ids in full, which resolve where a short one would
// be refused as naming more than one message.
func (s *Surface) markShortShared(ctx context.Context, es []Entry) error {
	if len(es) == 0 {
		return nil
	}
	rooms, err := s.m.st.LogRooms(ctx)
	if err != nil {
		return err
	}
	shared := map[string]bool{}
	return s.m.st.View(ctx, func(rd *store.Reader) error {
		// A short id is shown only when the one message held here that
		// starts with it is id itself: not when another starts with it
		// too, nor when id is not held and another is (an unheld parent),
		// since the short id would then lead to that other message.
		check := func(id string) (bool, error) {
			p := ShortID(id)
			if p == id {
				return false, nil
			}
			if v, ok := shared[id]; ok {
				return v, nil
			}
			var all []string
			for _, r := range rooms {
				ids, err := rd.MessageIDs(r.ID, p, 2)
				if err != nil {
					return false, err
				}
				if all = append(all, ids...); len(all) > 1 {
					break
				}
			}
			x := len(all) > 1 || len(all) == 1 && all[0] != id
			shared[id] = x
			return x, nil
		}
		for i := range es {
			for _, id := range []string{es[i].ID, es[i].Parent, es[i].Thread} {
				if id == "" {
					continue
				}
				x, err := check(id)
				if err != nil {
					return err
				}
				if x {
					es[i].IDsFull = true
					break
				}
			}
		}
		return nil
	})
}
