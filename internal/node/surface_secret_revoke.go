package node

import (
	"context"
	"github.com/wallter/a2p2/internal/core"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

type carrierRef struct {
	room, msg, id, author string
	withdrawn             bool
}

func (s *Surface) RevokeSecret(ctx context.Context, agent, room, ref string) (SecretRevoked, error) {
	if _, err := s.label(agent); err != nil {
		return SecretRevoked{}, err
	}
	if err := s.secretsEnabled(); err != nil {
		return SecretRevoked{}, err
	}
	c, err := s.findCarrier(ctx, room, ref)
	if err != nil {
		return SecretRevoked{}, err
	}
	if c.author != s.m.ID {
		return SecretRevoked{}, userErr("only the machine that sent a secret can withdraw it")
	}
	out := SecretRevoked{Msg: c.msg, Room: c.room, AlreadyWithdrawn: c.withdrawn}
	out.Dropped = s.m.secrets.Holds(c.room, c.msg)
	s.m.InvalidateSecret(c.room, c.msg)
	if !c.withdrawn {
		if _, err := s.Send(ctx, SendInput{Agent: agent, Room: c.room, Replaces: c.msg}); err != nil {
			return out, userErr("the secret is dropped on this machine but the withdrawal was not sent (%v); run the revoke again to send it", err)
		}
	}
	out.Withdrawn = true
	return out, nil
}

func (s *Surface) findCarrier(ctx context.Context, room, ref string) (carrierRef, error) {
	if len(ref) < secretRefMinLen {
		return carrierRef{}, userErr("give at least %d characters of the message id or the secret id (a2p2 secret list shows them)", secretRefMinLen)
	}
	ref = strings.ToLower(ref)
	none := userErr("no secret sent from here matches %s: it may have expired or never existed", ref)
	if len(ref) == fullIDLen && core.IsLowerHex(ref) {
		c, ok, err := s.carrierByMessage(ctx, room, ref)
		if err != nil {
			return carrierRef{}, err
		}
		if ok {
			return c, nil
		}
		return carrierRef{}, none
	}
	rooms, err := s.carrierRooms(ctx, room)
	if err != nil {
		return carrierRef{}, err
	}
	var hits, mine []carrierRef
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, r := range rooms {
			cs, err := rd.SecretCarriersWithWithdrawn(r, s.m.now().Add(-secretMaxTTL))
			if err != nil {
				return err
			}
			for _, c := range cs {
				if strings.HasPrefix(c.Msg, ref) || strings.HasPrefix(c.ID, ref) {
					h := carrierRef{room: r, msg: c.Msg, id: c.ID, author: c.Author, withdrawn: c.Withdrawn}
					hits = append(hits, h)
					if c.Author == s.m.ID {
						mine = append(mine, h)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return carrierRef{}, err
	}
	switch {
	case len(mine) == 1:
		return mine[0], nil
	case len(mine) > 1:
		return carrierRef{}, userErr("%s matches more than one secret: use more of the id or --room", ref)
	case len(hits) > 0:
		return hits[0], nil
	}
	return carrierRef{}, none
}

func (s *Surface) carrierByMessage(ctx context.Context, room, id string) (carrierRef, bool, error) {
	r, err := s.roomOf(ctx, id)
	if err != nil {
		return carrierRef{}, false, nil
	}
	if room != "" {
		if want, err := s.ResolveRoom(ctx, room); err != nil || want != r {
			return carrierRef{}, false, nil
		}
	}
	var out carrierRef
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		h, ok, err := rd.Record(r, id)
		if err != nil || !ok {
			return err
		}
		f := h.Record.Fields()
		if f.Secret != "" && (h.Reason == store.ReasonLive || h.Reason == store.ReasonWithdrawn) {
			out = carrierRef{room: r, msg: id, id: f.Secret, author: h.Record.Author(), withdrawn: h.Reason == store.ReasonWithdrawn}
		}
		return nil
	})
	return out, out.msg != "", err
}

func (s *Surface) carrierRooms(ctx context.Context, room string) ([]string, error) {
	if room != "" {
		r, err := s.ResolveRoom(ctx, room)
		return []string{r}, err
	}
	rs, err := s.m.st.LogRooms(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out, nil
}
