package node

import (
	"errors"
	"time"
	"unicode/utf8"
)

// A reader's byte budget for one inbox read (D70, D72). The MCP inbox
// tool applies DefaultInboxBytes when its caller gives none, and reads a
// larger max_bytes as MaxInboxBytes; the local API and the CLI apply none
// unless asked. The bounds keep one result under what the harnesses keep
// in context: Claude Code warns past 10,000 tokens and saves a result to
// a file past 25,000, and its inbox results were measured at 1.54 to 3.44
// bytes a token (2.05 for short entries). The default still holds one
// plain 16 KiB text, and the ceiling every field of an entry but its text,
// at their largest, with room for text_cut (TestAnEntryAtItsLargestBesidesItsTextFitsTheCeiling).
const (
	DefaultInboxBytes = 18000
	MinInboxBytes     = 512
	MaxInboxBytes     = 32000
)

// NeedSlack is what a refusal adds to the size it measured when it names
// the max_bytes to ask again with: an entry that arrives between the two
// calls can lengthen more's digits, or start a stream fetching.
const NeedSlack = 32

// InboxOpts is how much one inbox read returns.
type InboxOpts struct {
	// Limit: at most this many entries (0: DefaultInboxLimit; above
	// MaxInboxLimit: MaxInboxLimit).
	Limit int
	// Wait: how long to wait for an entry when there is none (at most
	// MaxWait).
	Wait time.Duration
	// MaxBytes, when not 0 (MinInboxBytes to MaxInboxBytes): the result,
	// as Size measures it, stays within it. Entries are taken oldest first
	// while it fits (FitPage); the rest is not returned and keeps no
	// receipt. An oldest entry that fits no budget at all is returned with
	// its text cut to fit (Entry.TextCut).
	MaxBytes int
	// Level, when not "": the read first sets agent's level in its room,
	// or every room, as Levels does (U2), and lists them in LevelsSet. The
	// budget is checked against the inbox as it will be at that level
	// before the level is set, so a read refused for its budget changes
	// nothing.
	Level string
	// Size is the bytes of the result showing v as the caller renders it.
	// The surface knows no result's shape: the local API gives the MCP
	// tool's, including the reader's preview policy. Required with MaxBytes.
	Size func(v InboxView) int
	// Fit optionally measures a growing prefix without rendering earlier
	// entries again. Same result as FitPage using Size, with More fixed.
	Fit func(v InboxView, budget int) (n, need int)
	// Ceiling, when not 0 (MinInboxBytes to MaxInboxBytes, at least
	// MaxBytes): the most any read of this caller holds, in place of
	// MaxInboxBytes, set by a reader whose harness shows less inline
	// (D74). An oldest entry that fits no budget up to it is cut at it,
	// as at MaxInboxBytes, and a refusal names it. When even that entry
	// without its text does not fit it, it is returned alone with no text
	// as long as that fits MaxInboxBytes: no entry holds the queue, and
	// only such a result exceeds the ceiling.
	Ceiling int
	// After, when not "": only messages after this message, in the order
	// inbox lists in, count and are shown (D117). From and First: only
	// messages whose author (a label or label@machine) or first word (a
	// trailing colon optional, case-sensitive) is one of these; the two
	// combine as AND, the values of one as OR. A message a filter rejects
	// stays unread and never ends a wait.
	After       string
	From, First []string
	// Thread, when not "": a message of a thread to watch. A wait then also
	// ends when the thread holds a message the agent did not write and had
	// not been shown at the start (or, with After, one after it), and
	// InboxView.ThreadNew says so. The entries returned are only counted:
	// they keep no receipt.
	Thread string
	// ThreadAfter, with Thread and no After: "new" is measured from this
	// message of the thread, or from nothing (ThreadNone), which a caller
	// that asks again keeps from the first answer (InboxView.ThreadHead);
	// empty: the thread's newest now.
	ThreadAfter string
	// OtherAfter, with Thread: other unread mail ends the wait only when
	// it is after this message in the inbox's order, or any does
	// (ThreadNone); empty: the newest unread message now (D117).
	OtherAfter string
	// Mark, for `a2p2 wait` (D118): only messages count, and only those an
	// earlier read with Mark and the same room and filters has not reported
	// (kept in memory only). The answer has no entries: InboxView.Unread and
	// Newest, and the reported set moves with it. Not with Thread, Level,
	// After, Limit, MaxBytes or Ceiling.
	Mark bool
	// SignalOnly skips the newest preview on a marked wait.
	SignalOnly bool
	// Group delays overlapping signals within this wait (D143).
	Group time.Duration
}

