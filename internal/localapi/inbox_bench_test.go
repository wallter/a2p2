package localapi

import "testing"

// The cost of the call every waiting agent makes: an inbox with nothing in
// it, over the Unix socket (docs/README.md, "Local latency").
func BenchmarkInboxEmpty(b *testing.B) {
	a, _ := newPair(b)
	ctx := b.Context()
	var me struct {
		ID string `json:"id"`
	}
	if err := a.c.Call(ctx, "register", RegisterReq{Harness: "test", Label: "reader"}, &me); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		var r InboxResp
		if err := a.c.Call(ctx, "inbox", InboxReq{Agent: me.ID}, &r); err != nil {
			b.Fatal(err)
		}
	}
}
