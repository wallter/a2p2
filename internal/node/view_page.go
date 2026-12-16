package node

import "context"

// ViewOpts selects one read-only view and measures its rendered output.
// A thread pages forward from After. Both history views page backward
// from Before. All three display the selected messages oldest first.
type ViewOpts struct {
	Room, Before, Thread, After string
	Skipped                     bool
	Limit, MaxBytes             int
	Size                        func(entries []Entry, partial bool) int
	// MinEntryBytes, if set, must never exceed this entry's contribution to
	// Size, even before labels are filled in. It lets a thread stop early.
	MinEntryBytes func(Entry) int
}

// ViewPage records which texts were shown only after the complete result
// fits. These marks allow handled reports but never advance unread cursors.
func (s *Surface) ViewPage(ctx context.Context, agent string, o ViewOpts) ([]Entry, bool, error) {
	if o.Size == nil || o.MaxBytes < MinInboxBytes || o.MaxBytes > MaxInboxBytes {
		return nil, false, userErr("view page requires a byte budget between %d and %d", MinInboxBytes, MaxInboxBytes)
	}
	label, err := s.label(agent)
	if err != nil {
		return nil, false, err
	}
	var es []Entry
	forward := o.Thread != ""
	switch {
	case forward:
		if o.Room != "" || o.Before != "" || o.Skipped || o.Limit != 0 {
			return nil, false, userErr("thread accepts after. Omit room, before, skipped and limit")
		}
		es, err = s.threadAfter(ctx, o)
	case o.After != "":
		return nil, false, userErr("after requires a thread")
	case o.Skipped:
		es, err = s.skipped(ctx, label, o.Room, o.Before, o.Limit)
	default:
		es, err = s.history(ctx, agent, o.Room, o.Limit, histRead{before: o.Before})
	}
	if err != nil {
		return nil, false, err
	}
	page := func(n int) []Entry {
		if forward {
			return es[:n]
		}
		return es[len(es)-n:]
	}
	n, need := FitPage(len(es), o.MaxBytes, func(n int) int {
		return o.Size(page(n), n < len(es))
	})
	if need > 0 {
		return nil, false, codedErr(ErrorTooLarge, "the next whole message needs %d bytes, over the %d byte budget. Omit max_bytes to read this view without a cap", need, o.MaxBytes)
	}
	if err := s.showed(ctx, label, page(n), false); err != nil {
		return nil, false, err
	}
	return page(n), n < len(es), nil
}
