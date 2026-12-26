package node

import (
	"context"
	"errors"
)

func (s *Surface) Ack(ctx context.Context, agent, id, version string) (Sent, error) {
	label, err := s.label(agent)
	if err != nil {
		return Sent{}, err
	}
	if err := s.resolveIDs(ctx, &id); err != nil {
		return Sent{}, err
	}
	room, err := s.roomOf(ctx, id)
	if err == nil {
		var h Sent

		var handledVersion string
		if h, handledVersion, err = s.m.handled(ctx, room, label, id, version); err == nil {
			if handledVersion != "" {
				s.board.seen(label, []SeenResult{{Key: id, Confirmed: true}})
			}
			if h.Already { // which version that report was for is not known: the caller says what it means
				handledVersion = version
			}
			s.answered(ctx, agent, id, handledVersion)
			return h, nil
		}
	}
	var ue *UserError
	switch {
	case errors.Is(err, ErrNotHeld):
		err = codedErr(ErrorNotFound, "no message %s is held here: check the id (inbox and its thread view show ids)", id)
	case errors.As(err, &ue):
		err = ue
	}
	return Sent{}, err
}
