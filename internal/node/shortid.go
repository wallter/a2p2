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

// CheckMessagePrefix rejects short hex prefixes without a lookup.
// Non-hex keys, including request IDs, still need the daemon's exact lookup.
func CheckMessagePrefix(key string) error {
	_, id := cutNotice(key)
	if len(id) < shortLen && isLowerHex(strings.ToLower(id)) {
		return userErr("message id %s is too short: give at least %d of its hex characters, as inbox shows them", id, shortLen)
	}
	return nil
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
	if err := CheckMessagePrefix(id); err != nil {
		return "", err
	}
	keep, id := cutNotice(id)
	low := strings.ToLower(id)
	if !isLowerHex(low) || len(low) >= fullIDLen {
		if len(low) == fullIDLen && isLowerHex(low) {
			return keep + low, nil
		}
		return keep + id, nil
	}
	var found string
	var ambiguous bool
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		byRoom, crowded, err := rd.MessageIDs(ctx, low, prefixScan)
		if err != nil || crowded {
			ambiguous = crowded
			return err
		}
		// Check membership in the same snapshot as the prefix range.
		for room, matches := range byRoom {
			v := roomView{rd: rd, room: room, self: s.m.ID}
			if err := v.loadMembers(); err != nil {
				return err
			}
			for _, candidate := range matches {
				if v.hidden(candidate.Author) {
					continue
				}
				if found != "" {
					ambiguous = true
					return nil
				}
				found = candidate.ID
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if ambiguous {
		return "", userErr("message id %s names more than one message here: give more of its characters", id)
	}
	if found == "" {
		return keep + id, nil
	}
	return keep + found, nil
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
	prefixes := make(map[string]string)
	for i := range es {
		e := &es[i]
		for _, id := range [...]string{e.ID, e.Parent, e.Thread} {
			if id == "" || prefixes[id] != "" {
				continue
			}
			if prefix := ShortID(id); prefix != id {
				prefixes[id] = prefix
			}
		}
	}
	shared, err := s.m.st.ConflictingMessageIDs(ctx, prefixes)
	if err != nil {
		return err
	}
	for i := range es {
		e := &es[i]
		if shared[e.ID] || shared[e.Parent] || shared[e.Thread] {
			e.IDsFull = true
		}
	}
	return nil
}