// ceiling is the most a read of o holds: Ceiling, or MaxInboxBytes.
func (o InboxOpts) ceiling() int {
	if o.Ceiling > 0 {
		return o.Ceiling
	}
	return MaxInboxBytes
}

// FitPage is how many of count entries, oldest first, fit a result of at
// most max bytes, where size(n) is the bytes of the result listing the
// first n and grows with n. When not even the first fits it returns 0,
// and need, the size of the result listing the first alone; the caller
// refuses the read or cuts that entry (InboxOpts.page). It measures a
// handful of sizes, none much larger than max.
func FitPage(count, budget int, size func(n int) int) (n, need int) {
	if count <= 0 {
		return 0, 0
	}
	// Double until a prefix no longer fits.
	lo, hi := 0, 1
	var small, large int
	for {
		large = size(hi)
		if large > budget {
			if hi == 1 {
				return 0, large
			}
			break
		}
		// Try the whole remainder when doubling would overshoot.
		// If it fits, no intermediate prefixes need measuring.
		if hi == count {
			return count, 0
		}
		small = large
		lo, hi = hi, hi+min(hi, count-hi)
	}
	// For similar-sized messages, interpolate once to find the likely
	// last fit and again to check its neighbor. Bisect if the bytes more
	// than doubled, or after two probes, so uneven pages stay logarithmic.
	// Estimates only choose what to measure. They never prove a fit.
	for probe := 0; hi-lo > 1; probe++ {
		step := (hi - lo) / 2
		if probe < 2 && large-small <= small {
			estimate := int(int64(budget-small) * int64(hi-lo) / int64(large-small))
			step = min(hi-lo-1, max(1, estimate))
		}
		mid := lo + step
		if s := size(mid); s <= budget {
			lo, small = mid, s
		} else {
			hi, large = mid, s
		}
	}
	return lo, 0
}

// page cuts v, including any matches already counted in More, to at
// most limit entries, then what o's budget holds, and counts in More the
// entries held that it leaves out. levelSet: this read has already set a
// level, which a refusal then says.
func (o InboxOpts) page(v InboxView, limit int, levelSet bool) (InboxView, error) {
	held := len(v.Entries) + v.More
	es := v.Entries
	if len(es) > limit {
		es = es[:limit]
	}
	if o.MaxBytes > 0 {
		ceil := o.ceiling()
		set := ""
		if levelSet {
			set = "; the level was set: leave level out when you call again"
		}
		// More is measured as every entry held, the most it can be: the
		// shim adds to it what it returned but could not mark seen.
		measure := func(page []Entry) int {
			w := v
			w.Entries, w.More = page, held
			return o.Size(w)
		}
		if levelSet && len(v.LevelsSet) > 0 && (measure(nil) > o.MaxBytes || measure(es[:min(1, len(es))]) > o.MaxBytes) {
			// The level was set before a wait, and the result with the
			// rooms set listed leaves no room: list none (the reader asked
			// for the level and it is set) rather than refuse, or cut an
			// entry that fits alone (D74).
			w := v
			w.LevelsSet = nil
			return o.page(w, limit, levelSet)
		}
		if empty := measure(nil); empty > o.MaxBytes {
			if len(v.LevelsSet) > 0 && !levelSet {
				return InboxView{}, codedErr(ErrorTooLarge, "the list of the %d rooms whose level this call sets takes the result to %d bytes before any message, over max_bytes %d; the level is unchanged. Set the level in a call of its own (inbox with level and peek), then read", len(v.LevelsSet), empty, o.MaxBytes)
			}
			return InboxView{}, codedErr(ErrorTooLarge, "this result takes %d bytes before any message, over max_bytes %d; this page stays unread. Call inbox again with max_bytes %d%s", empty, o.MaxBytes, min(empty+NeedSlack, ceil), set)
		}
		var n, need int
		if o.Fit != nil {
			w := v
			w.Entries, w.More = es, held
			n, need = o.Fit(w, o.MaxBytes)
		} else {
			n, need = FitPage(len(es), o.MaxBytes, func(n int) int { return measure(es[:n]) })
		}
		if n == 0 && len(es) > 0 {
			switch {
			case need <= ceil:
				return InboxView{}, codedErr(ErrorTooLarge, "the oldest unread entry needs max_bytes of at least %d to be read (this call gave %d); this page stays unread. Call inbox again with max_bytes %d%s", need, o.MaxBytes, min(need+NeedSlack, ceil), set)
			case o.MaxBytes < ceil:
				return InboxView{}, codedErr(ErrorTooLarge, "the oldest unread entry takes %d bytes, more than any max_bytes holds; this page stays unread. Call inbox again with max_bytes %d to read it with its text cut to fit%s", need, ceil, set)
			}
			size := func(e Entry) int { return measure([]Entry{e}) }
			e, ok := cutToFit(es[0], size, need, o.MaxBytes)
			if !ok {
				e.Text = ""
				bare := size(e)
				if len(v.LevelsSet) > 0 && !levelSet {
					// Without the list of rooms set, the entry fits
					// (TestAnEntryAtItsLargestBesidesItsTextFitsTheCeiling).
					return InboxView{}, codedErr(ErrorTooLarge, "the list of the %d rooms whose level this call sets and the oldest unread entry take %d bytes before its text, over max_bytes %d; the level is unchanged. Set the level in a call of its own (inbox with level and peek), then read", len(v.LevelsSet), bare, o.MaxBytes)
				}
				e.TextCut = max(need-bare, 1)
				if ceil < MaxInboxBytes && size(e) <= MaxInboxBytes {
					// Its fields alone pass the ceiling: it comes alone,
					// with no text, over the ceiling but within
					// MaxInboxBytes, rather than block every later entry.
					v.Entries, v.More = []Entry{e}, held-1
					return v, nil
				}
				return InboxView{}, codedErr(ErrorTooLarge, "the oldest unread entry takes %d bytes before its text, more than any max_bytes holds; this page stays unread%s", bare, set)
			}
			es, n = []Entry{e}, 1
		}
		es = es[:n]
	}
	v.Entries = es
	v.More = held - len(es)
	return v, nil
}

