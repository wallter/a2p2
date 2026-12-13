package node

// The joiner's wire calls: holding a join's slot, sending to an admin
// machine after its key is checked, and the proof and fingerprint
// around them.

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/wallter/a2p2/internal/core"
)

// hold takes invite h's slot, waiting until it is free or ctx ends; with
// try it does not wait and reports false if the slot is taken.
func (j *Joiner) hold(ctx context.Context, h string, try bool) (release func(), ok bool, err error) {
	j.mu.Lock()
	c := j.following[h]
	if c == nil {
		c = make(chan struct{}, 1)
		j.following[h] = c
	}
	j.mu.Unlock()
	release = func() { <-c }
	if try {
		select {
		case c <- struct{}{}:
			return release, true, nil
		default:
			return nil, false, nil
		}
	}
	select {
	case c <- struct{}{}:
		return release, true, nil
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
}

// call sends q to one of addrs after check accepted the server's key, and
// decodes the answer strictly. A wrong key stops everything.
func (j *Joiner) call(ctx context.Context, addrs []string, check func(string) error, q JoinRequest) (JoinReply, JoinAnswer, error) {
	q.V = JoinVersion
	if q.Op != JoinPoll {
		q.Name, q.Addrs = j.o.Name, j.o.Addrs
	}
	body, err := json.Marshal(q)
	if err != nil {
		return JoinReply{}, JoinAnswer{}, err
	}
	rp, err := j.t.Join(ctx, addrs, check, body)
	if err != nil {
		if errors.Is(err, ErrWrongKey) {
			return JoinReply{}, JoinAnswer{}, ErrWrongKey
		}
		return JoinReply{}, JoinAnswer{}, err
	}
	var a JoinAnswer
	if core.CheckStrictObject(rp.Body, joinAnswerFields...) != nil || json.Unmarshal(rp.Body, &a) != nil {
		return rp, a, errors.New("join: the admin machine's answer is not strict json")
	}
	a.Error = knownCode(a.Error)
	return rp, a, nil
}

// proof is what open and accept carry instead of the secret (PROTOCOL
// 5.2): core.JoinProof for this machine and the admin the token names, in
// hex. The transport sends nothing unless the server proves that key.
func (j *Joiner) proof(tok core.Token) string {
	p, err := core.JoinProof(tok.Secret, j.r.m.ID, hex.EncodeToString(tok.Fingerprint[:]))
	if err != nil {
		return ""
	}
	return hex.EncodeToString(p[:])
}

// fingerprintCheck accepts only the key the token names, and remembers it.
func fingerprintCheck(tok core.Token, got *string) func(string) error {
	return func(server string) error {
		fp, ok := core.KeyFingerprint(server)
		if !ok || fp != tok.Fingerprint {
			return ErrWrongKey
		}
		*got = server
		return nil
	}
}
