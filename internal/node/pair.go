package node

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// Names are suggestions only. Resolve across rooms and bind the confirmation
// to the full key. A reference received from another machine uses only IDs.
func (s *Surface) pairPeer(ctx context.Context, computer string, names bool) (string, error) {
	rooms, err := s.usableRooms(ctx)
	if err != nil {
		return "", err
	}
	var found string
	for _, r := range rooms {
		var labels map[string]string
		if names {
			labels = s.machineNames(r.info.ID)
		}
		for _, id := range r.st.Members {
			if id == s.m.ID || computer == "" {
				continue
			}
			if !(len(computer) >= 8 && strings.HasPrefix(id, strings.ToLower(computer))) && !strings.EqualFold(labels[id], computer) {
				continue
			}
			if found != "" && found != id {
				return "", userErr("more than one computer matches; use a longer computer id from a2p2 status")
			}
			found = id
		}
	}
	if found == "" {
		return "", userErr("choose another computer in a shared room by name or at least 8 digits of its id from a2p2 status")
	}
	return found, nil
}

func (s *Surface) pairOffer(ctx context.Context, computer string) (store.Allowance, string, error) {
	id, err := s.pairPeer(ctx, computer, true)
	if err != nil {
		return store.Allowance{}, "", err
	}
	now := s.m.now()
	a := store.Allowance{Kind: store.AllowPair, Machines: []string{id}, Created: now, Seen: now, Expires: time.Unix(0, 0)}
	if err := checkAllowTerms(allowTerms{Kind: a.Kind, Machines: a.Machines}, s.m.ID); err != nil {
		return store.Allowance{}, "", err
	}
	return a, fmt.Sprintf("Pair this computer (%s) with %s for room sharing until stopped?\n"+
		"Check the other computer’s id against a2p2 status --fingerprint there:\n  %s\n"+
		"Any program running as you may share new or existing rooms where this is the only admin, including retained messages and available files.\n"+
		"It may also accept rooms from that computer. Members only. No admin, networking or Remote Control rights.\n"+
		"Stopping prevents new shares. Memberships and copies already given stay.", short(s.m.ID), display.Isolate(display.EscapeDisplay(computer)), id), nil
}

func (s *Surface) OfferPair(ctx context.Context, computer string) (string, error) {
	_, text, err := s.pairOffer(ctx, computer)
	return text, err
}

func (s *Surface) GivePair(ctx context.Context, computer, shown string) (AllowanceView, error) {
	a, text, err := s.pairOffer(ctx, computer)
	if err != nil {
		return AllowanceView{}, err
	}
	if shown != text {
		return AllowanceView{}, userErr("the computer or terms changed; review the pairing again")
	}
	a.ID = store.PairIDPrefix + strings.TrimPrefix(s.r.newID(), "q_")
	if err := s.m.st.AddAllowance(ctx, a); err != nil {
		return AllowanceView{}, err
	}
	return s.allowanceView(ctx, a)
}

func (s *Surface) pairing(ctx context.Context, computer string, names bool) (store.Allowance, error) {
	peer, err := s.pairPeer(ctx, computer, names)
	if err != nil {
		return store.Allowance{}, err
	}
	a, err := s.openAllowance(ctx, func(a store.Allowance) bool {
		return a.Kind == store.AllowPair && len(a.Machines) == 1 && a.Machines[0] == peer
	})
	if errors.Is(err, ErrNoPermission) {
		return a, codedErr(ErrorNoPermission, "no open pairing with %s; a person runs a2p2 allow pair %s here and pairs this computer there", short(peer), short(peer))
	}
	return a, err
}

// The reference is useful only to the named TLS peer. It carries no
// addresses: the accepting computer supplies those from its own address book.
func (s *Surface) ShareRoom(ctx context.Context, by, room, computer string) (string, error) {
	a, err := s.pairing(ctx, computer, true)
	if err != nil {
		return "", err
	}
	id, _, err := s.allowRoom(ctx, room, a.Machines)
	if err != nil {
		return "", err
	}
	inv, err := s.inviteUnder(ctx, by, id, a)
	if err != nil {
		return "", err
	}
	tok, err := core.DecodeToken(inv.Token)
	if err != nil {
		return "", err
	}
	return short(s.m.ID) + "." + hex.EncodeToString(tok.Secret[:]), nil
}

func (s *Surface) AcceptRoom(ctx context.Context, by, reference string, wait time.Duration) (JoinOutcome, error) {
	from, code, _ := strings.Cut(reference, ".")
	var tok core.Token
	if len(from) != 8 || !core.IsLowerHex(from) || len(code) != 2*len(tok.Secret) || !core.IsLowerHex(code) {
		return JoinOutcome{}, userErr("use the reference printed by a2p2 room share")
	}
	a, err := s.pairing(ctx, from, false)
	if err != nil {
		return JoinOutcome{}, err
	}
	peer := a.Machines[0]
	tok.Fingerprint, _ = core.KeyFingerprint(peer)
	if _, err = hex.Decode(tok.Secret[:], []byte(code)); err != nil {
		return JoinOutcome{}, err
	}
	if s.book != nil {
		tok.Addrs = s.book.Addrs(peer)
	}
	if len(tok.Addrs) == 0 {
		return JoinOutcome{}, userErr("no known address for the paired computer; check a2p2 status")
	}
	tok.Addrs = tok.Addrs[:min(len(tok.Addrs), core.TokenMaxAddrs)]
	token, err := core.EncodeToken(tok)
	if err != nil {
		return JoinOutcome{}, err
	}
	return s.joinUnder(ctx, by, token, wait, a)
}
