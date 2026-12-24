package node

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Fetching an attached file for an agent: which file it means, and the wait for
// its bytes.

// MinFetchPrefix is the fewest characters of a file's sha384 that fetch
// takes, as many as name a machine.
const MinFetchPrefix = MinMachinePrefix

const fetchHashHint = "fetch takes the sha384 on the file's line in inbox, not the message id"

// CheckFetchSHA384 reports whether sha can name a file: its whole sha384 or a
// prefix of at least MinFetchPrefix characters, which only the daemon can look up.
func CheckFetchSHA384(sha string) error {
	lower := core.IsLowerHex(sha)
	switch {
	case core.ValidSHA384(sha), lower && len(sha) >= MinFetchPrefix && len(sha) < sha384Len:
		return nil
	case len(sha) >= ShortIDLen && len(sha) <= core.IDHexLen && core.IsLowerHex(strings.ToLower(sha)):
		return userErr(fetchHashHint)
	case lower && len(sha) > 0 && len(sha) < MinFetchPrefix:
		return userErr("give at least %d characters of the file's sha384, as inbox shows it", MinFetchPrefix)
	}
	return userErr("sha384 is 96 lowercase hex, or at least its first %d: the file's sha384 as inbox shows it", MinFetchPrefix)
}

const sha384Len = 96

// An ambiguous prefix's refusal lists at most maxNamedFiles files, each by at
// least shownPrefixLen characters of its sha384.
const (
	maxNamedFiles  = 3
	shownPrefixLen = 16
)

// fileNamed answers the sha384 of the one file the agent may fetch whose
// sha384 starts with prefix. A file it was shown that is no longer offered
// counts only when no other matches, so that fetch can say what became of it.
func (s *Surface) fileNamed(ctx context.Context, agent, room, msg, prefix string) (string, error) {
	f := s.r.files
	rooms := []string{room}
	if room == "" {
		f.r.mu.Lock()
		rooms = rooms[:0]
		for id := range f.r.rooms {
			rooms = append(rooms, id)
		}
		f.r.mu.Unlock()
	}
	names := map[string]string{}
	live, gone := map[string]bool{}, map[string]bool{}
	for _, room := range rooms {
		matches := map[string]string{}
		if err := s.m.st.View(ctx, func(rd *store.Reader) error {
			sets, err := rd.FileRecords(room)
			if err != nil {
				return err
			}
			for _, set := range sets {
				items, err := rd.FileItems(room, set.Record)
				if err != nil {
					return err
				}
				for _, it := range items {
					if strings.HasPrefix(it.SHA384, prefix) {
						matches[it.SHA384] = it.Name
					}
				}
			}
			return nil
		}); err != nil {
			return "", err
		}
		for sha, name := range matches {
			var msgs []string
			if err := s.m.st.View(ctx, func(rd *store.Reader) (err error) {
				msgs, err = rd.MessagesListing(room, sha)
				return err
			}); err != nil {
				return "", err
			}
			for _, m := range msgs {
				if msg != "" && m != msg {
					continue
				}
				c, err := f.check(ctx, room, m, sha, "")
				if err != nil {
					return "", err
				}
				switch {
				case c.mf == nil:
				case c.listed && !c.isList:
					ok, err := f.shown(ctx, agent, room, c)
					if err != nil {
						return "", err
					}
					if ok {
						live[sha], names[sha] = true, name
					}
				case f.shownAny(ctx, agent, room, c):
					gone[sha], names[sha] = true, name
				}
			}
		}
	}
	found := live
	if len(found) == 0 {
		found = gone
	}
	shas := slices.Sorted(maps.Keys(found))
	switch {
	case len(shas) == 1:
		return shas[0], nil
	case len(shas) == 0:
		why := "no file shown to " + agent + " has a sha384 that starts " + prefix +
			": read its message first, and check the characters against the file's line in inbox"
		if len(prefix) >= ShortIDLen && len(prefix) <= core.IDHexLen {
			why += " (" + fetchHashHint + ")"
		}
		return "", &UserError{Code: ErrorNotShown, Msg: why}
	}
	// Whole hashes would not fit a refusal: enough of each to tell them apart.
	named := shas[:min(len(shas), maxNamedFiles)]
	n := max(len(prefix), shownPrefixLen)
	for n < sha384Len && len(slices.CompactFunc(slices.Clone(shas), func(a, b string) bool { return a[:n] == b[:n] })) < len(shas) {
		n++
	}
	var list []string
	for _, sha := range named {
		list = append(list, sha[:n]+" ("+display.Isolate(display.EscapeDisplay(names[sha]))+")")
	}
	if more := len(shas) - len(named); more > 0 {
		list = append(list, fmt.Sprintf("and %d more", more))
	}
	return "", userErr("%s starts the sha384 of %d files: give more of its characters. %s", prefix, len(shas), strings.Join(list, ", "))
}

func (s *Surface) Fetch(ctx context.Context, agent, room, sha, msg string, wait time.Duration) (FetchResult, error) {
	if s.r.files == nil {
		return FetchResult{}, errNoFiles
	}
	label, err := s.label(agent)
	if err != nil {
		return FetchResult{}, err
	}
	if room != "" {
		if room, err = s.ResolveRoom(ctx, room); err != nil {
			return FetchResult{}, err
		}
	}
	if wait < 0 || wait > time.Duration(core.MaxFetchWaitMS)*time.Millisecond {
		return FetchResult{}, userErr("wait is 0 to 120 seconds")
	}
	if err := CheckFetchSHA384(sha); err != nil {
		return FetchResult{}, err
	}
	if err := s.resolveIDs(ctx, &msg); err != nil {
		return FetchResult{}, err
	}
	if !core.ValidSHA384(sha) {
		if sha, err = s.fileNamed(ctx, label, room, msg, sha); err != nil {
			return FetchResult{}, err
		}
	}
	res, err := s.r.files.fetchWaiting(ctx, FetchOpts{Agent: label, Room: room, SHA384: sha, Message: msg, Wait: wait})
	if err == nil && (res.From != "" || len(res.Holders) > 0) {
		s.markFetchIDs(ctx, &res)
	}
	return res, err
}

func (s *Surface) markFetchIDs(ctx context.Context, res *FetchResult) {
	keys := []string{res.From}
	for _, h := range res.Holders {
		keys = append(keys, h.Node)
	}
	ids, err := s.ids(ctx, keys)
	if err != nil {
		return
	}
	if res.From != "" {
		res.FromShared = new(ids.shared[res.From])
	}
	ids.markHolders(res.Holders)
}

func (x idForms) markHolders(holders []FetchHolder) {
	for i, h := range holders {
		holders[i].IDShared = new(x.shared[h.Node])
	}
}

var fetchPoll = 2 * time.Second

func (f *Files) fetchWaiting(ctx context.Context, o FetchOpts) (FetchResult, error) {
	if o.Wait <= 0 {
		return f.Fetch(ctx, o)
	}
	wait := fetchWait{deadline: time.Now().Add(min(o.Wait, core.MaxFetchWaitMS*time.Millisecond))}
	for {
		r, err := f.fetch(ctx, o, &wait)
		left := time.Until(wait.deadline)
		if err != nil || r.State != FetchComing && r.State != FetchPartial || left <= 0 {
			return r, err
		}
		_ = f.m.hookAt("files:pending")
		select {
		case <-wait.wake:
		case <-time.After(min(fetchPoll, left)):
		case <-ctx.Done():
			return r, nil
		}

		if ctx.Err() != nil || !time.Now().Before(wait.deadline) {
			return r, nil
		}
		wait.pending = r
	}
}
