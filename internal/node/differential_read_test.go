package node

import (
	"context"
	"errors"
	"fmt"

	"github.com/wallter/a2p2/internal/model/delivery"
	"github.com/wallter/a2p2/internal/store"
)

func (h *harness) seen(o op) {
	h.t.Helper()
	k := agentKey{o.machine, o.agent}
	l, ok := h.shown[k]
	if o.kind == opSeenAll || !ok {
		mv, iv := h.list(o.machine, o.agent)
		l = listing{mv.Entries, iv.Entries}
	}
	delete(h.shown, k)
	n := len(l.model)
	if o.kind == opSeenPart && o.n < n {
		n = o.n
	}
	var reads []store.Read
	for i := 0; i < n; i++ {
		reads = append(reads, store.Read{Key: l.impl[i].Key, Version: l.impl[i].Version})
	}
	res, ierr := h.sims[o.machine].m.Seen(context.Background(), diffRoom, o.agent, reads)
	if ierr != nil {
		h.fail("implementation seen: %v", ierr)
	}
	want, err := h.w.Confirm(o.machine, o.agent, l.model[:n])
	if err != nil {
		h.fail("model seen: %v", err)
	}
	for i := range want {
		if res[i].Confirmed != want[i] {
			h.fail("seen %s: implementation confirmed=%v (%s), the model %v",
				h.key(reads[i].Key), res[i].Confirmed, res[i].Reason, want[i])
		}
	}
}

func (h *harness) page(o op) {
	h.t.Helper()
	mv, iv := h.inbox(o.machine, o.agent)

	opts := InboxOpts{Limit: 3, MaxBytes: pageBudget(o.n), Size: pageSize}
	pv, err := opts.page(iv, 3)
	var ue *UserError
	switch {
	case errors.As(err, &ue) && ue.CodeOf() == ErrorTooLarge:
		pv.Entries = nil
	case err != nil:
		h.fail("implementation page: %v", err)
	}
	n := len(pv.Entries)
	if pv.Entries != nil && pv.More != len(iv.Entries)-n {
		h.fail("page more %d, want %d", pv.More, len(iv.Entries)-n)
	}
	if err := h.w.Listed(o.machine, o.agent, mv.Entries[:n]); err != nil {
		h.fail("model listed: %v", err)
	}
	if err := h.sims[o.machine].m.Showed(context.Background(), diffRoom, o.agent, withoutRequests(pv.Entries), true); err != nil {
		h.fail("implementation showed: %v", err)
	}
	var reads []store.Read
	for _, e := range pv.Entries {
		reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
	}
	res, ierr := h.sims[o.machine].m.Seen(context.Background(), diffRoom, o.agent, reads)
	if ierr != nil {
		h.fail("implementation seen: %v", ierr)
	}
	want, err := h.w.Confirm(o.machine, o.agent, mv.Entries[:n])
	if err != nil {
		h.fail("model seen: %v", err)
	}
	for i := range want {
		if res[i].Confirmed != want[i] {
			h.fail("page seen %s: implementation confirmed=%v (%s), the model %v",
				h.key(reads[i].Key), res[i].Confirmed, res[i].Reason, want[i])
		}
	}
}

func pageBudget(n int) int { return MinInboxBytes + 170*(n-1) }

func (h *harness) read(o op) {
	h.t.Helper()
	ctx := context.Background()
	s := h.sims[o.machine]
	var me []delivery.Entry
	var ie []Entry
	var err error
	what := "skipped"
	if o.n == 0 {
		mid, iid, ok := h.target(o.target)
		if !ok {
			return
		}
		what = "thread view"
		var root string
		if err := s.st.View(ctx, func(rd *store.Reader) error {
			x, ok, err := rd.Record(diffRoom, iid)
			if ok {
				root = x.Record.Fields().Thread
			}
			return err
		}); err != nil {
			h.t.Fatal(err)
		}
		if root == "" {
			me = h.w.Thread(o.machine, mid)
			ie, err = s.m.Thread(ctx, diffRoom, iid)
		} else {
			me = h.w.Branch(o.machine, mid)
			ie, err = s.m.Branch(ctx, diffRoom, iid)
		}
	} else {
		me = h.w.Skipped(o.machine, o.agent)
		ie, err = s.m.Skipped(ctx, diffRoom, o.agent)
	}
	if err != nil {
		h.fail("implementation %s: %v", what, err)
	}
	h.sameEntries(what+" read by "+string(o.machine)+"/"+o.agent, me, ie)
	if err := h.w.Showed(o.machine, o.agent, me); err != nil {
		h.fail("model showed: %v", err)
	}
	if err := s.m.Showed(ctx, diffRoom, o.agent, ie, false); err != nil {
		h.fail("implementation showed: %v", err)
	}
}

func (h *harness) register(s *sim) {
	h.t.Helper()
	if h.registered(s.name, lateAgent) {
		return
	}
	if err := h.w.Register(s.name, lateAgent); err != nil {
		h.fail("model register: %v", err)
	}
	if _, err := s.m.Register(context.Background(), lateAgent); err != nil {
		h.fail("register: %v", err)
	}
	s.agents = append(s.agents, lateAgent)
	if len(h.sims) > 1 {
		h.c.lateRegs++
	}
	start, got := map[streamKey]int64{}, map[streamKey]int64{}
	ss := h.streams(s)
	err := s.st.View(context.Background(), func(rd *store.Reader) error {
		u, err := s.m.unadmitted(rd)
		if err != nil {
			return err
		}
		for _, st := range ss {
			if st.Contig > 0 && !u[[2]string{diffRoom, st.Author}] {
				start[streamKey{st.Author, st.Epoch}] = st.Contig
			}
		}
		cs, err := rd.Cursors(lateAgent, diffRoom)
		for _, c := range cs {
			if c.Pos != c.Early || c.Early > c.Start {
				return fmt.Errorf("cursor %+v", c)
			}
			got[streamKey{c.Author, c.Epoch}] = c.Start
		}
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(start) {
		h.fail("registered at %v, want the current end %v", got, start)
	}
}
