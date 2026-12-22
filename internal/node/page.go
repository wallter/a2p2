package node

import (
	"errors"
	"time"
	"unicode/utf8"
)

const (
	DefaultInboxBytes = 18000
	MinInboxBytes     = 512
	MaxInboxBytes     = 32000
)

const agyInboxBytes = 9500

// AgentPageBytes is the most one inbox result may take for an agent to see all
// of it. Antigravity moves a result over 10,240 bytes to a file and cuts shell
// output at about that size; Claude Code shows 30,000 characters of a command,
// which the default stays well under.
func AgentPageBytes(harness string) int {
	if harness == "agy" {
		return agyInboxBytes
	}
	return DefaultInboxBytes
}

const NeedSlack = 32

type InboxOpts struct {
	Rooms []string
	Limit int

	Wait time.Duration

	MaxBytes int

	Level string

	Size func(v InboxView) int

	Fit func(v InboxView, budget int) (n, need int)

	Ceiling int

	After       string
	From, First []string
	NotFirst    []string

	Thread string

	ThreadAfter string

	OtherAfter string

	Mark bool

	Snapshot bool

	SignalOnly bool

	// Wake is the wait of a harness hook: only addressed mail that no listing
	// has shown yet, and only while nobody else waits for the agent (D195).
	Wake bool

	// Listen says which listener a waiting call belongs to.
	Listen ListenOpts

	Group time.Duration
}

func (o InboxOpts) ceiling() int {
	if o.Ceiling > 0 {
		return o.Ceiling
	}
	return MaxInboxBytes
}

func FitPage(count, budget int, size func(n int) int) (n, need int) {
	if count <= 0 {
		return 0, 0
	}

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

		if hi == count {
			return count, 0
		}
		small = large
		lo, hi = hi, hi+min(hi, count-hi)
	}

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

		measure := func(page []Entry) int {
			w := v
			w.Entries, w.More = page, held
			return o.Size(w)
		}
		if levelSet && len(v.LevelsSet) > 0 && (measure(nil) > o.MaxBytes || measure(es[:min(1, len(es))]) > o.MaxBytes) {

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

					return InboxView{}, codedErr(ErrorTooLarge, "the list of the %d rooms whose level this call sets and the oldest unread entry take %d bytes before its text, over max_bytes %d; the level is unchanged. Set the level in a call of its own (inbox with level and peek), then read", len(v.LevelsSet), bare, o.MaxBytes)
				}
				e.TextCut = max(need-bare, 1)
				if ceil < MaxInboxBytes && size(e) <= MaxInboxBytes {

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

func cutToFit(e Entry, size func(Entry) int, full, budget int) (Entry, bool) {

	fits := func(end int) bool {
		c := e
		c.Text, c.TextCut = e.Text[:end], full
		return size(c) <= budget
	}
	if !fits(0) {
		return e, false
	}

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

func (o InboxOpts) check() error {
	if err := o.CheckBudget(); err != nil {
		return err
	}
	if o.MaxBytes != 0 && o.Size == nil {
		return errors.New("inbox: max_bytes without a size")
	}
	return nil
}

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