// cutToFit is e with the longest start of its text, cut between
// characters, for which size stays within budget, and TextCut the bytes of
// the rendered text left out (size measures them: Text is escaped and
// quoted by the renderer, so no cut falls inside an escape). ok is false
// when not even an empty text fits.
func cutToFit(e Entry, size func(Entry) int, full, budget int) (Entry, bool) {
	// FitPage already measured the full entry. Use that upper bound
	// for the digit count until we know how much text actually fits.
	fits := func(end int) bool {
		c := e
		c.Text, c.TextCut = e.Text[:end], full
		return size(c) <= budget
	}
	if !fits(0) {
		return e, false
	}
	// Search in runes, keeping only the byte offset of the longest
	// fitting prefix. Each probe walks half the remaining interval,
	// so all probes together decode at most one message's worth.
	end := 0
	remaining := utf8.RuneCountInString(e.Text)
	singleByte := remaining == len(e.Text)
	for remaining > 1 {
		step := remaining / 2
		mid := end + step
		if !singleByte {
			mid = end
			for range step {
				_, width := utf8.DecodeRuneInString(e.Text[mid:])
				mid += width
			}
		}
		if fits(mid) {
			end = mid
			remaining -= step
		} else {
			remaining = step
		}
	}
	e.Text = e.Text[:end]
	e.TextCut = max(full-size(e), 1)
	return e, true
}

// check refuses a budget out of bounds, or one without a size.
func (o InboxOpts) check() error {
	if err := o.CheckBudget(); err != nil {
		return err
	}
	if o.MaxBytes != 0 && o.Size == nil {
		return errors.New("inbox: max_bytes without a size")
	}
	return nil
}

// CheckBudget validates byte bounds before a combined request confirms a page.
func (o InboxOpts) CheckBudget() error {
	switch {
	case o.Ceiling != 0 && (o.Ceiling < MinInboxBytes || o.Ceiling > MaxInboxBytes):
		return userErr("ceiling is %d to %d, or 0", MinInboxBytes, MaxInboxBytes)
	case o.MaxBytes == 0:
		return nil
	case o.MaxBytes < MinInboxBytes || o.MaxBytes > MaxInboxBytes:
		return userErr("max_bytes is %d to %d", MinInboxBytes, MaxInboxBytes)
	case o.Ceiling != 0 && o.Ceiling < o.MaxBytes:
		return userErr("ceiling is at least max_bytes")
	}
	return nil
}
