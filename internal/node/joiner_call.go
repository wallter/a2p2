package node

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/wallter/a2p2/internal/core"
)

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

func (j *Joiner) call(ctx context.Context, addrs []string, check func(string) error, q JoinRequest) (JoinReply, JoinAnswer, error) {
	q.V = JoinVersion
	if q.Op != JoinPoll {
		q.Name, q.Addrs = j.o.Name, j.o.Addrs()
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

func (j *Joiner) proof(tok core.Token) string {
	p, err := core.JoinProof(tok.Secret, j.r.m.ID, hex.EncodeToString(tok.Fingerprint[:]))
	if err != nil {
		return ""
	}
	return hex.EncodeToString(p[:])
}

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
