package node

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// sendOldSecret writes a message as v0.19.0 to v0.21.1 did for `a2p2 secret
// send`: the header ends with the field "secret" (D228).
func (n *lnode) sendOldSecret(room, agent, text string) string {
	n.t.Helper()
	n.tick()
	decide := func(_ *roomView, f *core.RecordFields) error {
		f.Kind, f.Text = core.KindMessage, text
		return nil
	}
	s, err := n.m.writeWith(context.Background(), room, agent, decide, func(ctx context.Context, now time.Time,
		build func(*store.Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {
		return n.st.Write(ctx, now, func(rd *store.Reader) (*core.VerifiedRecord, error) {
			r, err := build(rd)
			if err != nil {
				return nil, err
			}
			header := fmt.Appendf(bytes.TrimSuffix(r.Header(), []byte("}")), `,"secret":%q}`, strings.Repeat("0a", 16))
			sig, err := n.m.key.Sign("a2p2 record v3", header)
			if err != nil {
				return nil, err
			}
			b64 := base64.StdEncoding.EncodeToString
			old, err := core.ParseRecord(fmt.Appendf(nil, `{"h":%q,"s":%q,"b":%q}`, b64(header), b64(sig), b64(r.Body())))
			if err != nil {
				return nil, err
			}
			keys := core.KeySet{}
			keys.Add(n.m.key.Public())
			return old.Verified(keys.Lookup)
		})
	})
	if err != nil {
		n.t.Fatal(err)
	}
	return s.ID
}

func TestAMessageWithTheSecretFieldOfAnOlderMachineIsKeptPassedOnUnchangedAndShownAsItsText(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a, b, c)
	const text = "secret for 2 machine(s), expires in 30m0s"
	before := a.send(room, "alice", "before")
	old := a.sendOldSecret(room, "alice", text)
	after := a.send(room, "alice", "after")
	b.pullAll(room, a)
	c.pullAll(room, b)
	sent, _ := a.held(room, old)
	if !bytes.Contains(sent.Record.Header(), []byte(`"secret":"0a0a`)) {
		t.Fatalf("the header sent has no secret field: %s", sent.Record.Header())
	}
	for _, n := range []*fnode{b, c} {
		got, ok := n.held(room, old)
		if !ok || !bytes.Equal(got.Record.Wire(), sent.Record.Wire()) {
			t.Fatalf("%s holds other bytes (held %v)", n.name, ok)
		}
		var ids []string
		for _, e := range n.inbox(room, "agent-"+n.name) {
			ids = append(ids, e.ID)
			if e.ID == old && e.Text != text {
				t.Errorf("%s shows %q", n.name, e.Text)
			}
		}
		if strings.Join(ids, " ") != strings.Join([]string{before, old, after}, " ") {
			t.Errorf("%s shows %v", n.name, ids)
		}
	}
}
