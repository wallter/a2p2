package node

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/model/delivery"
	"github.com/wallter/a2p2/internal/store"
)

type opKind uint8

const (
	opSend opKind = iota + 1
	opReply
	opReplace
	opWithdraw
	opHandled
	opShow
	opSeenPart
	opSeenAll
	opCrash
	opBackup
	opRestore
	opAdvance
	opSkew
	opRegister
	opPull
	opInject
	opLevel
	opRead
	opPage
	opGlance
	opMore
)

const (
	injBadHandled = iota
	injWithdrawOther
	injWithdrawReplace
	injReplaceReplace
	injHandledReplace
	injBadThread
	injKinds
)

type op struct {
	kind     opKind
	machine  delivery.MachineID
	server   delivery.MachineID
	agent    string
	to       string
	toMach   delivery.MachineID
	everyone bool
	ask      bool
	target   int
	n        int
	same     bool
}

func (o op) String() string {
	at := ""
	if o.same {
		at = " (same hour)"
	}
	switch o.kind {
	case opSend:
		to := o.to
		if o.toMach != "" {
			to += "@" + string(o.toMach)
		}
		return fmt.Sprintf("%s/%s send to=%q ask=%v%s", o.machine, o.agent, to, o.ask, at)
	case opReply:
		return fmt.Sprintf("%s/%s reply #%d everyone=%v ask=%v%s", o.machine, o.agent, o.target, o.everyone, o.ask, at)
	case opReplace:
		return fmt.Sprintf("%s/%s replace #%d%s", o.machine, o.agent, o.target, at)
	case opWithdraw:
		return fmt.Sprintf("%s/%s withdraw #%d%s", o.machine, o.agent, o.target, at)
	case opHandled:
		return fmt.Sprintf("%s/%s handled #%d%s", o.machine, o.agent, o.target, at)
	case opShow:
		return fmt.Sprintf("%s/%s show", o.machine, o.agent)
	case opSeenPart:
		return fmt.Sprintf("%s/%s seen first %d", o.machine, o.agent, o.n)
	case opSeenAll:
		return fmt.Sprintf("%s/%s inbox+seen", o.machine, o.agent)
	case opCrash:
		return fmt.Sprintf("%s crash", o.machine)
	case opBackup:
		return fmt.Sprintf("%s backup", o.machine)
	case opRestore:
		return fmt.Sprintf("%s restore", o.machine)
	case opAdvance:
		return fmt.Sprintf("advance %dh", o.n)
	case opSkew:
		return fmt.Sprintf("%s skew %dh", o.machine, o.n)
	case opGlance:
		return fmt.Sprintf("%s looks with its clock %dh off", o.machine, o.n)
	case opRegister:
		return fmt.Sprintf("%s register %s", o.machine, lateAgent)
	case opPull:
		return fmt.Sprintf("%s pulls from %s%s", o.machine, o.server, pullFlags(o.n))
	case opInject:
		return fmt.Sprintf("%s inject %d #%d", o.machine, o.n, o.target)
	case opLevel:
		return fmt.Sprintf("%s/%s level %s", o.machine, o.agent, delivery.Level(o.n))
	case opRead:
		if o.n == 0 {
			return fmt.Sprintf("%s/%s reads thread #%d", o.machine, o.agent, o.target)
		}
		return fmt.Sprintf("%s/%s reads skipped", o.machine, o.agent)
	case opPage:
		return fmt.Sprintf("%s/%s inbox page (max_bytes %d)+seen", o.machine, o.agent, pageBudget(o.n))
	}
	return o.moreString()
}

func (h *harness) fail(format string, a ...any) {
	h.t.Helper()
	if os.Getenv("A2P2_MODEL_DUMP") == "1" {
		h.t.Logf("operations (A2P2_MODEL_REDUCE reads these):\n%s", dumpOps(h.ops))
	}
	h.t.Fatalf("after:\n  %s\n%s", strings.Join(h.log, "\n  "), fmt.Sprintf(format, a...))
}

func pick[T any](xs []T, i int) (T, bool) {
	var zero T
	if i < 0 {
		i += len(xs)
	}
	if i < 0 || i >= len(xs) {
		return zero, false
	}
	return xs[i], true
}

func (h *harness) target(i int) (delivery.RecordID, string, bool) {
	id, ok := pick(h.msgs, i)
	return id, h.pair[id], ok
}

func (h *harness) registered(m delivery.MachineID, agent string) bool {
	s := h.sims[m]
	return s != nil && slices.Contains(s.agents, agent)
}

func errClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, delivery.ErrNotHeld), errors.Is(err, ErrNotHeld):
		return "not held"
	case errors.Is(err, delivery.ErrNotAllow), errors.Is(err, ErrNotAllowed):
		return "not allowed"
	}
	return "error: " + err.Error()
}

func (h *harness) wrote(m delivery.MachineID, mid delivery.RecordID, merr error, sent Sent, ierr error) {
	h.t.Helper()
	if a, b := errClass(merr), errClass(ierr); a != b {
		h.fail("model %s, implementation %s", a, b)
	}
	if merr != nil {
		return
	}
	if old, ok := h.pair[mid]; ok {
		if old != sent.ID {
			h.fail("model repeated record %s, implementation wrote a new one", h.label[string(mid)])
		}
		return
	}
	if _, ok := h.label[sent.ID]; ok {
		h.fail("implementation reused record %s", h.label[sent.ID])
	}
	l := fmt.Sprintf("#%d", len(h.pair)+1)
	h.pair[mid], h.implPair[sent.ID] = sent.ID, mid
	h.label[string(mid)], h.label[sent.ID] = l, l
	f := h.held(h.sims[m], sent.ID).Record.Fields()
	h.writes = append(h.writes, written{model: mid, impl: sent.ID, created: int64(f.Created.Sub(diffBase) / time.Hour),
		kind: f.Kind, author: m, ref: f.Ref, version: f.Version})
	switch f.Kind {
	case core.KindMessage:
		h.msgs = append(h.msgs, mid)
	case core.KindReplace:
		h.reps = append(h.reps, sent.ID)
	}
}

func (h *harness) held(s *sim, id string) store.Held {
	h.t.Helper()
	var x store.Held
	err := s.st.View(context.Background(), func(rd *store.Reader) error {
		var ok bool
		var err error
		x, ok, err = rd.Record(diffRoom, id)
		if err == nil && !ok {
			err = errors.New("not held")
		}
		return err
	})
	if err != nil {
		h.fail("record %s on %s: %v", h.id(id), s.name, err)
	}
	return x
}

func (h *harness) agrees() bool {
	for i, a := range h.writes {
		for _, b := range h.writes[i+1:] {
			tie := (a.created == b.created && a.kind == core.KindMessage && b.kind == core.KindMessage) ||
				(a.kind == core.KindReplace && b.kind == core.KindReplace && a.author == b.author && a.ref == b.ref && a.version == b.version)
			if tie && (a.impl < b.impl) != (a.model < b.model) {
				return false
			}
		}
	}
	return true
}

func (h *harness) halves(n int) bool {
	if len(h.writes) == n {
		return true
	}
	x := h.writes[len(h.writes)-1]
	return (x.impl[0] < '8') == (string(x.model)[0] < '8')
}
