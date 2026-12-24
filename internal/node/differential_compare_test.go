package node

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/model/delivery"
	"github.com/wallter/a2p2/internal/store"
)

func (h *harness) inbox(m delivery.MachineID, agent string) (delivery.View, InboxView) {
	h.t.Helper()
	mv, err := h.w.Inbox(m, agent)
	if err != nil {
		h.fail("model inbox: %v", err)
	}
	iv, err := h.sims[m].m.Inbox(context.Background(), diffRoom, agent)
	if err != nil {
		h.fail("implementation inbox %s/%s: %v", m, agent, err)
	}
	h.sameEntries("inbox "+string(m)+"/"+agent, mv.Entries, iv.Entries)
	var mw, iw []string
	for _, g := range mv.Waiting {
		reason, at, since := WaitGap, "", ""
		switch {
		case g.Link:
			reason = WaitLink
		case g.Text:
			reason = WaitText
			at = fmt.Sprintf("%s.%s.%d", g.At.Stream.Author, epochHex(g.At.Stream.Epoch), g.At.Seq)
		default:
			since = fmt.Sprint(int64(g.Since + h.skewAt(m, g.Since)))
		}
		mw = append(mw, fmt.Sprintf("%s.%s have=%d known=%d %s %s %s", g.Stream.Author, epochHex(g.Stream.Epoch), g.Have, g.Known, reason, at, since))
	}
	for _, g := range iv.Waiting {
		at, since := "", ""
		if g.Reason == WaitText {
			x := h.held(h.sims[m], g.At)
			f := x.Record.Fields()
			at = fmt.Sprintf("%s.%s.%d", h.nodes[x.Record.Author()], f.Epoch, f.Seq)
		}
		if g.Reason == WaitGap {
			since = fmt.Sprint(int64(g.Since.Sub(diffBase) / time.Hour))
		}
		iw = append(iw, fmt.Sprintf("%s.%s have=%d known=%d %s %s %s", h.nodes[g.Author], g.Epoch, g.Have, g.Known, g.Reason, at, since))
	}
	sort.Strings(mw)
	sort.Strings(iw)
	if h.px != nil && h.px.gapsUnknown[m] {
		mw = h.px.knownGaps(h, mw, iw)
	}
	if !slices.Equal(mw, iw) {
		h.fail("waiting %s/%s:\nmodel %v\nimplementation %v", m, agent, mw, iw)
	}
	return mv, iv
}

func (h *harness) id(s string) string {
	if s == "" {
		return ""
	}
	if l, ok := h.label[s]; ok {
		return l
	}
	return "unknown:" + s
}

func (h *harness) key(k string) string {
	if strings.HasPrefix(k, "x:") {
		return "x:" + h.id(k[2:])
	}
	return h.id(k)
}

var modelKind = map[delivery.EntryKind]string{
	delivery.Shown: EntryMessage, delivery.WithdrawnNotice: EntryWithdrawn, delivery.ReplacedNotice: EntryReplaced,
	delivery.ExpiredNotice: EntryExpired, delivery.VoidedNotice: EntryVoided,
}

var modelParent = map[delivery.ParentState]string{
	delivery.NoParent: "", delivery.ParentHere: ParentHere, delivery.ParentMissing: ParentMissing,
	delivery.ParentExpired: ParentExpired, delivery.ParentWithdrawn: ParentWithdrawn,
}

func (h *harness) modelEntry(e delivery.Entry) string {
	return fmt.Sprintf("%s key=%s rec=%s msg=%s from=%s text=%q ver=%s parent=%s thread=%s ps=%s created=%d late=%v removed=%v at=%s.%s.%d",
		modelKind[e.Kind], h.key(e.Key), h.id(string(e.Record)), h.id(string(e.Message)), e.From,
		e.Text, h.id(string(e.Version)), h.id(string(e.Parent)), h.id(string(e.Thread)), modelParent[e.ParentIs],
		e.Created, e.Late, e.AuthorRemoved, e.Pos.Stream.Author, epochHex(e.Pos.Stream.Epoch), e.Pos.Seq)
}

func (h *harness) implEntry(e Entry) string {
	d := e.Created.Sub(diffBase)
	created := fmt.Sprintf("%dh", d/time.Hour)
	if d%time.Hour == 0 {
		created = fmt.Sprint(int64(d / time.Hour))
	}

	from := e.From
	if e.Kind != EntryMessage && e.ChangedBy != "" {
		from = e.ChangedBy
	}
	agent, _, _ := strings.Cut(from, "@")
	return fmt.Sprintf("%s key=%s rec=%s msg=%s from=%s/%s text=%q ver=%s parent=%s thread=%s ps=%s created=%s late=%v removed=%v at=%s.%s.%d",
		e.Kind, h.key(e.Key), h.id(e.Record), h.id(e.ID), h.nodes[e.FromNode], agent,
		e.Text, h.id(e.Version), h.id(e.Parent), h.id(e.Thread), e.ParentState,
		created, e.Late, e.AuthorRemoved, h.nodes[e.FromNode], e.Epoch, e.Seq)
}

