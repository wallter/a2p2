package node

import "context"

type ViewOpts struct {
	// Before is where a history page ends and, in a thread view that has
	// After, the first message the page stops short of.
	Room, Before, Thread, After string
	Skipped                     bool
	Limit, MaxBytes             int

	// Soft says that MaxBytes is a default the reader did not ask for: a
	// view is then never refused, and a message too large for it comes whole.
	Soft bool

	Fit func(entries []Entry, budget int) (n, need int)

	// Ends, when set, makes a thread view without After the thread's first
	// message and its newest ones. It reports how many of the newest fit
	// beside the first, and need when the first alone does not fit.
	Ends func(entries []Entry, budget int) (tail, need int)

	MinEntryBytes func(Entry) int
}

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
		if o.Room != "" || o.Skipped || o.Limit != 0 {
			return nil, false, userErr("thread accepts after. Omit room, skipped and limit")
		}
		if o.Before != "" && o.After == "" {
			return nil, false, userErr("with a thread, before goes with after, as the view's note gives them")
		}
		ends := o.After == "" && o.Ends != nil
		if ends {
			o.MinEntryBytes = nil
		}
		es, err = s.threadAfter(ctx, o)
		if err == nil && ends {
			return s.threadEnds(ctx, label, es, o)
		}
	case o.After != "":
		return nil, false, userErr("after requires a thread")
	case o.Skipped:
		es, err = s.skipped(ctx, label, o)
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
		if !o.Soft {
			return nil, false, viewTooLarge(need, o.MaxBytes)
		}
		n = 1
	}
	if _, err := s.showed(ctx, label, page(n), false); err != nil {
		return nil, false, err
	}
	return page(n), n < len(es), nil
}

func viewTooLarge(need, budget int) error {
	return codedErr(ErrorTooLarge, "the next whole message needs %d bytes, over the %d byte budget. Omit max_bytes to read it whole", need, budget)
}

// threadEnds keeps the first message of a thread and as many of the newest as
// fit, and records that only those were shown.
func (s *Surface) threadEnds(ctx context.Context, label string, es []Entry, o ViewOpts) ([]Entry, bool, error) {
	if len(es) == 0 {
		return es, false, nil
	}
	tail, need := o.Ends(es, o.MaxBytes)
	switch {
	case o.Soft:
		tail = max(tail, min(1, len(es)-1))
	case need > 0:
		return nil, false, viewTooLarge(need, o.MaxBytes)
	}
	shown := es
	if tail < len(es)-1 {
		shown = append([]Entry{es[0]}, es[len(es)-tail:]...)
	}
	if _, err := s.showed(ctx, label, shown, false); err != nil {
		return nil, false, err
	}
	return shown, len(shown) < len(es), nil
}
