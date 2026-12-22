package node

import (
	"context"
	"errors"

	"github.com/wallter/a2p2/internal/store"
)

func (s *Surface) Confirm(ctx context.Context, id string, approve, notCaughtUpOK bool, terms, shown string) (Confirmation, error) {
	v, err := s.waitingOne(ctx, id)
	if err != nil {
		return Confirmation{}, err
	}
	if shown == "" {
		return Confirmation{}, codedErr(ErrorInvalid, ShownTextNeeded)
	}
	if v.Text != shown {
		return Confirmation{}, &UserError{Msg: RequestChangedText}
	}
	if err := s.m.hookAt("confirm:checked"); err != nil {
		return Confirmation{}, err
	}
	var c Confirmation
	if v.Kind == store.RequestSendFiles && s.r.files != nil {
		c, err = s.decideSendShown(ctx, id, approve, terms, shown)
	} else {
		c, err = s.r.Confirm(ctx, id, approve, ConfirmOpts{NotCaughtUpOK: notCaughtUpOK, Shown: shown})
	}
	var ue *UserError
	switch {
	case errors.Is(err, ErrNotCaughtUp):
		return Confirmation{ID: id, State: store.RequestFailed, Reason: ReasonNotCaughtUp}, nil
	case errors.As(err, &ue) && ue.Code == ErrorAlreadyDone, errors.Is(err, store.ErrNotFound):

		return Confirmation{}, errNotWaiting
	}
	if err == nil && c.State == store.RequestApproved && v.Send != nil && v.Send.Replaces == "" {
		s.Answered(ctx, v.Send.Agent, v.Send.Parent, v.Send.Base)
	}
	return c, err
}

func (s *Surface) decideSendShown(ctx context.Context, id string, approve bool, terms, shown string) (Confirmation, error) {
	if !approve {
		s.r.mu.Lock()
		defer s.r.mu.Unlock()
	}
	ver := s.r.stateVer.Load()
	q, err := s.m.st.GetRequest(ctx, id)
	if err != nil {
		return Confirmation{}, err
	}
	if q.State != store.RequestPending {
		return Confirmation{}, &UserError{errNotPendingText, ErrorAlreadyDone}
	}
	v, err := s.Describe(ctx, q)
	if err != nil {
		return Confirmation{}, err
	}
	if v.Text != shown {
		return Confirmation{}, &UserError{Msg: RequestChangedText}
	}
	if err := s.m.hookAt("confirm:send"); err != nil {
		return Confirmation{}, err
	}
	same := func() error {
		if s.r.stateVer.Load() != ver {
			return errShownChanged
		}
		return nil
	}
	if !approve {
		if err := same(); err != nil {
			return Confirmation{}, err
		}
		return s.r.files.confirmSend(ctx, q, sendApproval{})
	}
	return s.r.files.approveSend(ctx, q, terms, same)
}

var errNotWaiting = &UserError{Msg: "no such request is waiting", Code: ErrorNotFound}

const ShownTextNeeded = "a decision must carry the request's text as it was shown (its text field); list the requests and decide again"

func (s *Surface) waitingOne(ctx context.Context, id string) (RequestView, error) {
	if _, err := s.m.st.ExpireInvites(ctx, s.m.now()); err != nil {
		return RequestView{}, err
	}
	q, err := s.m.st.GetRequest(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && q.State != store.RequestPending) {
		return RequestView{}, errNotWaiting
	}
	if err != nil {
		return RequestView{}, err
	}
	return s.Describe(ctx, q)
}

const NotCaughtUpWarning = "This machine has not checked the room's log with another member since it started. " +
	"If it was restored from a backup, approving now can damage the room's admin record (two different entries " +
	"signed at one position, a fork). Approve again only if every other member is gone or you are sure this " +
	"machine holds the room's latest log."