func (h *harness) sameEntries(what string, ms []delivery.Entry, is []Entry) {
	h.t.Helper()
	var a, b []string
	for _, e := range ms {
		a = append(a, h.modelEntry(e))
	}
	for _, e := range is {
		b = append(b, h.implEntry(e))
	}
	if !slices.Equal(a, b) {
		h.fail("%s differs:\nmodel:\n  %s\nimplementation:\n  %s", what, strings.Join(a, "\n  "), strings.Join(b, "\n  "))
	}
}

var modelReason = map[delivery.Reason]string{
	delivery.Live: store.ReasonLive, delivery.Expired: store.ReasonExpired, delivery.Withdrawn: store.ReasonWithdrawn,
	delivery.NotAdmitted: store.ReasonNotAdmitted, delivery.Missing: store.ReasonMissing,
}

func (h *harness) compare() {
	h.t.Helper()
	ctx := context.Background()
	for _, n := range h.order {
		s := h.sims[n]
		if h.px != nil && h.px.asleep[n] {
			continue
		}
		if now := s.m.now(); now.After(s.latest) {
			s.latest = now
		}
		for _, a := range s.agents {
			_, iv := h.inbox(n, a)
			ms := h.w.Skipped(n, a)
			is, err := s.m.Skipped(ctx, diffRoom, a)
			if err != nil {
				h.fail("skipped: %v", err)
			}
			h.sameEntries("skipped "+string(n)+"/"+a, ms, is)
			fromStart := h.inboxFromStart(s, a)
			if !slices.Equal(fromStart, h.implListing(iv)) {
				h.fail("%s/%s: walking from the start gives\n  %s\nfrom the cursors\n  %s", n, a,
					strings.Join(fromStart, "\n  "), strings.Join(h.implListing(iv), "\n  "))
			}
		}
		for _, mid := range h.msgs {
			iid := h.pair[mid]
			mt := h.w.Thread(n, mid)
			it, err := s.m.Thread(ctx, diffRoom, iid)
			if err != nil {
				h.fail("thread: %v", err)
			}
			h.sameEntries("thread "+h.id(iid)+" on "+string(n), mt, it)
			mb := h.w.Branch(n, mid)
			ib, err := s.m.Branch(ctx, diffRoom, iid)
			if err != nil {
				h.fail("branch: %v", err)
			}
			h.sameEntries("branch "+h.id(iid)+" on "+string(n), mb, ib)
		}
		held := h.all(s)
		for id := range held {
			if _, ok := h.implPair[id]; !ok && !h.injected[id] {
				h.fail("%s holds %s, which nobody wrote", n, h.id(id))
			}
		}
		for _, x := range h.writes {
			st := h.w.Status(n, x.model)
			got, ok := held[x.impl]
			if st.Saved != ok {
				h.fail("%s: model holds %s %v, implementation %v", n, h.id(x.impl), st.Saved, ok)
			}
			if ok && modelReason[st.Dropped] != got.Reason && !(h.px != nil && h.px.undecided(h, n, x, modelReason[st.Dropped], got.Reason)) {
				h.fail("%s: %s is %s in the model, %s in the implementation", n, h.id(x.impl), modelReason[st.Dropped], got.Reason)
			}
			if ok && h.px != nil {
				h.px.sameCopies(h, n, x, st.Copies)
			}
		}
		if s.m.PruneDue() {
			h.prune(s)
		}
	}
}

func (h *harness) implListing(v InboxView) []string {
	var out []string
	for _, e := range v.Entries {
		out = append(out, h.implEntry(e))
	}
	for _, w := range v.Waiting {
		out = append(out, fmt.Sprintf("wait %+v", w))
	}
	return out
}

func (h *harness) inboxFromStart(s *sim, agent string) []string {
	var v InboxView
	err := s.m.view(context.Background(), diffRoom, func(rv *roomView) error {
		rv.mail = new(mailIndex) // decides every record again
		g, err := rv.agent(agent)
		if err != nil {
			return err
		}
		// A post that lapsed and was passed stays gone if the clock is set back,
		// and an edit of it is told if it was shown.
		for k, pos := range g.cursor {
			for n := g.early[k] + 1; n <= pos; n++ {
				r, _, err := rv.readAt(new(roomMail), k, n, false)
				if err != nil {
					return err
				}
				if r == nil {
					continue
				}
				then := roomView{now: s.latest}
				if then.lapsed(agent, r) {
					g.keys[r.id] = true
					reads, err := g.readsOf(r.id)
					if err != nil {
						return err
					}
					if shown := g.receipts[r.id]; shown != "" {
						g.byMsg[r.id] = append(reads, store.Read{Key: r.id, Version: shown, Msg: r.id})
					}
				}
			}
		}
		g.cursor = copyCursor(g.early)
		v.Entries, v.Waiting, err = rv.listing(g, agent, nil)
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return h.implListing(v)
}
