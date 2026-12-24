package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/model/delivery"
	"github.com/wallter/a2p2/internal/store"
)

func (h *harness) pull(puller, server delivery.MachineID, noText bool) {
	h.t.Helper()
	if puller == server {
		return
	}
	if _, err := h.w.Pull(puller, server, delivery.PullOpt{NoText: noText}); err != nil {
		h.fail("model pull: %v", err)
	}
	ctx := context.Background()
	p, s := h.sims[puller], h.sims[server]
	at := diffBase.Add(time.Duration(h.w.Now) * time.Hour)
	note := func(to, from *sim) {

		known := map[string]map[string]int64{}
		for _, st := range append(h.streams(from), h.streams(to)...) {
			if known[st.Author] == nil {
				known[st.Author] = map[string]int64{}
			}
		}
		for _, st := range h.streams(from) {

			if st.Contig > 0 && !strings.HasPrefix(st.Epoch, "ff") {
				known[st.Author][st.Epoch] = st.Contig
			}
		}
		if _, err := to.st.Exchange(ctx, diffRoom, 0, func(tx *store.Tx) error {
			for a, k := range known {
				if err := tx.NoteKnown(diffRoom, from.m.ID, a, k, at); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			h.t.Fatal(err)
		}
	}
	note(s, p)
	srv := h.all(s)
	put := func(x store.Held) store.Outcome {
		r := x.Record
		if noText || x.Reason != store.ReasonLive {
			r = r.WithoutBody()
		}
		v, err := r.Verified(testKeys)
		if err != nil {
			h.t.Fatal(err)
		}
		out, err := p.st.PutRecord(ctx, v, store.PutOpts{Now: p.m.now(), MayRead: true})
		if err != nil {
			h.t.Fatal(err)
		}
		if out == store.OutcomeStored && (noText || x.Reason != store.ReasonLive) && !store.TextExpired(v.Fields().Created, p.m.now()) {
			if k := v.Fields().Kind; k == core.KindMessage || k == core.KindReplace {
				h.c.missing++
			}
		}
		return out
	}
	for _, x := range h.all(p) {
		if x.Reason == store.ReasonMissing && !noText {
			if y, ok := srv[x.Record.ID()]; ok && y.Reason == store.ReasonLive {
				if put(y) == store.OutcomeRepaired {
					h.c.repaired++
				}
			}
		}
	}
	byPos := map[streamKey][]store.Held{}
	for _, x := range srv {
		f := x.Record.Fields()
		k := streamKey{x.Record.Author(), f.Epoch}
		byPos[k] = append(byPos[k], x)
	}
	for k := range byPos {
		slices.SortFunc(byPos[k], func(a, b store.Held) int { return int(a.Record.Fields().Seq - b.Record.Fields().Seq) })
	}
	for progress := true; progress; {
		progress = false
		have := map[streamKey]int64{}
		for _, st := range h.streams(p) {
			have[streamKey{st.Author, st.Epoch}] = st.Contig
		}
		for k, xs := range byPos {
			for _, x := range xs {
				if x.Record.Fields().Seq <= have[k] {
					continue
				}
				if put(x) != store.OutcomeStored {
					break
				}
				progress = true
			}
		}
	}
	note(p, s)
	h.prune(p)
}

func (h *harness) streams(s *sim) []store.Stream {
	var ss []store.Stream
	if err := s.st.View(context.Background(), func(rd *store.Reader) (err error) {
		ss, err = rd.Streams(diffRoom)
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	return ss
}

func (h *harness) all(s *sim) map[string]store.Held {
	out := map[string]store.Held{}
	now := s.m.now()
	err := s.st.View(context.Background(), func(rd *store.Reader) error {
		ss, err := rd.Streams(diffRoom)
		if err != nil {
			return err
		}
		und, err := s.m.undecided(rd)
		if err != nil {
			return err
		}
		for _, st := range ss {
			hs, err := rd.RecordsFromN(diffRoom, st.Author, st.Epoch, 1, 1<<20)
			if err != nil {
				return err
			}
			for _, x := range hs {
				if (x.Reason == store.ReasonLive || x.Reason == store.ReasonMissing && !und[[2]string{diffRoom, st.Author}]) &&
					store.TextExpired(x.Record.Fields().Created, now) {
					x.Reason = store.ReasonExpired
				}
				out[x.Record.ID()] = x
			}
		}
		return nil
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *harness) inject(s *sim, o op) {
	h.t.Helper()
	ctx := context.Background()
	f := core.RecordFields{Room: diffRoom, Seq: 1, Agent: "zed", Created: s.m.now()}
	key := s.key
	_, msg, okMsg := h.target(o.target)
	rep, okRep := pick(h.reps, o.target)
	switch o.n {
	case injBadHandled:
		if !okMsg {
			return
		}
		t, ok := h.all(s)[msg]
		if !ok {
			return
		}

		f.Agent = ""
		for _, a := range s.agents {
			x := h.keepOne(t)
			if relevant(x, s.m.ID, a) && !store.CanHandle(x.f, x.author, s.m.ID, a) {
				f.Agent = a
				break
			}
		}
		if f.Agent == "" {
			return
		}
		f.Kind, f.Ref = core.KindHandled, msg
	case injBadThread:
		if !okMsg {
			return
		}
		t, ok := h.all(s)[msg]
		if !ok {
			return
		}
		right := t.Record.Fields().Thread
		if right == "" {
			right = msg
		}
		for _, m := range h.msgs {
			if id := h.pair[m]; id != right {
				f.Thread = id
			}
		}
		if f.Thread == "" {
			return
		}

		f.Kind, f.Parent, f.Text = core.KindMessage, msg, "wrong thread"
		f.To = []core.Addressee{{Node: s.m.ID, Agent: "zed"}}
	case injWithdrawOther:
		if !okMsg {
			return
		}
		key, f.Kind, f.Ref = h.foreign, core.KindWithdraw, msg
	case injWithdrawReplace:
		if !okRep {
			return
		}
		f.Kind, f.Ref = core.KindWithdraw, rep
	case injReplaceReplace:
		if !okRep {
			return
		}
		f.Kind, f.Ref, f.Version, f.Text = core.KindReplace, rep, 1, "never shown"
	case injHandledReplace:
		if !okRep {
			return
		}
		f.Kind, f.Ref = core.KindHandled, rep
	}
	h.c.injected++
	f.Epoch = fmt.Sprintf("ff%014x", h.c.injected)
	r, err := core.NewRecord(key, f)
	if err != nil {
		h.t.Fatal(err)
	}
	v, err := r.Verified(testKeys)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := s.st.PutRecord(ctx, v, store.PutOpts{Now: s.m.now(), MayRead: true})
	if err != nil || out != store.OutcomeStored {
		h.fail("inject: %s %v", out, err)
	}
	h.injected[v.ID()] = true
	h.label[v.ID()] = "inj"
}

func (h *harness) advance(d delivery.Time) {
	h.w.Advance(d)
	if d > delivery.Hour {
		for _, n := range h.order {
			if h.px == nil || !h.px.asleep[n] {
				h.prune(h.sims[n])
			}
		}
	}
}

// glance reads every inbox of a machine while its clock is wrong for a moment,
// which is over before anything is pruned. The model says what is right after.
func (h *harness) glance(s *sim, off delivery.Time) {
	h.t.Helper()
	m := h.w.Machine(s.name)
	m.Skew += off
	defer func() { m.Skew -= off }()
	for _, a := range s.agents {
		v, err := s.m.Inbox(h.t.Context(), diffRoom, a)
		if err != nil {
			h.fail("glance: %v", err)
		}
		cold, err := inboxWithoutIndex(h.t.Context(), s.m, diffRoom, a)
		if err != nil {
			h.fail("glance: %v", err)
		}
		if got, want := h.implListing(v), h.implListing(cold); !slices.Equal(got, want) {
			h.fail("%s/%s, clock off: with the index\n  %s\nwithout\n  %s", s.name, a, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
}

func (h *harness) keepOne(x store.Held) *rec {
	return &rec{wire: x.Record, effect: x.Effect, f: x.Record.Fields(), id: x.Record.ID(), author: x.Record.Author(), reason: x.Reason}
}

func (h *harness) prune(s *sim) {
	if err := s.m.Prune(context.Background()); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) reopen(s *sim, from string) {
	if err := s.st.Close(); err != nil {
		h.t.Fatal(err)
	}
	if from != "" {
		copyDB(h.t, from, s.path)
	}
	st, err := store.OpenTest(s.path)
	if err != nil {
		h.t.Fatal(err)
	}
	s.st = st
	h.start(s, nil)
	h.prune(s)
}

func epochHex(e uint64) string { return fmt.Sprintf("%016x", e) }
