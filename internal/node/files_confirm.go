package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

var errSendNeedsTerms = &UserError{Code: ErrorTermsChanged, Msg: "the terms shown are not the request's; show it again"}

func (f *Files) approveSend(ctx context.Context, q store.Request, terms string, shown func() error) (Confirmation, error) {
	if q.State == store.RequestPending && (terms == "" || terms != q.Terms) {
		return Confirmation{}, errSendNeedsTerms
	}
	return f.confirmSend(ctx, q, sendApproval{yes: true, shown: shown})
}

type sendApproval struct {
	yes bool

	shown func() error

	alone string
}

var errShownChanged = &UserError{Msg: RequestChangedText}

func (f *Files) confirmSend(ctx context.Context, q store.Request, how sendApproval) (Confirmation, error) {
	now := f.m.now()
	if q.State == store.RequestFailed || q.State == store.RequestDeclined {
		return Confirmation{ID: q.ID, State: q.State, Reason: q.Reason}, nil
	}
	if q.State != store.RequestPending {
		return Confirmation{}, &UserError{errNotPendingText, ErrorAlreadyDone}
	}
	decide := func(state, reason string) (Confirmation, error) {
		if how.alone != "" {
			return Confirmation{}, fmt.Errorf("%w: %s", errLeftToPerson, reason)
		}
		if err := f.m.st.DecideSend(ctx, q.ID, state, reason, now); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return Confirmation{}, &UserError{errNotPendingText, ErrorAlreadyDone}
			}
			return Confirmation{}, err
		}

		f.m.wakes.touch(q.Room)
		return Confirmation{ID: q.ID, State: state, Reason: reason}, nil
	}
	if !q.Created.IsZero() && !now.Before(q.Created.Add(core.StagingLife)) {
		if how.shown != nil {
			if err := how.shown(); err != nil {
				return Confirmation{}, err
			}
		}
		return decide(store.RequestDeclined, store.ReasonSendExpired)
	}
	if !how.yes {
		return decide(store.RequestDeclined, "")
	}
	var d store.SendDraft
	if err := json.Unmarshal([]byte(q.Draft), &d); err != nil || SendTerms(q.Room, d) != q.Terms {
		return decide(store.RequestFailed, "the request's terms do not match what was staged")
	}
	for _, x := range d.Files {
		if !x.Kept && f.m.st.CheckStaged(q.ID, x.N, x.SHA384, x.Size) != nil {
			return decide(store.RequestFailed, store.ReasonSendChanged)
		}

		if !x.Kept && f.m.st.StagedHomeFile(x.Path, x.SHA384) {
			return decide(store.RequestFailed, store.ReasonSendHomeFile)
		}
	}
	if d.Replaces != "" {
		var ok bool
		if err := f.m.st.View(ctx, func(rd *store.Reader) (err error) {
			ok, err = store.StillReplaceable(rd, q.Room, f.m.ID, d, now)
			return err
		}); err != nil {
			return Confirmation{}, err
		}
		if !ok {
			return decide(store.RequestFailed, store.ReasonSendReplaced)
		}
	}
	sf := store.SendFiles{Request: q.ID, Room: q.Room, Clock: f.m.now, Alone: how.alone}
	var rnd [16]byte
	f.m.rand(rnd[:])
	salt, err := core.NewSalt(rnd[:])
	if err != nil {
		return Confirmation{}, err
	}
	man := draftManifest(d, salt)
	if sf.Manifest, err = core.EncodeManifest(man); err != nil {
		return decide(store.RequestFailed, "the files break a manifest rule")
	}
	for _, x := range d.Files {
		sf.Files = append(sf.Files, x.StagedFile)
	}
	decideAll := f.publishDecide(q.Room, d, core.SHA384Hex(sf.Manifest), new(string))
	if how.shown != nil {
		publish := decideAll
		decideAll = func(v *roomView, rf *core.RecordFields) error {
			if err := how.shown(); err != nil {
				return err
			}
			return publish(v, rf)
		}
	}
	if how.alone != "" {
		publish := decideAll
		decideAll = func(v *roomView, rf *core.RecordFields) error {
			if err := asksFirst(v, q.Room); err != nil {
				return err
			}
			return publish(v, rf)
		}
	}

	switch err := f.m.checkWrite(ctx, q.Room, d.Agent, decideAll); {
	case errors.Is(err, errShownChanged):
		return Confirmation{}, err
	case errors.Is(err, errReplacedMeanwhile):
		return decide(store.RequestFailed, store.ReasonSendReplaced)
	case errors.Is(err, errTermsChangedMeanwhile):
		return decide(store.RequestFailed, ErrorTermsChanged)
	case err != nil:
		var ue *UserError
		if errors.As(err, &ue) {
			return decide(store.RequestFailed, ReasonSendUnwritable)
		}
		return Confirmation{}, err
	}
	sent, err := f.m.writeWith(ctx, q.Room, d.Agent, decideAll, func(ctx context.Context, now time.Time,
		build func(*store.Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {

		if err := f.m.hookAt("files:publish"); err != nil {
			return nil, err
		}
		return f.m.st.WriteWithFiles(ctx, now, sf, man, build)
	})
	switch {
	case errors.Is(err, errShownChanged):
		return Confirmation{}, err
	case errors.Is(err, errReplacedMeanwhile):
		return decide(store.RequestFailed, store.ReasonSendReplaced)
	case errors.Is(err, errTermsChangedMeanwhile):
		return decide(store.RequestFailed, ErrorTermsChanged)
	case errors.Is(err, store.ErrSendExpired):
		return decide(store.RequestDeclined, store.ReasonSendExpired)
	case errors.Is(err, store.ErrStagingChanged):
		return decide(store.RequestFailed, store.ReasonSendChanged)
	case err != nil:
		return Confirmation{}, err
	}
	f.sweepRoom(ctx, q.Room)
	return Confirmation{ID: q.ID, State: store.RequestApproved, Entry: sent.ID, Effect: sent.ID, Entries: []string{sent.ID}}, nil
}

// publishDecide writes the draft's record. replied gets the version of the
// message it replies to, if any.
func (f *Files) publishDecide(room string, d store.SendDraft, msha string, replied *string) func(*roomView, *core.RecordFields) error {
	var fields func(*roomView, *core.RecordFields) error
	if d.Replaces != "" {
		fields = amendDecide(f.m.ID, d.Replaces, core.KindReplace, d.Text)
	} else {
		var to []core.Addressee
		fields = sendDecide(Draft{Room: room, Agent: d.Agent, Text: d.Text, To: d.To, Everyone: d.Everyone,
			ReplyTo: d.Parent, AskHandled: d.AskHandled}, &to, replied)
	}
	return func(v *roomView, rf *core.RecordFields) error {
		if err := fields(v, rf); err != nil {
			return err
		}
		if d.Everyone || len(d.To) == 0 {
			n, set, err := memberSet(v.rd, room)
			if err != nil {
				return err
			}
			if n != d.Members || set != d.MemberSet {
				return errTermsChangedMeanwhile
			}
		}
		if d.Replaces != "" {
			to, err := replacedAudience(v, d.Replaces)
			if err != nil {
				return err
			}
			if !slices.Equal(to, d.To) {
				return errTermsChangedMeanwhile
			}
			_ = f.m.hookAt("files:replaceable")
			ok, err := store.StillReplaceable(v.rd, room, f.m.ID, d, f.m.now())
			if err != nil {
				return err
			}
			if !ok {
				return errReplacedMeanwhile
			}
		}
		rf.Files = msha
		return nil
	}
}

const ReasonSendUnwritable = "the message cannot be written: its text or recipients break a limit of a record"

func placeholderSHA(i int) string { return fmt.Sprintf("%096x", i) }

func unwritable(err error) error {
	switch {
	case errors.Is(err, errTermsChangedMeanwhile):
		return &UserError{Code: ErrorTermsChanged, Msg: "the room's members changed while the send was asked; ask again"}
	case errors.Is(err, errReplacedMeanwhile):
		return ErrNotAllowed
	}
	var ue *UserError
	if errors.As(err, &ue) {
		return recordRefusal{ue}
	}
	return err
}

type recordRefusal struct{ *UserError }

func (r recordRefusal) Unwrap() error { return r.UserError }

var errReplacedMeanwhile = errors.New("files: the replaced version changed before approval")

var errFilledMeanwhile = &store.FileError{Op: "request", Code: "queue_full"}

var errTermsChangedMeanwhile = errors.New("files: the recipients changed before publication")
