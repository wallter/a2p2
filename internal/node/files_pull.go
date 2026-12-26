// A download that runs in the background for all who wait for it: from which
// computers, and when a busy one is asked again.

package node

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

type pulling struct {
	done chan struct{}
	from string
	err  error
}

var errDownloads = &UserError{Code: ErrorRateLimited, Msg: "too many files are being downloaded; fetch this one when one of them is here"}

func (f *Files) pull(room, msg, sha, author string) (*pulling, error) {
	k := [3]string{room, msg, sha}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.pulls[k]; p != nil {
		return p, nil
	}
	if len(f.pulls) >= core.MaxDownloads {
		return nil, errDownloads
	}
	p := &pulling{done: make(chan struct{})}
	if !f.backgroundLocked(func() {
		ctx, cancel := context.WithTimeout(f.base, f.life)
		defer cancel()
		hs, err := f.holders(ctx, room, msg, sha, author)
		if err == nil {
			if p.from, err = f.downloadInTurn(ctx, room, msg, sha, hs); err != nil && !isLocal(err) {
				err = f.wantAfter(f.base, room, msg, sha)
			}
		}
		if f.base.Err() == nil {
			p.err = err
		}
		f.mu.Lock()
		delete(f.pulls, k)
		f.mu.Unlock()
		close(p.done)
	}) {
		return nil, context.Canceled
	}
	f.pulls[k] = p
	return p, nil
}

func (f *Files) wantAfter(ctx context.Context, room, msg, sha string) error {
	c, err := f.check(ctx, room, msg, sha, "")
	if err != nil || !c.listed || c.how != "" {
		return err
	}
	if _, err = f.notHere(ctx, FetchResult{}, room, msg, sha, "", c); err != nil {
		var ue *UserError
		if errors.As(err, &ue) && ue.Code == ErrorNotShown {
			return nil
		}
		return err
	}
	return nil
}

func (p *pulling) wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-p.done:
		return true
	case <-t.C:
	case <-ctx.Done():
	}
	return false
}

func unasked(err error) bool {
	hb := holderBusy{}
	return busyHere(err) || errors.As(err, &hb) && hb.skipped
}

func (f *Files) delay(peer string, d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	d = min(d, core.HolderDelayMax)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.later[peer] = time.Now().Add(d)
	return d
}

func (f *Files) dropDelays() {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(f.later, func(_ string, t time.Time) bool { return !now.Before(t) })
}

func (f *Files) delayOf(peer string) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Until(f.later[peer])
}

func busyHere(err error) bool {
	return errors.Is(err, errPeerBusy) || errors.Is(err, errAllBusy) || errors.Is(err, errWriting)
}

func (f *Files) holders(ctx context.Context, room, msg, sha, author string) ([]string, error) {
	now := f.m.now()
	dialable := func(p string) bool { return p != f.m.ID && f.t != nil && f.t.CanDial(p) }
	var out []string
	err := f.within(ctx, room, now, func(v *roomView, st members.State, _ int64) error {
		obs, err := v.rd.FileObs(room, msg, sha)
		if err != nil {
			return err
		}
		add := func(p string) error {
			if slices.Contains(out, p) || !slices.Contains(st.Members, p) || !dialable(p) {
				return nil
			}
			c, err := f.decide(v, st, msg, sha, p)
			if err != nil {
				return err
			}
			if !askable(c, p, author) {
				return nil
			}
			out = append(out, p)
			return nil
		}
		if err := add(author); err != nil {
			return err
		}
		sort.SliceStable(obs, func(i, j int) bool { return obs[i].At.After(obs[j].At) })
		for _, o := range obs {
			if o.Answer == store.AnswerHas || o.Answer == store.AnswerNotYet {
				if err := add(o.Peer); err != nil {
					return err
				}
			}
		}
		for _, p := range st.Members {
			if err := add(p); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func askable(c fileCheck, peer, author string) bool {
	return c.member && (peer == author || c.mayRead)
}

func (f *Files) fetchRule(msg, sha, peer string) rule {
	return f.ruleOf(msg, sha, peer, func(c fileCheck) bool {
		return c.listed && !c.heldForMsg() && c.mf != nil && askable(c, peer, c.mf.Author)
	}, nil)
}
