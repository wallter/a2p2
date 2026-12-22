package node

import (
	"context"
	"github.com/wallter/a2p2/internal/core"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

const (
	ShortIDLen  = 12
	MinIDPrefix = ShortIDLen
	fullIDLen   = 64
)

var shortLen = ShortIDLen

func ShortID(id string) string {
	if len(id) == fullIDLen && core.IsLowerHex(id) {
		return id[:shortLen]
	}
	return id
}

const (
	expiredMark = "x:"
	voidedMark  = "v:"
)

func cutNotice(key string) (mark, id string) {
	for _, m := range []string{expiredMark, voidedMark} {
		if id, ok := strings.CutPrefix(key, m); ok {
			return m, id
		}
	}
	return "", key
}

func CheckMessagePrefix(key string) error {
	_, id := cutNotice(key)
	if len(id) < shortLen && core.IsLowerHex(strings.ToLower(id)) {
		return userErr("message id %s is too short: give at least %d of its hex characters, as inbox shows them", id, shortLen)
	}
	return nil
}

func (s *Surface) resolveID(ctx context.Context, id string) (string, error) {
	if err := CheckMessagePrefix(id); err != nil {
		return "", err
	}
	keep, id := cutNotice(id)
	low := strings.ToLower(id)
	if !core.IsLowerHex(low) || len(low) >= fullIDLen {
		if len(low) == fullIDLen && core.IsLowerHex(low) {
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

const prefixScan = 16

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

func (s *Surface) markShortShared(ctx context.Context, es []Entry) error {
	prefixes := make(map[string]string)
	for i := range es {
		e := &es[i]
		for _, id := range [...]string{e.ID, e.Parent, e.Thread, e.Key, e.Version} {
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
		if shared[e.ID] || shared[e.Parent] || shared[e.Thread] || shared[e.Key] || shared[e.Version] {
			e.IDsFull = true
		}
	}
	return nil
}
