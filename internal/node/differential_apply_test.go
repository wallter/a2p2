package node

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/model/delivery"
)

func (h *harness) apply(o op) *harness {
	h.t.Helper()
	if h.stopped {
		return h
	}
	write := o.kind == opSend || o.kind == opReply || o.kind == opReplace
	if write && h.registered(o.machine, o.agent) {
		for k := 1; k <= 400; k++ { // the more records of one hour, the rarer a fitting id
			c := h.clone()
			c.do(o, k)
			if c.agrees() && c.halves(len(h.writes)) {
				h.c.retries += k - 1
				c.compare()
				h.close()
				return c
			}
			c.close()
		}
		h.c.stopped++
		h.stopped = true
		h.log = append(h.log, o.String()+" (stopped: no text keeps the id order)")
		h.t.Logf("stopped:\n  %s", strings.Join(h.log, "\n  "))
		return h
	}
	h.do(o, 0)
	if !h.agrees() {
		h.fail("ids order a tie differently after a write that was not retried")
	}
	h.compare()
	return h
}

func (h *harness) do(o op, variant int) {
	h.t.Helper()
	h.log = append(h.log, o.String())
	h.ops = append(h.ops, o)
	ctx := context.Background()
	if !o.same {
		h.advance(delivery.Hour)
	}
	if h.px != nil && h.px.skip(h, o) {
		return
	}
	s := h.sims[o.machine]
	text := func(prefix string) string {
		h.texts++
		t := fmt.Sprintf("%s %d", prefix, h.texts)
		if h.texts%3 == 0 {
			t = "@everyone " + t
		}
		if variant > 1 {
			t += fmt.Sprintf(" (%d)", variant)
		}
		return t
	}
	if o.agent != "" && !h.registered(o.machine, o.agent) {
		return
	}
	switch o.kind {
	case opSend, opReply:
		body := text("text")
		msg := delivery.Msg{Body: body, AskHandled: o.ask}
		d := Draft{Room: diffRoom, Agent: o.agent, Text: body, AskHandled: o.ask}
		if o.to != "" {
			to := s
			if o.toMach != "" {
				if to = h.sims[o.toMach]; to == nil {
					return
				}
			}
			msg.To = []delivery.Addr{{Machine: to.name, Agent: o.to}}
			d.To = []core.Addressee{{Node: to.m.ID, Agent: o.to}}
			if to != s {
				h.c.remoteBriefs++
			}
		}
		if o.kind == opReply {
			mid, iid, ok := h.target(o.target)
			if !ok {
				return
			}
			msg.Parent, msg.Everyone = mid, o.everyone
			d.ReplyTo, d.Everyone = iid, o.everyone
		}
		mid, merr := h.w.Send(o.machine, o.agent, msg)
		sent, ierr := s.m.Send(ctx, d)
		h.wrote(o.machine, mid, merr, sent, ierr)
	case opReplace, opWithdraw, opHandled:
		mid, iid, ok := h.target(o.target)
		if !ok {
			return
		}
		var rid delivery.RecordID
		var merr, ierr error
		var sent Sent
		switch o.kind {
		case opReplace:
			body := text("new text")
			want := int64(1)
			for _, x := range h.all(s) {
				if f := x.Record.Fields(); f.Kind == core.KindReplace && f.Ref == iid && x.Record.Author() == s.m.ID && f.Version >= want {
					want = f.Version + 1
				}
			}
			rid, merr = h.w.Replace(o.machine, o.agent, mid, body)
			sent, ierr = s.m.Replace(ctx, diffRoom, o.agent, iid, body)
			if ierr == nil {
				if v := h.held(s, sent.ID).Record.Fields().Version; v != want {
					h.fail("replace version %d, want %d", v, want)
				}
			}
		case opWithdraw:
			rid, merr = h.w.Withdraw(o.machine, o.agent, mid)
			sent, ierr = s.m.Withdraw(ctx, diffRoom, o.agent, iid)
		case opHandled:
			rid, merr = h.w.Handle(o.machine, o.agent, mid)
			sent, ierr = s.m.Handled(ctx, diffRoom, o.agent, iid, "")
		}
		h.wrote(o.machine, rid, merr, sent, ierr)
	case opShow:
		mv, iv := h.list(o.machine, o.agent)
		h.shown[agentKey{o.machine, o.agent}] = listing{mv.Entries, iv.Entries}
	case opRead:
		h.read(o)
	case opSeenPart, opSeenAll:
		h.seen(o)
	case opPage:
		h.page(o)
	case opCrash:
		h.w.Crash(o.machine)
		h.reopen(s, "")
	case opBackup:
		b := backup{machine: o.machine, model: h.w.Backup(o.machine), path: filepath.Join(h.t.TempDir(), "backup.db"),
			isReg: h.registered(o.machine, lateAgent)}
		if err := s.st.WriteDates(context.Background()); err != nil {
			h.t.Fatal(err)
		}
		copyDB(h.t, s.path, b.path)
		if h.px != nil {
			b.px = h.px.backup(o.machine)
		}
		h.backups = append(h.backups, b)
	case opRestore:
		var b *backup
		for i := len(h.backups) - 1; i >= 0; i-- {
			if h.backups[i].machine == o.machine {
				b = &h.backups[i]
				break
			}
		}
		if b == nil {
			return
		}
		h.w.Restore(o.machine, b.model)
		if h.px != nil {
			h.px.restore(o.machine, b.px)
		}

		h.reopen(s, b.path)
		s.agents = slices.DeleteFunc(s.agents, func(a string) bool { return a == lateAgent })
		if b.isReg {
			s.agents = append(s.agents, lateAgent)
		}
	case opAdvance:
		h.advance(delivery.Time(o.n))
	case opSkew:

		h.prune(s)
		h.w.SetSkew(o.machine, delivery.Time(o.n))
		if h.px != nil {
			h.px.skews[o.machine] = append(h.px.skews[o.machine], skewChange{h.w.Now, delivery.Time(o.n)})
		}
	case opGlance:
		h.glance(s, delivery.Time(o.n))
	case opRegister:
		h.register(s)
	case opPull:
		if h.px != nil {
			h.px.pull(h, o)
		} else {
			h.pull(o.machine, o.server, o.n&pullNoText != 0)
		}
	case opInject:
		h.inject(s, o)
	case opLevel:
		l := delivery.Level(o.n)
		merr := h.w.SetLevel(o.machine, o.agent, l)
		ierr := s.m.SetLevel(ctx, diffRoom, o.agent, l.String())
		if a, b := errClass(merr), errClass(ierr); a != b {
			h.fail("level: model %s, implementation %s", a, b)
		}
	default:
		h.px.do(h, o)
	}
}

func (h *harness) list(m delivery.MachineID, agent string) (delivery.View, InboxView) {
	h.t.Helper()
	mv, iv := h.inbox(m, agent)
	if err := h.w.Listed(m, agent, mv.Entries); err != nil {
		h.fail("model listed: %v", err)
	}
	if err := h.sims[m].m.Showed(context.Background(), diffRoom, agent, iv.Entries, true); err != nil {
		h.fail("implementation showed: %v", err)
	}
	return mv, iv
}
