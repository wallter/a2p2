package node

// Confirming a request: the decision, the text it was shown by, and the risk of deciding before the room's log is caught up.

import (
	"context"
	"errors"

	"github.com/wallter/a2p2/internal/store"
)

// Confirm decides a request. No agent tool or hook reaches it (P3); any
// program running as this user can still call the socket that does.
//
// An approval that would sign before this machine has checked the room's
// log with another member since it started is not decided: it answers
// state failed with reason not_caught_up, the request stays pending, and
// the surface shows the risk and may repeat with notCaughtUpOK, the
// person's second, explicit approval, which is recorded (PROTOCOL 7).
//
// The approval of a send with files must carry terms, the digest the
// person was shown; Files.ApproveSend refuses one that is not the
// request's current terms (terms_changed), so that what is approved is
// what was displayed.
//
// Every surface decides the same way, an approval or a decline: id must
// be a request waiting now (Waiting; not_found otherwise, a request
// decided already included), and shown, the request's text as the person
// was shown it, must be given and still be the request's text
// (RequestChangedText otherwise), compared here and again under the
// decision lock (ConfirmOpts.Shown), so a pull between the page and the
// decision cannot change what is decided.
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
	if err := hookAt("confirm:checked"); err != nil {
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
		// decided by another call since waitingOne, or its room left:
		// as if not waiting
		return Confirmation{}, errNotWaiting
	}
	return c, err
}

// decideSendShown decides the send with files id, which Confirm found
// waiting. The ids its text shows depend on the members of every room
// (Rooms.states), so the text is built again here and the decision is
// made only while they have not changed since: a decline under mu, where
// they cannot, and an approval checking their version inside the
// transaction that publishes (Files.approveSend), so that the copy of its
// files does not hold mu. A request decided since is ErrorAlreadyDone.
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
	qs, err := s.r.withDeadlines(ctx, []store.Request{q})
	if err != nil {
		return Confirmation{}, err
	}
	v, err := s.Describe(ctx, qs[0])
	if err != nil {
		return Confirmation{}, err
	}
	if v.Text != shown {
		return Confirmation{}, &UserError{Msg: RequestChangedText}
	}
	if err := hookAt("confirm:send"); err != nil {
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

// errNotWaiting refuses a decision on a request that is not waiting now:
// unknown, or decided already (a retry, or another surface first).
var errNotWaiting = &UserError{Msg: "no such request is waiting", Code: ErrorNotFound}

// ShownTextNeeded is the refusal of a decision that does not carry the
// request's text as the person was shown it.
const ShownTextNeeded = "a decision must carry the request's text as it was shown (its text field); list the requests and decide again"

// waitingOne is request id as Waiting shows it; not_found unless it is
// waiting now.
func (s *Surface) waitingOne(ctx context.Context, id string) (RequestView, error) {
	if _, err := s.m.st.ExpireInvites(ctx, s.m.now()); err != nil { // as Requests
		return RequestView{}, err
	}
	q, err := s.m.st.GetRequest(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && q.State != store.RequestPending) {
		return RequestView{}, errNotWaiting
	}
	if err != nil {
		return RequestView{}, err
	}
	qs, err := s.r.withDeadlines(ctx, []store.Request{q})
	if err != nil {
		return RequestView{}, err
	}
	return s.Describe(ctx, qs[0])
}

// NotCaughtUpWarning is what a surface shows before asking for the
// second approval after a confirm answered not_caught_up.
const NotCaughtUpWarning = "This machine has not checked the room's log with another member since it started. " +
	"If it was restored from a backup, approving now can damage the room's admin record (two different entries " +
	"signed at one position, a fork). Approve again only if every other member is gone or you are sure this " +
	"machine holds the room's latest log."
