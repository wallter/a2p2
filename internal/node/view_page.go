package node

import "context"

// ViewOpts selects one read-only view and measures its rendered output.
// A thread pages forward from After. Both history views page backward
// from Before. All three display the selected messages oldest first.
type ViewOpts struct {
	Room, Before, Thread, After string
	Skipped                     bool
	Limit, MaxBytes             int
	// Fit returns the count to show from the selected end, or the bytes
	// needed for the first message when none fits.
	Fit func(entries []Entry, budget int) (n, need int)
	// MinEntryBytes, if set, must never exceed this entry's contribution to
	// the rendered page, even before labels are filled in.
	MinEntryBytes func(Entry) int
}

// A view window keeps the first entry that proves the page cannot fit.
// Exact sizing still chooses the final slice. An oversized first entry
// needs one more visible entry to price the continuation hint correctly.
type viewWindow struct {
	left  int
	floor func(Entry) int
}

func (o ViewOpts) window() viewWindow {
	if o.MaxBytes == 0 {
		return viewWindow{}
	}
	return viewWindow{left: o.MaxBytes, floor: o.MinEntryBytes}
}

func (w *viewWindow) more(e *Entry, count int) bool {
	if w.floor == nil {
		return true
	}
	w.left -= w.floor(*e)
	return w.left >= 0 || count == 1
}

// ViewPage records which texts were shown only after the complete result
// fits. These marks allow handled reports but never advance unread cursors.
func (s *Surface) ViewPage(ctx context.Context, agent string, o ViewOpts) ([]Entry, bool, error) {
	if o.Fit == nil || o.MaxBytes < MinInboxBytes || o.MaxBytes > MaxInboxBytes {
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
		es, err = s.history(ctx, agent, o.Room, o.Limit, histRead{before: o.Before, window: o.window()})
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
	n, need := o.Fit(es, o.MaxBytes)
	if need > 0 {
		return nil, false, codedErr(ErrorTooLarge, "the next whole message needs %d bytes, over the %d byte budget. Omit max_bytes to read this view without a cap", need, o.MaxBytes)
	}
	if err := s.showed(ctx, label, page(n), false); err != nil {
		return nil, false, err
	}
	return page(n), n < len(es), nil
}
