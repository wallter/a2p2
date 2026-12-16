package node

// Ack: a message reported handled by the agent that read it.

import (
	"context"
	"errors"
)

// Ack reports that agent handled message id. Each refusal says why: the
// id is unknown here, the agent may not report it (not addressed, own
// message, not shown its text yet). A report made before by the same
// agent is returned with Already set. version, if not "", is the version
// of the message's text the surface showed (Machine.Handled).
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
		// A second report by the same agent is a success that names the
		// first (reply reports handling, and agents then call ack too).
		var handledVersion string
		if h, handledVersion, err = s.m.handled(ctx, room, label, id, version); err == nil {
			if handledVersion != "" {
				s.reported.confirmed(label, []SeenResult{{Key: id, Version: handledVersion, Confirmed: true}})
			}
			return h, nil
		}
	}
	var ue *UserError
	switch {
	case errors.Is(err, ErrNotHeld):
		err = codedErr(ErrorNotFound, "no message %s is held here: check the id (inbox and its thread view show ids)", id)
	case errors.As(err, &ue):
		err = ue // a refusal, as a plain user error
	}
	return Sent{}, err
}
