package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type hookLink struct {
	joinLink
	before func(q wire.JoinRequest) error
	after  func(q wire.JoinRequest, rp wire.JoinReply) (wire.JoinReply, error)
}

func (l hookLink) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	var q wire.JoinRequest
	_ = json.Unmarshal(body, &q)
	if l.before != nil {
		if err := l.before(q); err != nil {
			return wire.JoinReply{}, err
		}
	}
	rp, err := l.joinLink.Join(ctx, addrs, check, body)
	if err == nil && l.after != nil {
		return l.after(q, rp)
	}
	return rp, err
}

func (n *lnode) hookedJoiner(jn *joinNet, l hookLink) *Joiner {
	l.joinLink = joinLink{jn, n}
	j := n.joiner(jn)
	j.t = l
	return j
}

func jsonHas(body []byte, code string) bool {
	var a wire.JoinAnswer
	return json.Unmarshal(body, &a) == nil && a.Error == code
}

func answerToPreview(t *testing.T, a wire.JoinAnswer) Preview {
	t.Helper()
	p, err := answerPreview(wire.JoinReply{Status: http.StatusOK}, a, a.Admin)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func jsonDecode(b []byte, v any) error { return json.Unmarshal(b, v) }

func openForAccept(t *testing.T, s *JoinServer, n *lnode, tok core.Token) string {
	t.Helper()
	rp := learnHandle(s, context.Background(), n, "s0", []byte(fmt.Sprintf(`{"v":3,"op":"open",%s,"name":%q}`,
		cred(tok, n.id), n.name)))
	var p wire.JoinAnswer
	if err := json.Unmarshal(rp.Body, &p); err != nil || rp.Status != http.StatusOK {
		t.Fatalf("open: %d", rp.Status)
	}
	return fmt.Sprintf(`{"v":3,"op":"accept",%s,"name":%q,"terms":%q}`, cred(tok, n.id), n.name,
		previewID(answerToPreview(t, p)))
}
